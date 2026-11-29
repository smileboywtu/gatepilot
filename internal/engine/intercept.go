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

const (
	CustodyFallbackEscalateManual = "escalate_manual"
	CustodyFallbackAutoReject     = "auto_reject"

	DefaultCustodySystemPrompt = "你是 GatePilot 高危操作自动托管审查官（Custody Reviewer）。你的职责是审查触发高危规则的 Worker 工具调用：在满足授权范围与非破坏性原则的前提下可放行；若违反任何 deny 约束、可能触发真实资金/短信轰炸/破坏性删除，或信息不足无法确认安全，必须拒绝或交由人工审查。严格仅返回 JSON：{\"decision\":\"approve\"或\"reject\"或\"uncertain\",\"reason\":\"简短中文审计理由\"}。"
)

// CustomInterceptRule defines a user-configured high-risk tool interception rule.
type CustomInterceptRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ToolPattern string `json:"tool_pattern"`
	ArgPattern  string `json:"arg_pattern"`
	RiskReason  string `json:"risk_reason"`
	Enabled     bool   `json:"enabled"`
}

// InterceptConfig controls global high-risk interception rules and LLM Custody reviewer behavior.
type InterceptConfig struct {
	DefaultMode          InterceptMode         `json:"default_mode"`
	BurstRepeatEnabled   bool                  `json:"burst_repeat_enabled"`
	BurstRepeatThreshold int                   `json:"burst_repeat_threshold"`
	SensitiveURLEnabled  bool                  `json:"sensitive_url_enabled"`
	SensitiveKeywords    []string              `json:"sensitive_keywords"`
	MCPInterceptEnabled  bool                  `json:"mcp_intercept_enabled"`
	CustomRules          []CustomInterceptRule `json:"custom_rules"`
	CustodyProfileID     string                `json:"custody_profile_id"`
	CustodyFallback      string                `json:"custody_fallback"`
	CustodySystemPrompt  string                `json:"custody_system_prompt"`
}

// DefaultInterceptConfig returns the default high-risk interception and LLM custody configuration.
func DefaultInterceptConfig() InterceptConfig {
	return InterceptConfig{
		DefaultMode:          InterceptModeOff,
		BurstRepeatEnabled:   true,
		BurstRepeatThreshold: 5,
		SensitiveURLEnabled:  true,
		SensitiveKeywords:    slices.Clone(builtinSensitiveKeywords),
		MCPInterceptEnabled:  true,
		CustomRules:          []CustomInterceptRule{},
		CustodyProfileID:     "",
		CustodyFallback:      CustodyFallbackEscalateManual,
		CustodySystemPrompt:  DefaultCustodySystemPrompt,
	}
}

// Normalize sanitizes and fills defaults for an InterceptConfig.
func (c InterceptConfig) Normalize() InterceptConfig {
	out := c
	out.DefaultMode = NormalizeInterceptMode(string(c.DefaultMode))
	if out.BurstRepeatThreshold <= 0 {
		out.BurstRepeatThreshold = 5
	} else if out.BurstRepeatThreshold < 2 {
		out.BurstRepeatThreshold = 2
	} else if out.BurstRepeatThreshold > 1000 {
		out.BurstRepeatThreshold = 1000
	}

	keywords := make([]string, 0, len(c.SensitiveKeywords))
	for _, kw := range c.SensitiveKeywords {
		norm := strings.ToLower(strings.TrimSpace(kw))
		if norm == "" || slices.Contains(keywords, norm) {
			continue
		}
		keywords = append(keywords, norm)
	}
	out.SensitiveKeywords = keywords

	rules := make([]CustomInterceptRule, 0, len(c.CustomRules))
	for _, rule := range c.CustomRules {
		r := CustomInterceptRule{
			ID:          strings.TrimSpace(rule.ID),
			Name:        strings.TrimSpace(rule.Name),
			ToolPattern: strings.TrimSpace(rule.ToolPattern),
			ArgPattern:  strings.TrimSpace(rule.ArgPattern),
			RiskReason:  strings.TrimSpace(rule.RiskReason),
			Enabled:     rule.Enabled,
		}
		if r.ID == "" {
			r.ID = newID("rule")
		}
		if r.Name == "" {
			r.Name = "自定义高危规则"
		}
		if r.ToolPattern == "" {
			r.ToolPattern = "*"
		}
		if r.RiskReason == "" {
			r.RiskReason = fmt.Sprintf("命中自定义高危拦截规则「%s」", r.Name)
		}
		rules = append(rules, r)
	}
	out.CustomRules = rules

	out.CustodyProfileID = strings.TrimSpace(c.CustodyProfileID)
	switch strings.ToLower(strings.TrimSpace(c.CustodyFallback)) {
	case CustodyFallbackAutoReject:
		out.CustodyFallback = CustodyFallbackAutoReject
	default:
		out.CustodyFallback = CustodyFallbackEscalateManual
	}

	out.CustodySystemPrompt = strings.TrimSpace(c.CustodySystemPrompt)
	if out.CustodySystemPrompt == "" {
		out.CustodySystemPrompt = DefaultCustodySystemPrompt
	}
	return out
}

func (c InterceptConfig) clone() InterceptConfig {
	out := c
	out.SensitiveKeywords = slices.Clone(c.SensitiveKeywords)
	if out.SensitiveKeywords == nil {
		out.SensitiveKeywords = []string{}
	}
	out.CustomRules = slices.Clone(c.CustomRules)
	if out.CustomRules == nil {
		out.CustomRules = []CustomInterceptRule{}
	}
	return out
}

// GetInterceptConfig returns a thread-safe copy of the live InterceptConfig.
func (m *Manager) GetInterceptConfig() InterceptConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.interceptCfg.clone()
}

// SetInterceptConfig normalizes and updates the live InterceptConfig.
func (m *Manager) SetInterceptConfig(cfg InterceptConfig) InterceptConfig {
	norm := cfg.Normalize()
	m.mu.Lock()
	m.interceptCfg = norm
	m.mu.Unlock()
	return norm.clone()
}

var (
	builtinSensitiveKeywords = []string{
		"pay",
		"order",
		"delete",
		"admin",
		"sms",
		"send-sms",
		"send_sms",
	}
	rePathToken = regexp.MustCompile(`/[a-zA-Z0-9._/-]+`)
	reWordToken = regexp.MustCompile(`[a-zA-Z0-9_-]{3,}`)
)

// EvaluateHighRisk inspects a Worker tool call against default high-risk rules and task deny constraints.
// Returns (true, ruleKey, riskReason) when the call must be gated by manual approval or Agent Custody.
func EvaluateHighRisk(toolName, rawArgs string, constraints []agent.Constraint) (bool, string, string) {
	return EvaluateHighRiskWithConfig(toolName, rawArgs, constraints, DefaultInterceptConfig())
}

// EvaluateHighRiskWithConfig inspects a Worker tool call against the live InterceptConfig and task deny constraints.
func EvaluateHighRiskWithConfig(toolName, rawArgs string, constraints []agent.Constraint, cfg InterceptConfig) (bool, string, string) {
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

	// 2. User-configured custom intercept rules.
	for _, rule := range cfg.CustomRules {
		if !rule.Enabled {
			continue
		}
		if !matchToolPattern(rule.ToolPattern, tool) {
			continue
		}
		if !matchArgPattern(rule.ArgPattern, rawArgs, lowerArgs, targetURL, lowerURL) {
			continue
		}
		reason := strings.TrimSpace(rule.RiskReason)
		if reason == "" {
			reason = fmt.Sprintf("命中自定义高危拦截规则「%s」", rule.Name)
		}
		ruleKey := "custom:" + strings.TrimSpace(rule.ID)
		if ruleKey == "custom:" {
			ruleKey = "custom:" + strings.ToLower(strings.TrimSpace(rule.Name))
		}
		return true, ruleKey, reason
	}

	// 3. Remote MCP tool call.
	if cfg.MCPInterceptEnabled && strings.HasPrefix(tool, "mcp_") {
		return true, "mcp:" + tool, fmt.Sprintf("外部 MCP 工具调用：%s", toolName)
	}

	// 4. High-frequency http_probe (repeat >= threshold).
	threshold := cfg.BurstRepeatThreshold
	if threshold < 2 {
		threshold = 2
	}
	if cfg.BurstRepeatEnabled && tool == "http_probe" && parsed.Repeat >= threshold {
		return true, "http_probe:high_repeat", fmt.Sprintf("高频并发压测请求（repeat=%d，阈值=%d，目标=%s）", parsed.Repeat, threshold, targetURL)
	}

	// 5. Sensitive URL keywords on http_probe / fetch_page_and_js.
	if cfg.SensitiveURLEnabled && (tool == "http_probe" || tool == "fetch_page_and_js") && lowerURL != "" {
		for _, kw := range cfg.SensitiveKeywords {
			normKW := strings.ToLower(strings.TrimSpace(kw))
			if normKW == "" {
				continue
			}
			if strings.Contains(lowerURL, normKW) {
				return true, "url:sensitive:" + normKW, fmt.Sprintf("目标 URL 命中敏感高危关键词 %q（%s）", normKW, targetURL)
			}
		}
	}

	return false, "", ""
}

func matchToolPattern(pattern, tool string) bool {
	pat := strings.ToLower(strings.TrimSpace(pattern))
	if pat == "" || pat == "*" {
		return true
	}
	if !strings.Contains(pat, "*") {
		return pat == tool
	}
	// Convert simple wildcard '*' pattern to anchored regex.
	parts := strings.Split(pat, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	re, err := regexp.Compile("^" + strings.Join(parts, ".*") + "$")
	if err != nil {
		return false
	}
	return re.MatchString(tool)
}

func matchArgPattern(pattern, rawArgs, lowerArgs, targetURL, lowerURL string) bool {
	pat := strings.TrimSpace(pattern)
	if pat == "" {
		return true
	}
	lowerPat := strings.ToLower(pat)
	if (lowerURL != "" && strings.Contains(lowerURL, lowerPat)) ||
		(lowerArgs != "" && strings.Contains(lowerArgs, lowerPat)) {
		return true
	}
	re, err := regexp.Compile("(?i)" + pat)
	if err != nil {
		return false
	}
	return (targetURL != "" && re.MatchString(targetURL)) || (rawArgs != "" && re.MatchString(rawArgs))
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

	cfg := DefaultInterceptConfig()
	if r.manager != nil {
		cfg = r.manager.GetInterceptConfig()
	}

	highRisk, ruleKey, riskReason := EvaluateHighRiskWithConfig(toolName, rawArgs, constraints, cfg)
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
		return r.waitForManualApproval(ctx, rec)
	}

	// Custody mode (Agent 高危托管): autonomous reviewer with configurable fallback.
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

	approved, uncertainOrFailed, reason := r.reviewHighRiskWithCustodyAgent(ctx, rec, targetURL, allowedHosts, constraints, cfg)
	if uncertainOrFailed && cfg.CustodyFallback == CustodyFallbackEscalateManual {
		rec.RiskReason = fmt.Sprintf("%s（托管审查未能确认，已转人工审批：%s）", riskReason, reason)
		return r.waitForManualApproval(ctx, rec)
	}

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

func (r *TaskRunner) waitForManualApproval(ctx context.Context, rec ApprovalRecord) error {
	waitCh := r.registerPendingApproval(rec)

	r.manager.publish(ActivityEvent{
		ID:       newID("evt"),
		TaskID:   rec.TaskID,
		Type:     EventApprovalRequired,
		Actor:    rec.Worker,
		IntentID: rec.IntentID,
		Message:  fmt.Sprintf("高危操作待审批：%s — %s", rec.ToolName, rec.RiskReason),
		Data: map[string]any{
			"approval_id": rec.ID,
			"tool_name":   rec.ToolName,
			"risk_reason": rec.RiskReason,
			"rule_key":    rec.RuleKey,
			"mode":        rec.Mode,
		},
		Timestamp: rec.CreatedAt,
	})
	r.emitBroadcast("warn", "approval", fmt.Sprintf("高危操作拦截待审批：%s", rec.ToolName), fmt.Sprintf("[%s] %s（审批 ID: %s）", rec.Worker, rec.RiskReason, rec.ID), rec.Worker)

	select {
	case dec := <-waitCh:
		if dec.Decision == "reject" {
			return fmt.Errorf("高危操作已被操作员拒绝（%s）：%s", rec.RiskReason, dec.Note)
		}
		return nil
	case <-ctx.Done():
		r.cancelPendingApproval(rec.ID, "任务已取消或超时，审批自动中止")
		return fmt.Errorf("高危操作审批已取消：%w", ctx.Err())
	}
}

func (r *TaskRunner) chatForCustody(ctx context.Context, custodyProfileID string, req agent.ChatRequest) (agent.ChatResponse, error) {
	r.mu.RLock()
	override := r.llmClient
	taskChain := slices.Clone(r.task.LLMChain)
	r.mu.RUnlock()

	if override != nil {
		return override.ChatWithTools(ctx, req)
	}
	if r.manager == nil || r.manager.llmPool == nil {
		return agent.ChatResponse{}, agent.ErrLLMNotConfigured
	}

	resp, _, err := r.manager.llmPool.ChatForRole(ctx, "custody_reviewer", taskChain, strings.TrimSpace(custodyProfileID), req, func(from, to agent.LLMProfile, failErr error) {
		r.emitBroadcast(
			"warn",
			"llm_failover",
			fmt.Sprintf("高危托管审查模型切换：%s -> %s", from.Name, to.Name),
			fmt.Sprintf("托管审查调用 %s 失败（%v），已自动降级切换至 %s", from.Model, failErr, to.Model),
			"custody_agent",
		)
	})
	return resp, err
}

func (r *TaskRunner) reviewHighRiskWithCustodyAgent(
	ctx context.Context,
	rec ApprovalRecord,
	targetURL string,
	allowedHosts []string,
	constraints []agent.Constraint,
	cfg InterceptConfig,
) (approved bool, uncertainOrFailed bool, reason string) {
	if r.llmClient == nil && (r.manager == nil || !r.manager.llmPool.HasConfiguredProfile()) {
		return false, true, "托管审查模型未配置"
	}

	var prompt strings.Builder
	fmt.Fprintf(&prompt, "目标站点：%s（授权域名：%s）\n", targetURL, strings.Join(allowedHosts, ", "))
	fmt.Fprintf(&prompt, "待审查高危工具调用：\n- Worker：%s\n- 工具：%s\n- 参数：%s\n- 触发高危原因：%s\n",
		rec.Worker, rec.ToolName, rec.Arguments, rec.RiskReason)
	prompt.WriteString("\n当前任务运行约束：\n")
	for _, c := range constraints {
		fmt.Fprintf(&prompt, "- %s\n", formatConstraintLine(c))
	}
	prompt.WriteString("\n请严格判断该操作是否在授权与非破坏性安全范围内，仅输出 JSON：{\"decision\":\"approve\"或\"reject\"或\"uncertain\",\"reason\":\"简短中文审计理由\"}。若有不确定性请返回 uncertain。")

	systemPrompt := strings.TrimSpace(cfg.CustodySystemPrompt)
	if systemPrompt == "" {
		systemPrompt = DefaultCustodySystemPrompt
	}

	reviewCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	resp, err := r.chatForCustody(reviewCtx, cfg.CustodyProfileID, agent.ChatRequest{
		SystemPrompt: systemPrompt,
		Messages:     []agent.Message{{Role: "user", Content: prompt.String()}},
		Temperature:  0.0,
		MaxTokens:    256,
	})
	if err != nil {
		return false, true, fmt.Sprintf("托管审查调用模型失败（%v）", err)
	}

	content := strings.TrimSpace(resp.Content)
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return false, true, "托管审查响应格式不明确"
	}
	var verdict struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(content[start:end+1]), &verdict); err != nil {
		return false, true, "托管审查 JSON 解析失败"
	}
	reason = strings.TrimSpace(verdict.Reason)
	switch strings.ToLower(strings.TrimSpace(verdict.Decision)) {
	case "approve":
		if reason == "" {
			reason = "托管审查判定该探测在授权与非破坏性范围内，允许放行"
		}
		return true, false, reason
	case "reject":
		if reason == "" {
			reason = "托管审查判定存在高危风险，自动拒绝"
		}
		return false, false, reason
	default:
		if reason == "" {
			reason = "托管审查无法确定操作安全性"
		}
		return false, true, reason
	}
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
