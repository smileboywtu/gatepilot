package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
)

// ChatWithMainAgent runs an interactive human-in-the-loop command turn against a live task.
// MainAgent executes real tool calls (set_goals, edit_goal, delete_goal, set_constraints,
// delete_constraint, steer_work, kill_work, list_active_works, add_hint, plus domain inspection tools),
// wakes the Planner when task state changes, and returns a Chinese summary of actions taken.
func (m *Manager) ChatWithMainAgent(ctx context.Context, taskID, userMessage string) (ChatMessage, error) {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return ChatMessage{}, err
	}
	defer release()

	userMessage = strings.TrimSpace(userMessage)
	if userMessage == "" {
		return ChatMessage{}, errors.New("message cannot be empty")
	}
	runner, err := m.getRunner(taskID)
	if err != nil {
		return ChatMessage{}, err
	}

	now := time.Now().UTC()
	userMsg := ChatMessage{
		ID:        newID("chat"),
		TaskID:    taskID,
		Role:      "user",
		Content:   userMessage,
		CreatedAt: now,
	}
	runner.appendChatMessage(userMsg)

	actionsTaken := make([]string, 0)
	mutated := false

	sysPrompt := agent.DefaultMainAgentSystemPrompt
	if spec, ok := m.agents.GetAgent(agent.RoleMainAgent); ok && strings.TrimSpace(spec.SystemPrompt) != "" {
		sysPrompt = spec.SystemPrompt
	}

	snapshotText := runner.formatMainAgentContext()
	history := runner.snapshotChatHistory()

	messages := make([]agent.Message, 0, len(history)+2)
	messages = append(messages, agent.Message{
		Role:    "user",
		Content: fmt.Sprintf("以下是当前任务实时指挥视图：\n%s\n\n请根据人类操作员的最新指令直接调用工具执行，并用简洁中文汇报结果。", snapshotText),
	})
	// Include recent chat history (up to last 10 turns).
	startIdx := 0
	if len(history) > 10 {
		startIdx = len(history) - 10
	}
	for _, h := range history[startIdx:] {
		messages = append(messages, agent.Message{
			Role:    h.Role,
			Content: h.Content,
		})
	}

	toolDefs := agent.MainAgentToolDefinitions()
	var assistantReply string
	llmSucceeded := false

	hasLLM := runner.llmClient != nil || m.llmOverride != nil || m.llmPool.HasConfiguredProfile()
	chatRunRef := newID("chatrun")
	if hasLLM {
		maxTurns := 100 // 0 = unlimited (internal safety ceiling)
		if spec, ok := m.agents.GetAgent(agent.RoleMainAgent); ok && spec.MaxTurns > 0 {
			maxTurns = spec.MaxTurns
		}
		for turn := 1; turn <= maxTurns; turn++ {
			resp, chatErr := runner.chatForMainAgent(ctx, agent.ChatRequest{
				SystemPrompt: sysPrompt,
				Messages:     messages,
				Tools:        toolDefs,
				Temperature:  0.2,
				MaxTokens:    1024,
			})
			if chatErr != nil {
				if ctx.Err() != nil {
					return ChatMessage{}, ctx.Err()
				}
				runner.appendAgentTrace(agent.RoleMainAgent, chatRunRef, "", "error", "", true, userMessage, fmt.Sprintf("MainAgent 调用模型失败：%v", chatErr), chatErr.Error())
				break
			}
			llmSucceeded = true
			if strings.TrimSpace(resp.Content) != "" {
				assistantReply = strings.TrimSpace(resp.Content)
				if len(resp.ToolCalls) > 0 {
					runner.appendAgentTrace(agent.RoleMainAgent, chatRunRef, "", "thinking", "", false, "", assistantReply, assistantReply)
				}
			}
			if len(resp.ToolCalls) == 0 {
				break
			}

			messages = append(messages, agent.Message{
				Role:      "assistant",
				Content:   resp.Content,
				ToolCalls: resp.ToolCalls,
			})

			type mainAgentToolOutcome struct {
				toolOut    string
				actionDesc string
				didMutate  bool
			}

			outcomes := agent.ExecuteToolCallsBatch(ctx, resp.ToolCalls, runner.isToolReadOnly, func(callCtx context.Context, tc agent.ToolCall) mainAgentToolOutcome {
				toolOut, actionDesc, didMutate := runner.executeMainAgentTool(callCtx, tc.Name, tc.Arguments)
				return mainAgentToolOutcome{
					toolOut:    toolOut,
					actionDesc: actionDesc,
					didMutate:  didMutate,
				}
			})

			for i, tc := range resp.ToolCalls {
				outcome := outcomes[i]
				if outcome.actionDesc != "" {
					actionsTaken = append(actionsTaken, outcome.actionDesc)
				}
				if outcome.didMutate {
					mutated = true
				}
				stepSummary := outcome.actionDesc
				if stepSummary == "" {
					stepSummary = fmt.Sprintf("%s: %s", tc.Name, outcome.toolOut)
				}
				runner.appendAgentTrace(
					agent.RoleMainAgent,
					chatRunRef,
					"",
					"tool_result",
					tc.Name,
					strings.Contains(outcome.toolOut, `"ok":false`),
					tc.Arguments,
					stepSummary,
					outcome.toolOut,
				)
				messages = append(messages, agent.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Name,
					Content:    outcome.toolOut,
				})
			}
		}
	}

	// Graceful deterministic fallback when LLM is unavailable or returned nothing.
	if !llmSucceeded {
		extracted := ExtractChineseConstraints(userMessage)
		for _, c := range extracted {
			if added, addErr := runner.addConstraintInternal(c.Type, c.Rule, "mainagent", false); addErr == nil {
				actionsTaken = append(actionsTaken, fmt.Sprintf("set_constraints: 新增 [%s] %s (%s)", strings.ToUpper(added.Type), added.Rule, added.ID))
				mutated = true
			}
		}
		if len(extracted) == 0 {
			node := runner.addHumanHint(userMessage)
			actionsTaken = append(actionsTaken, fmt.Sprintf("add_hint: 注入人工线索节点 %s", node.ID))
			mutated = true
		}
		assistantReply = fmt.Sprintf("已接收指挥指令（当前采用确定性规则模式执行）：%s。", strings.Join(actionsTaken, "；"))
	} else if assistantReply == "" {
		if len(actionsTaken) > 0 {
			assistantReply = fmt.Sprintf("已执行以下指挥操作：%s。Planner 已被唤醒并将据此调整探索策略。", strings.Join(actionsTaken, "；"))
		} else {
			assistantReply = "已收到指令，当前任务状态正常。"
		}
	}

	if mutated {
		runner.emitTrigger(TriggerEvent{
			Kind:   TriggerHumanHint,
			Detail: fmt.Sprintf("MainAgent 指挥更新：%s", truncateSnippet(userMessage, 120)),
			At:     time.Now().UTC(),
		})
	}

	replyMsg := ChatMessage{
		ID:           newID("chat"),
		TaskID:       taskID,
		Role:         "assistant",
		Content:      assistantReply,
		ActionsTaken: actionsTaken,
		CreatedAt:    time.Now().UTC(),
	}
	runner.appendChatMessage(replyMsg)
	runner.appendAgentTrace(agent.RoleMainAgent, chatRunRef, "", "result", "", false, userMessage, assistantReply, assistantReply)

	m.publish(ActivityEvent{
		ID:       newID("evt"),
		TaskID:   taskID,
		Type:     EventMainAgentChat,
		Actor:    agent.RoleMainAgent,
		Message:  truncateSnippet(assistantReply, 200),
		Data:     map[string]any{"chat_id": replyMsg.ID, "actions_taken": actionsTaken},
		Timestamp: replyMsg.CreatedAt,
	})
	return replyMsg, nil
}

// ListTaskChat returns the recorded MainAgent chat messages for taskID (oldest first).
func (m *Manager) ListTaskChat(taskID string) []ChatMessage {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return []ChatMessage{}
	}
	return runner.snapshotChatHistory()
}

func (r *TaskRunner) chatForMainAgent(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	r.mu.RLock()
	override := r.llmClient
	taskChain := slices.Clone(r.task.LLMChain)
	plannerOverride := r.task.PlannerProfileID
	r.mu.RUnlock()

	req.Messages = agent.EnsureToolCallPairing(req.Messages)

	maxContextTokens := r.maxContextTokensForChain(taskChain, plannerOverride)
	breaker := r.compactionBreakerFor(agent.RoleMainAgent)
	skillPrompt := r.standingSkillPrompt()
	didCompact := false
	if breaker.Allow() {
		if compacted, ok := agent.CompactMessagesWithSkills(req.Messages, maxContextTokens, skillPrompt); ok {
			req.Messages = agent.EnsureToolCallPairing(compacted)
			didCompact = true
			breaker.RecordCompaction()
		}
	}

	if override == nil && r.manager != nil {
		r.manager.mu.RLock()
		override = r.manager.llmOverride
		r.manager.mu.RUnlock()
	}

	invoke := func(chatReq agent.ChatRequest) (agent.ChatResponse, error) {
		chatReq.Messages = agent.EnsureToolCallPairing(chatReq.Messages)
		if override != nil {
			return override.ChatWithTools(ctx, chatReq)
		}
		resp, _, err := r.manager.llmPool.ChatForRole(ctx, agent.RoleMainAgent, taskChain, plannerOverride, chatReq, nil)
		return resp, err
	}

	resp, err := invoke(req)
	if err == nil {
		if !didCompact {
			breaker.RecordSuccess()
		}
		return resp, nil
	}

	if agent.IsContextLengthError(err) && breaker.Allow() {
		emergencyBudget := maxContextTokens / 2
		if est := agent.EstimateMessagesTokens(req.Messages) / 2; est > 0 && est < emergencyBudget {
			emergencyBudget = est
		}
		if emergencyBudget < 256 {
			emergencyBudget = 256
		}
		compacted, _ := agent.CompactMessagesWithSkills(req.Messages, emergencyBudget, skillPrompt)
		req.Messages = agent.EnsureToolCallPairing(compacted)
		breaker.RecordCompaction()
		return invoke(req)
	}

	return resp, err
}

func (r *TaskRunner) executeMainAgentTool(ctx context.Context, toolName, rawArgs string) (toolOut string, actionSummary string, mutated bool) {
	if strings.TrimSpace(rawArgs) == "" {
		rawArgs = "{}"
	}
	if r.manager != nil && r.manager.tools != nil {
		r.manager.tools.IncrementCallCount(toolName)
	}

	switch toolName {
	case "set_goals":
		out := r.applySetGoals(rawArgs)
		return out, "set_goals: 动态追加测试目标", strings.Contains(out, `"ok":true`)

	case "edit_goal":
		var args struct {
			GoalID string `json:"goal_id"`
			Text   string `json:"text"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return mustJSONString(map[string]any{"ok": false, "error": err.Error()}), "", false
		}
		updated, err := r.editGoalInternal(args.GoalID, args.Text, args.Status, agent.RoleMainAgent)
		if err != nil {
			return mustJSONString(map[string]any{"ok": false, "error": err.Error()}), "", false
		}
		return mustJSONString(map[string]any{"ok": true, "goal": updated}), fmt.Sprintf("edit_goal: 更新目标 %s", updated.ID), true

	case "delete_goal":
		var args struct {
			GoalID string `json:"goal_id"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return mustJSONString(map[string]any{"ok": false, "error": err.Error()}), "", false
		}
		if err := r.deleteGoalInternal(args.GoalID, agent.RoleMainAgent); err != nil {
			return mustJSONString(map[string]any{"ok": false, "error": err.Error()}), "", false
		}
		return mustJSONString(map[string]any{"ok": true, "goal_id": args.GoalID}), fmt.Sprintf("delete_goal: 删除/取消目标 %s", args.GoalID), true

	case "set_constraints":
		out := r.applySetConstraints(rawArgs)
		return out, "set_constraints: 新增运行约束", strings.Contains(out, `"ok":true`)

	case "delete_constraint":
		var args struct {
			ConstraintID string `json:"constraint_id"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return mustJSONString(map[string]any{"ok": false, "error": err.Error()}), "", false
		}
		if err := r.deleteConstraintInternal(args.ConstraintID, agent.RoleMainAgent); err != nil {
			return mustJSONString(map[string]any{"ok": false, "error": err.Error()}), "", false
		}
		return mustJSONString(map[string]any{"ok": true, "constraint_id": args.ConstraintID}), fmt.Sprintf("delete_constraint: 删除约束 %s", args.ConstraintID), true

	case "steer_work":
		out := r.applySteerWork(rawArgs)
		var args struct {
			IntentID string `json:"intent_id"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &args)
		return out, fmt.Sprintf("steer_work: 纠偏运行中意图 %s", strings.TrimSpace(args.IntentID)), strings.Contains(out, `"ok":true`)

	case "kill_work":
		out := r.applyKillWork(ctx, rawArgs)
		var args struct {
			IntentID string `json:"intent_id"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &args)
		return out, fmt.Sprintf("kill_work: 中止意图 %s", strings.TrimSpace(args.IntentID)), strings.Contains(out, `"ok":true`)

	case "list_active_works":
		out := r.applyListActiveWorks()
		return out, "list_active_works: 查询在途 Worker", false

	case "add_hint":
		var args struct {
			Hint    string `json:"hint"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return mustJSONString(map[string]any{"ok": false, "error": err.Error()}), "", false
		}
		hint := strings.TrimSpace(args.Hint)
		if hint == "" {
			hint = strings.TrimSpace(args.Content)
		}
		if hint == "" {
			return `{"ok":false,"error":"hint is required"}`, "", false
		}
		node := r.addHumanHint(hint)
		return mustJSONString(map[string]any{"ok": true, "hint_id": node.ID}), fmt.Sprintf("add_hint: 注入人工线索 %s", node.ID), true

	default:
		out, err := r.ExecuteDomainTool(ctx, toolName, rawArgs)
		if err != nil {
			return mustJSONString(map[string]any{"ok": false, "error": err.Error()}), "", false
		}
		return out, fmt.Sprintf("%s: 查询任务信息", toolName), false
	}
}

func (r *TaskRunner) appendChatMessage(msg ChatMessage) {
	r.chatMu.Lock()
	r.chatHistory = append(r.chatHistory, msg)
	if len(r.chatHistory) > 200 {
		r.chatHistory = r.chatHistory[len(r.chatHistory)-200:]
	}
	r.chatMu.Unlock()

	if r.manager != nil && r.manager.store != nil {
		r.mu.RLock()
		targetURL := r.task.TargetURL
		r.mu.RUnlock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = r.manager.store.SaveConversationMessage(ctx, db.ConversationMessageRecord{
			ID:           msg.ID,
			TaskID:       msg.TaskID,
			SourceTaskID: msg.TaskID,
			TargetURL:    targetURL,
			Role:         msg.Role,
			Content:      msg.Content,
			ActionsTaken: slices.Clone(msg.ActionsTaken),
			CreatedAt:    msg.CreatedAt,
		})
		cancel()
	}
}

func (r *TaskRunner) snapshotChatHistory() []ChatMessage {
	r.chatMu.RLock()
	defer r.chatMu.RUnlock()
	if len(r.chatHistory) == 0 {
		return []ChatMessage{}
	}
	out := make([]ChatMessage, len(r.chatHistory))
	for i, m := range r.chatHistory {
		cp := m
		cp.ActionsTaken = slices.Clone(m.ActionsTaken)
		out[i] = cp
	}
	return out
}

func (r *TaskRunner) formatMainAgentContext() string {
	activeWorks := r.listActiveWorksSnapshot()

	r.mu.RLock()
	defer r.mu.RUnlock()

	var b strings.Builder
	fmt.Fprintf(&b, "- 任务 ID: %s（状态: %s，高危拦截模式: %s）\n", r.task.ID, r.task.Status, r.task.InterceptMode)
	fmt.Fprintf(&b, "- 目标 URL: %s\n", r.task.TargetURL)
	fmt.Fprintf(&b, "- 核心红队主目标: %s\n", r.task.PrimaryObjective)
	if r.task.MaxRequests > 0 {
		fmt.Fprintf(&b, "- 请求消耗: %d / %d，已发现缺陷: %d\n", r.task.RequestsUsed, r.task.MaxRequests, len(r.findings))
	} else {
		fmt.Fprintf(&b, "- 请求消耗: %d 次（不限上限），已发现缺陷: %d\n", r.task.RequestsUsed, len(r.findings))
	}

	b.WriteString("\n【当前目标列表 (Goals)】\n")
	for _, g := range r.task.Goals {
		tag := "SUB-GOAL"
		if g.IsPrimary {
			tag = "PRIMARY"
		}
		st := g.Status
		if st == "" {
			if r.goalProven[g.ID] {
				st = "proven"
			} else {
				st = "pending"
			}
		}
		fmt.Fprintf(&b, "- [%s] (%s/%s) %s: %s\n", g.ID, tag, st, g.Title, truncateSnippet(g.Description, 140))
	}

	b.WriteString("\n【当前运行约束 (Constraints)】\n")
	for _, c := range r.task.Constraints {
		fmt.Fprintf(&b, "- [%s] %s\n", c.ID, formatConstraintLine(c))
	}

	b.WriteString("\n【当前在途 Worker (Active Works)】\n")
	if len(activeWorks) == 0 {
		b.WriteString("- 暂无运行中的 Worker 意图\n")
	} else {
		for _, aw := range activeWorks {
			fmt.Fprintf(&b, "- intent_id=%s worker=%s title=%s elapsed=%.1fs last_tool=%s\n",
				aw.IntentID, aw.WorkerName, aw.Title, aw.ElapsedSeconds, aw.LastToolCall)
		}
	}
	return b.String()
}
