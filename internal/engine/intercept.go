package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

var (
	ErrApprovalNotFound = errors.New("engine: approval record not found")
	ErrApprovalDecided  = errors.New("engine: approval record already decided")
)

type workerIDContextKey struct{}

func withWorkerID(ctx context.Context, workerID string) context.Context {
	return context.WithValue(ctx, workerIDContextKey{}, workerID)
}

func workerIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(workerIDContextKey{}).(string); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return "worker"
}

type approvalDecision struct {
	Decision string // "approve" | "reject" | "approve_similar"
	Note     string
}

type pendingApproval struct {
	record ApprovalRecord
	ch     chan approvalDecision
}

var (
	builtinSensitiveKeywords = []string{
		"send-sms",
		"send_sms",
		"pay",
		"order",
		"delete",
		"admin",
		"sms",
	}
	rePathToken = regexp.MustCompile(`/[a-zA-Z0-9._/-]+`)
	reWordToken = regexp.MustCompile(`[a-zA-Z0-9_-]{3,}`)
)

// EvaluateHighRisk inspects a Worker tool call against built-in high-risk rules and task deny constraints.
// Returns (true, ruleKey, riskReason) when the call must be gated by manual approval or Agent Custody.
func EvaluateHighRisk(toolName, rawArgs string, constraints []agent.Constraint) (bool, string, string) {
	tool := strings.ToLower(strings.TrimSpace(toolName))

	var parsed struct {
		URL    string `json:"url"`
		Method string `json:"method"`
		Repeat int    `json:"repeat"`
		Body   string `json:"body"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &parsed)
	targetURL := strings.TrimSpace(parsed.URL)
	lowerURL := strings.ToLower(targetURL)
	lowerArgs := strings.ToLower(rawArgs)

	// 1. Check task-level `deny` constraints first so constraint violations are always clearly attributed.
	if tool == "http_probe" || tool == "fetch_page_and_js" || strings.HasPrefix(tool, "mcp_") {
		for _, c := range constraints {
			if !strings.EqualFold(strings.TrimSpace(c.Type), "deny") {
				continue
			}
			for _, token := range extractDenyTokens(c.Rule) {
				if (lowerURL != "" && strings.Contains(lowerURL, token)) ||
					(lowerArgs != "" && strings.Contains(lowerArgs, token)) {
					return true, "deny_constraint:" + token, fmt.Sprintf("命中任务禁止约束「%s」（匹配关键词 %q）", c.Rule, token)
				}
			}
		}
	}

	// 2. Remote MCP tool call.
	if strings.HasPrefix(tool, "mcp_") {
		return true, "mcp:" + tool, fmt.Sprintf("外部 MCP 工具调用：%s", toolName)
	}

	// 3. High-frequency http_probe (repeat >= 5).
	if tool == "http_probe" && parsed.Repeat >= 5 {
		return true, "http_probe:high_repeat", fmt.Sprintf("高频并发压测请求（repeat=%d，目标=%s）", parsed.Repeat, targetURL)
	}

	// 4. Sensitive URL keywords on http_probe / fetch_page_and_js.
	if (tool == "http_probe" || tool == "fetch_page_and_js") && lowerURL != "" {
		for _, kw := range builtinSensitiveKeywords {
			if strings.Contains(lowerURL, kw) {
				return true, "url:sensitive:" + kw, fmt.Sprintf("目标 URL 命中敏感高危关键词 %q（%s）", kw, targetURL)
			}
		}
	}

	return false, "", ""
}

func extractDenyTokens(rule string) []string {
	tokens := make([]string, 0)
	add := func(t string) {
		t = strings.ToLower(strings.TrimSpace(t))
		if len(t) < 2 {
			return
		}
		// Skip overly generic words
		switch t {
		case "http", "https", "api", "get", "post", "url", "com", "net", "org", "test":
			return
		}
		if !slices.Contains(tokens, t) {
			tokens = append(tokens, t)
		}
	}

	for _, p := range rePathToken.FindAllString(rule, -1) {
		add(p)
	}
	for _, w := range reWordToken.FindAllString(rule, -1) {
		add(w)
	}
	// Map common Chinese sensitive terms in deny rules to URL keywords.
	cnMap := map[string][]string{
		"支付": {"pay", "payment", "checkout"},
		"订单": {"order"},
		"删除": {"delete", "remove"},
		"后台": {"admin", "manage"},
		"管理": {"admin"},
		"短信": {"sms", "send-sms", "send_sms"},
	}
	for cn, kws := range cnMap {
		if strings.Contains(rule, cn) {
			for _, kw := range kws {
				add(kw)
			}
		}
	}
	return tokens
}

// SetTaskInterceptMode updates a task's live high-risk intercept mode ("off" | "manual" | "custody").
func (m *Manager) SetTaskInterceptMode(taskID string, mode InterceptMode) (InterceptMode, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return "", err
	}
	norm := NormalizeInterceptMode(string(mode))
	runner.mu.Lock()
	runner.task.InterceptMode = norm
	runner.mu.Unlock()

	runner.emitBroadcast("info", "lifecycle", fmt.Sprintf("高危拦截模式已切换为 %s", norm), "新模式立即对后续 Worker 工具调用生效", "engine")
	return norm, nil
}

// ListTaskApprovals returns all approval records for a single task and its current intercept_mode.
func (m *Manager) ListTaskApprovals(taskID string) ([]ApprovalRecord, InterceptMode, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, "", err
	}
	runner.mu.RLock()
	mode := runner.task.InterceptMode
	runner.mu.RUnlock()
	if mode == "" {
		mode = InterceptModeOff
	}
	return runner.snapshotApprovals(), mode, nil
}

// ListAllApprovals returns the global approval audit log across all tasks (newest first).
func (m *Manager) ListAllApprovals(limit int) []ApprovalRecord {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	m.approvalMu.RLock()
	defer m.approvalMu.RUnlock()

	n := len(m.approvalOrder)
	out := make([]ApprovalRecord, 0, min(limit, n))
	for i := n - 1; i >= 0 && len(out) < limit; i-- {
		if rec, ok := m.approvalRecords[m.approvalOrder[i]]; ok {
			out = append(out, rec)
		}
	}
	return out
}

// DecideApproval records an operator's decision ("approve" | "reject" | "approve_similar") on a pending approval,
// unblocking the waiting Worker goroutine immediately.
func (m *Manager) DecideApproval(approvalID, decision, note string) (ApprovalRecord, error) {
	approvalID = strings.TrimSpace(approvalID)
	dec := strings.ToLower(strings.TrimSpace(decision))
	note = strings.TrimSpace(note)
	if dec != "approve" && dec != "reject" && dec != "approve_similar" {
		return ApprovalRecord{}, fmt.Errorf("invalid decision %q: must be approve, reject, or approve_similar", decision)
	}

	m.approvalMu.Lock()
	pa, exists := m.pendingApprovals[approvalID]
	if !exists {
		if existing, ok := m.approvalRecords[approvalID]; ok {
			m.approvalMu.Unlock()
			return existing, ErrApprovalDecided
		}
		m.approvalMu.Unlock()
		return ApprovalRecord{}, ErrApprovalNotFound
	}
	delete(m.pendingApprovals, approvalID)

	now := time.Now().UTC()
	rec := pa.record
	if dec == "reject" {
		rec.Status = "rejected"
	} else {
		rec.Status = "approved"
	}
	rec.DecisionBy = "operator"
	rec.DecisionNote = note
	if rec.DecisionNote == "" {
		switch dec {
		case "approve":
			rec.DecisionNote = "操作员已批准执行"
		case "approve_similar":
			rec.DecisionNote = "操作员已批准并放行同类高危规则"
		case "reject":
			rec.DecisionNote = "操作员拒绝执行该高危操作"
		}
	}
	rec.DecidedAt = &now
	m.approvalRecords[approvalID] = rec
	m.approvalMu.Unlock()

	if runner, err := m.getRunner(rec.TaskID); err == nil {
		if dec == "approve_similar" {
			runner.markRuleApprovedSimilar(rec.RuleKey)
		}
		runner.upsertApprovalRecord(rec)
		m.publish(ActivityEvent{
			ID:       newID("evt"),
			TaskID:   rec.TaskID,
			Type:     EventApprovalDecided,
			Actor:    "operator",
			IntentID: rec.IntentID,
			Message:  fmt.Sprintf("高危审批已裁决 [%s] %s：%s", rec.Status, rec.ToolName, rec.DecisionNote),
			Data: map[string]any{
				"approval_id": rec.ID,
				"status":      rec.Status,
				"decision":    dec,
				"rule_key":    rec.RuleKey,
			},
			Timestamp: now,
		})
	}

	// Unblock waiting Worker goroutine.
	select {
	case pa.ch <- approvalDecision{Decision: dec, Note: rec.DecisionNote}:
	default:
	}

	return rec, nil
}

// interceptToolCall is the ToolBox PreExecuteHook enforcing Manual Approval and Agent Custody.
func (r *TaskRunner) interceptToolCall(ctx context.Context, intentID, toolName, rawArgs string) error {
	r.mu.RLock()
	mode := r.task.InterceptMode
	constraints := slices.Clone(r.task.Constraints)
	taskID := r.task.ID
	targetURL := r.task.TargetURL
	allowedHosts := slices.Clone(r.task.AllowedHosts)
	r.mu.RUnlock()

	if mode == "" || mode == InterceptModeOff {
		return nil
	}

	highRisk, ruleKey, riskReason := EvaluateHighRisk(toolName, rawArgs, constraints)
	if !highRisk {
		return nil
	}

	workerName := workerIDFromContext(ctx)
	now := time.Now().UTC()

	// Manual mode: check approve_similar cache first, otherwise block until operator decides.
	if mode == InterceptModeManual {
		if r.isRuleApprovedSimilar(ruleKey) {
			rec := ApprovalRecord{
				ID:           newID("apr"),
				TaskID:       taskID,
				IntentID:     intentID,
				Worker:       workerName,
				ToolName:     toolName,
				Arguments:    truncateSnippet(rawArgs, 500),
				RiskReason:   riskReason,
				RuleKey:      ruleKey,
				Mode:         string(InterceptModeManual),
				Status:       "auto_approved",
				DecisionBy:   "approve_similar",
				DecisionNote: "命中已放行的同类规则（approve_similar），自动通过",
				CreatedAt:    now,
				DecidedAt:    &now,
			}
			r.recordFinalApproval(rec)
			return nil
		}

		rec := ApprovalRecord{
			ID:         newID("apr"),
			TaskID:     taskID,
			IntentID:   intentID,
			Worker:     workerName,
			ToolName:   toolName,
			Arguments:  truncateSnippet(rawArgs, 500),
			RiskReason: riskReason,
			RuleKey:    ruleKey,
			Mode:       string(InterceptModeManual),
			Status:     "pending",
			CreatedAt:  now,
		}
		waitCh := r.registerPendingApproval(rec)

		r.manager.publish(ActivityEvent{
			ID:       newID("evt"),
			TaskID:   taskID,
			Type:     EventApprovalRequired,
			Actor:    workerName,
			IntentID: intentID,
			Message:  fmt.Sprintf("高危操作待审批：%s — %s", toolName, riskReason),
			Data: map[string]any{
				"approval_id": rec.ID,
				"tool_name":   toolName,
				"risk_reason": riskReason,
				"rule_key":    ruleKey,
				"mode":        rec.Mode,
			},
			Timestamp: now,
		})
		r.emitBroadcast("warn", "approval", fmt.Sprintf("高危操作拦截待审批：%s", toolName), fmt.Sprintf("[%s] %s（审批 ID: %s）", workerName, riskReason, rec.ID), workerName)

		select {
		case dec := <-waitCh:
			if dec.Decision == "reject" {
				return fmt.Errorf("高危操作已被操作员拒绝（%s）：%s", riskReason, dec.Note)
			}
			return nil
		case <-ctx.Done():
			r.cancelPendingApproval(rec.ID, "任务已取消或超时，审批自动中止")
			return fmt.Errorf("高危操作审批已取消：%w", ctx.Err())
		}
	}

	// Custody mode (Agent 高危托管): autonomous reviewer with fail-safe rejection.
	rec := ApprovalRecord{
		ID:         newID("apr"),
		TaskID:     taskID,
		IntentID:   intentID,
		Worker:     workerName,
		ToolName:   toolName,
		Arguments:  truncateSnippet(rawArgs, 500),
		RiskReason: riskReason,
		RuleKey:    ruleKey,
		Mode:       string(InterceptModeCustody),
		Status:     "pending",
		CreatedAt:  now,
	}

	// Deterministic hard gate: never allow a call that violates an explicit task `deny` constraint!
	if strings.HasPrefix(ruleKey, "deny_constraint:") {
		fin := time.Now().UTC()
		rec.Status = "auto_rejected"
		rec.DecisionBy = "custody_agent"
		rec.DecisionNote = fmt.Sprintf("高危托管自动拦截：%s，违反任务明确禁止约束", riskReason)
		rec.DecidedAt = &fin
		r.recordFinalApproval(rec)
		r.publishCustodyDecision(rec)
		return fmt.Errorf("高危托管已拒绝该操作：%s", rec.DecisionNote)
	}

	approved, reason := r.reviewHighRiskWithCustodyAgent(ctx, rec, targetURL, allowedHosts, constraints)
	fin := time.Now().UTC()
	rec.DecisionBy = "custody_agent"
	rec.DecisionNote = reason
	rec.DecidedAt = &fin
	if approved {
		rec.Status = "auto_approved"
		r.recordFinalApproval(rec)
		r.publishCustodyDecision(rec)
		return nil
	}

	rec.Status = "auto_rejected"
	r.recordFinalApproval(rec)
	r.publishCustodyDecision(rec)
	return fmt.Errorf("高危托管已拒绝该操作（%s）：%s", riskReason, reason)
}

func (r *TaskRunner) reviewHighRiskWithCustodyAgent(
	ctx context.Context,
	rec ApprovalRecord,
	targetURL string,
	allowedHosts []string,
	constraints []agent.Constraint,
) (approved bool, reason string) {
	if r.llmClient == nil && (r.manager == nil || !r.manager.llmPool.HasConfiguredProfile()) {
		return false, "托管审查模型未配置，基于安全优先策略自动拒绝"
	}

	var prompt strings.Builder
	fmt.Fprintf(&prompt, "目标站点：%s（授权域名：%s）\n", targetURL, strings.Join(allowedHosts, ", "))
	fmt.Fprintf(&prompt, "待审查高危工具调用：\n- Worker：%s\n- 工具：%s\n- 参数：%s\n- 触发高危原因：%s\n",
		rec.Worker, rec.ToolName, rec.Arguments, rec.RiskReason)
	prompt.WriteString("\n当前任务运行约束：\n")
	for _, c := range constraints {
		fmt.Fprintf(&prompt, "- %s\n", formatConstraintLine(c))
	}
	prompt.WriteString("\n请严格判断该操作是否在授权与非破坏性安全范围内，仅输出 JSON：{\"decision\":\"approve\"或\"reject\",\"reason\":\"简短中文审计理由\"}。若有不确定性请返回 reject。")

	reviewCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	resp, err := r.chatForRole(reviewCtx, agent.RolePlanner, agent.ChatRequest{
		SystemPrompt: "你是 GatePilot 高危操作自动托管审查官（Custody Reviewer）。你的职责是审查触发高危规则的 Worker 工具调用：在满足授权范围与非破坏性原则的前提下可放行；若违反任何 deny 约束、可能触发真实资金/短信轰炸/破坏性删除，或信息不足无法确认安全，必须拒绝（fail-safe）。严格仅返回 JSON。",
		Messages:     []agent.Message{{Role: "user", Content: prompt.String()}},
		Temperature:  0.0,
		MaxTokens:    256,
	})
	if err != nil {
		return false, fmt.Sprintf("托管审查调用模型失败（%v），基于安全优先策略自动拒绝", err)
	}

	content := strings.TrimSpace(resp.Content)
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return false, "托管审查响应格式不明确，基于安全优先策略自动拒绝"
	}
	var verdict struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(content[start:end+1]), &verdict); err != nil {
		return false, "托管审查 JSON 解析失败，基于安全优先策略自动拒绝"
	}
	reason = strings.TrimSpace(verdict.Reason)
	if strings.EqualFold(strings.TrimSpace(verdict.Decision), "approve") {
		if reason == "" {
			reason = "托管审查判定该探测在授权与非破坏性范围内，允许放行"
		}
		return true, reason
	}
	if reason == "" {
		reason = "托管审查判定存在高危风险，自动拒绝"
	}
	return false, reason
}

func (r *TaskRunner) publishCustodyDecision(rec ApprovalRecord) {
	level := "info"
	if rec.Status == "auto_rejected" {
		level = "warn"
	}
	r.manager.publish(ActivityEvent{
		ID:       newID("evt"),
		TaskID:   rec.TaskID,
		Type:     EventApprovalDecided,
		Actor:    "custody_agent",
		IntentID: rec.IntentID,
		Message:  fmt.Sprintf("Agent 高危托管裁决 [%s] %s：%s", rec.Status, rec.ToolName, rec.DecisionNote),
		Data: map[string]any{
			"approval_id": rec.ID,
			"status":      rec.Status,
			"rule_key":    rec.RuleKey,
			"decision_by": rec.DecisionBy,
		},
		Timestamp: time.Now().UTC(),
	})
	r.emitBroadcast(level, "approval", fmt.Sprintf("高危托管裁决：%s (%s)", rec.ToolName, rec.Status), rec.DecisionNote, "custody_agent")
}

func (r *TaskRunner) registerPendingApproval(rec ApprovalRecord) chan approvalDecision {
	ch := make(chan approvalDecision, 1)
	r.upsertApprovalRecord(rec)

	r.manager.approvalMu.Lock()
	r.manager.pendingApprovals[rec.ID] = &pendingApproval{record: rec, ch: ch}
	if _, exists := r.manager.approvalRecords[rec.ID]; !exists {
		r.manager.approvalOrder = append(r.manager.approvalOrder, rec.ID)
	}
	r.manager.approvalRecords[rec.ID] = rec
	r.manager.approvalMu.Unlock()
	return ch
}

func (r *TaskRunner) cancelPendingApproval(approvalID, note string) {
	now := time.Now().UTC()
	r.manager.approvalMu.Lock()
	pa, ok := r.manager.pendingApprovals[approvalID]
	if ok {
		delete(r.manager.pendingApprovals, approvalID)
		rec := pa.record
		rec.Status = "rejected"
		rec.DecisionBy = "system"
		rec.DecisionNote = note
		rec.DecidedAt = &now
		r.manager.approvalRecords[approvalID] = rec
		r.manager.approvalMu.Unlock()
		r.upsertApprovalRecord(rec)
		return
	}
	r.manager.approvalMu.Unlock()
}

func (r *TaskRunner) recordFinalApproval(rec ApprovalRecord) {
	r.upsertApprovalRecord(rec)
	r.manager.approvalMu.Lock()
	if _, exists := r.manager.approvalRecords[rec.ID]; !exists {
		r.manager.approvalOrder = append(r.manager.approvalOrder, rec.ID)
	}
	r.manager.approvalRecords[rec.ID] = rec
	r.manager.approvalMu.Unlock()
}

func (r *TaskRunner) upsertApprovalRecord(rec ApprovalRecord) {
	r.approvalMu.Lock()
	defer r.approvalMu.Unlock()
	for i := range r.approvals {
		if r.approvals[i].ID == rec.ID {
			r.approvals[i] = rec
			return
		}
	}
	r.approvals = append(r.approvals, rec)
}

func (r *TaskRunner) snapshotApprovals() []ApprovalRecord {
	r.approvalMu.RLock()
	defer r.approvalMu.RUnlock()
	if len(r.approvals) == 0 {
		return []ApprovalRecord{}
	}
	return slices.Clone(r.approvals)
}

func (r *TaskRunner) markRuleApprovedSimilar(ruleKey string) {
	if strings.TrimSpace(ruleKey) == "" {
		return
	}
	r.approvalMu.Lock()
	if r.approvedSimilarRules == nil {
		r.approvedSimilarRules = make(map[string]bool)
	}
	r.approvedSimilarRules[ruleKey] = true
	r.approvalMu.Unlock()
}

func (r *TaskRunner) isRuleApprovedSimilar(ruleKey string) bool {
	if strings.TrimSpace(ruleKey) == "" {
		return false
	}
	r.approvalMu.RLock()
	defer r.approvalMu.RUnlock()
	return r.approvedSimilarRules[ruleKey]
}
