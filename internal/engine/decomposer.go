package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

// DecomposeResult summarizes goals and constraints extracted during Round-0 decomposition.
type DecomposeResult struct {
	AddedGoals       []agent.GoalSpec   `json:"added_goals,omitempty"`
	AddedConstraints []agent.Constraint `json:"added_constraints,omitempty"`
	UsedLLM          bool               `json:"used_llm"`
}

var (
	reClauseSplit = regexp.MustCompile(`[。；;！!\n\r]+|，|、`)
	denyMarkers   = []string{"禁止", "严禁", "不要", "不得", "不能", "切勿", "勿碰", "勿测", "不可", "不许", "避免触碰"}
	allowMarkers  = []string{"仅限", "只测", "只能", "只允许", "仅允许", "限定在", "仅针对"}
)

// DecomposeGoalsAndConstraints runs the Round-0 Goals & Constraint Decomposer before Planner Round 1.
// It invokes the `goals` agent via LLM (using set_goals / set_constraints tools or JSON output) and always
// supplements with deterministic Chinese clause extraction for 禁止/不要/不得/仅限/只测 so constraints are never lost.
func DecomposeGoalsAndConstraints(ctx context.Context, r *TaskRunner) (DecomposeResult, error) {
	if r == nil {
		return DecomposeResult{}, nil
	}

	r.mu.RLock()
	primaryObj := strings.TrimSpace(r.task.PrimaryObjective)
	note := strings.TrimSpace(r.task.Note)
	targetURL := r.task.TargetURL
	existingGoals := make([]agent.GoalSpec, len(r.task.Goals))
	copy(existingGoals, r.task.Goals)
	existingConstraints := make([]agent.Constraint, len(r.task.Constraints))
	copy(existingConstraints, r.task.Constraints)
	r.mu.RUnlock()

	hasCustomPrimary := primaryObj != "" && primaryObj != agent.DefaultPrimaryObjective
	if !hasCustomPrimary && note == "" {
		return DecomposeResult{}, nil
	}

	res := DecomposeResult{}
	beforeGoalCount := len(existingGoals)
	beforeConstraintCount := len(existingConstraints)

	// 1. Try LLM-driven decomposition via the `goals` agent when an LLM is configured.
	if r.llmClient != nil || (r.manager != nil && r.manager.llmPool.HasConfiguredProfile()) {
		sysPrompt := agent.DefaultGoalsSystemPrompt
		if r.manager != nil && r.manager.agents != nil {
			if spec, ok := r.manager.agents.GetAgent(agent.RoleGoals); ok && strings.TrimSpace(spec.SystemPrompt) != "" {
				sysPrompt = spec.SystemPrompt
			}
		}

		var prompt strings.Builder
		fmt.Fprintf(&prompt, "目标 URL：%s\n", targetURL)
		if primaryObj != "" {
			fmt.Fprintf(&prompt, "核心红队主目标：%s\n", primaryObj)
		}
		if note != "" {
			fmt.Fprintf(&prompt, "用户备注与范围说明：%s\n", note)
		}
		prompt.WriteString("\n已有战术子目标：\n")
		for _, g := range existingGoals {
			if g.IsPrimary {
				continue
			}
			fmt.Fprintf(&prompt, "- %s\n", g.Title)
		}
		prompt.WriteString("\n请调用 set_constraints 提取所有明确的允许（allow）与禁止（deny）操作约束；若用户提出了模板未覆盖的专项子目标，请调用 set_goals 追加。")

		llmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		resp, err := r.chatForRole(llmCtx, agent.RoleGoals, agent.ChatRequest{
			SystemPrompt: sysPrompt,
			Messages: []agent.Message{
				{Role: "user", Content: prompt.String()},
			},
			Tools:       agent.GoalsDecomposerToolDefinitions(),
			Temperature: 0.1,
			MaxTokens:   1024,
		})
		cancel()

		if err != nil {
			r.appendAgentTrace(agent.RoleGoals, "round_0", "", "error", "", true, "", fmt.Sprintf("Goals 拆解调用模型失败：%v", err), err.Error())
		} else {
			res.UsedLLM = true
			for _, tc := range resp.ToolCalls {
				switch tc.Name {
				case "set_goals":
					if r.manager != nil && r.manager.tools != nil {
						r.manager.tools.IncrementCallCount("set_goals")
					}
					out := r.applySetGoals(tc.Arguments)
					r.appendAgentTrace(agent.RoleGoals, "round_0", "", "tool_result", tc.Name, strings.Contains(out, `"ok":false`), tc.Arguments, out, out)
				case "set_constraints":
					if r.manager != nil && r.manager.tools != nil {
						r.manager.tools.IncrementCallCount("set_constraints")
					}
					out := r.applySetConstraints(tc.Arguments)
					r.appendAgentTrace(agent.RoleGoals, "round_0", "", "tool_result", tc.Name, strings.Contains(out, `"ok":false`), tc.Arguments, out, out)
				}
			}
			// Also support plain JSON response if model returned structured JSON without tool calls.
			if len(resp.ToolCalls) == 0 && strings.TrimSpace(resp.Content) != "" {
				applyDecomposerJSONFallback(r, resp.Content)
				r.appendAgentTrace(agent.RoleGoals, "round_0", "", "thinking", "", false, "", resp.Content, resp.Content)
			}
		}
	}

	// 2. Deterministic Chinese rule extraction fallback / supplement (deduplicated).
	combinedText := strings.TrimSpace(note)
	if hasCustomPrimary {
		if combinedText != "" {
			combinedText += "\n" + primaryObj
		} else {
			combinedText = primaryObj
		}
	}
	extracted := ExtractChineseConstraints(combinedText)
	if len(extracted) > 0 {
		for _, c := range extracted {
			if !r.hasSimilarConstraint(c.Type, c.Rule) {
				_, _ = r.addConstraintInternal(c.Type, c.Rule, "decomposer", false)
			}
		}
	}

	r.mu.RLock()
	if len(r.task.Goals) > beforeGoalCount {
		res.AddedGoals = append(res.AddedGoals, r.task.Goals[beforeGoalCount:]...)
	}
	if len(r.task.Constraints) > beforeConstraintCount {
		res.AddedConstraints = append(res.AddedConstraints, r.task.Constraints[beforeConstraintCount:]...)
	}
	r.mu.RUnlock()

	if len(res.AddedGoals) > 0 || len(res.AddedConstraints) > 0 {
		msg := fmt.Sprintf("Round-0 目标与约束拆解完成（+%d 目标 / +%d 约束）", len(res.AddedGoals), len(res.AddedConstraints))
		r.appendAgentTrace(agent.RoleGoals, "round_0", "", "result", "", false, "", msg, msg)
		r.emitBroadcast(
			"info",
			"planner",
			msg,
			"已将结构化约束与专项子目标注入双图谱，Planner 将在 Round 1 严格遵循",
			agent.RoleGoals,
		)
	}
	return res, nil
}

// ExtractChineseConstraints deterministically extracts structured allow/deny constraints
// from Chinese operator notes/objectives (e.g., "禁止访问 /pay 接口，不要发真实短信，仅限测试 /register").
func ExtractChineseConstraints(text string) []agent.Constraint {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	rawClauses := reClauseSplit.Split(text, -1)
	out := make([]agent.Constraint, 0)
	seen := make(map[string]struct{})

	for _, raw := range rawClauses {
		clause := strings.TrimSpace(raw)
		if len([]rune(clause)) < 3 {
			continue
		}
		var ctype string
		for _, m := range denyMarkers {
			if strings.Contains(clause, m) {
				ctype = "deny"
				break
			}
		}
		if ctype == "" {
			for _, m := range allowMarkers {
				if strings.Contains(clause, m) {
					ctype = "allow"
					break
				}
			}
		}
		if ctype == "" {
			continue
		}
		key := ctype + "|" + strings.ToLower(clause)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, agent.Constraint{
			Type:     ctype,
			Rule:     clause,
			Severity: "decomposer",
		})
	}
	return out
}

func applyDecomposerJSONFallback(r *TaskRunner, content string) {
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return
	}
	var parsed struct {
		Goals []struct {
			Text     string `json:"text"`
			Category string `json:"category"`
		} `json:"goals"`
		Constraints []struct {
			Type        string `json:"type"`
			Description string `json:"description"`
			Rule        string `json:"rule"`
		} `json:"constraints"`
	}
	if err := json.Unmarshal([]byte(content[start:end+1]), &parsed); err != nil {
		return
	}
	if len(parsed.Goals) > 0 {
		raw, _ := json.Marshal(map[string]any{"goals": parsed.Goals})
		_ = r.applySetGoals(string(raw))
	}
	for _, c := range parsed.Constraints {
		desc := strings.TrimSpace(c.Description)
		if desc == "" {
			desc = strings.TrimSpace(c.Rule)
		}
		if desc == "" {
			continue
		}
		if !r.hasSimilarConstraint(c.Type, desc) {
			_, _ = r.addConstraintInternal(c.Type, desc, "decomposer", false)
		}
	}
}

func (r *TaskRunner) hasSimilarConstraint(ctype, rule string) bool {
	wantType := strings.ToLower(strings.TrimSpace(ctype))
	wantRule := strings.ToLower(strings.TrimSpace(rule))
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, c := range r.task.Constraints {
		if strings.ToLower(strings.TrimSpace(c.Type)) == wantType &&
			strings.ToLower(strings.TrimSpace(c.Rule)) == wantRule {
			return true
		}
	}
	return false
}
