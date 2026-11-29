package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
)

func TestWorkerUnlimitedTurnsExceedsEight(t *testing.T) {
	var plannerCalls atomic.Int32
	var workerTurns atomic.Int32

	llm := &funcMockLLM{
		chat: func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			if isPlannerRequest(req) {
				call := plannerCalls.Add(1)
				if call == 1 {
					return agent.ChatResponse{
						Content: "派发多轮深挖意图",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "disp_multi",
								Name: "dispatch_intent",
								Arguments: mustJSONString(map[string]any{
									"title":       "多轮深度探索意图",
									"description": "连续执行超过 8 轮工具调用验证不限轮数能力",
									"priority":    "high",
								}),
							},
						},
					}, nil
				}
				return agent.ChatResponse{
					Content: "所有目标已验证完成",
					ToolCalls: []agent.ToolCall{
						{
							ID:   "prove_primary",
							Name: "prove_goal",
							Arguments: mustJSONString(map[string]any{
								"goal_id":          "goal_primary",
								"evidence_summary": "Worker 完成 11 轮探测无提前截断",
							}),
						},
					},
				}, nil
			}

			// Worker calls: run 10 tool-calling turns, then conclude on turn 11.
			turn := workerTurns.Add(1)
			if turn <= 10 {
				return agent.ChatResponse{
					Content: fmt.Sprintf("执行第 %d 轮观测", turn),
					ToolCalls: []agent.ToolCall{
						{
							ID:   fmt.Sprintf("fact_turn_%d", turn),
							Name: "record_fact",
							Arguments: mustJSONString(map[string]any{
								"label":      fmt.Sprintf("第%d轮观测事实", turn),
								"summary":    fmt.Sprintf("turn-%d-ok", turn),
								"confidence": "high",
							}),
						},
					},
				}, nil
			}
			return agent.ChatResponse{
				Content: "11 轮深度探索全部完成",
			}, nil
		},
	}

	mgr := NewManager(ManagerConfig{
		Store:           db.NewMemStore(),
		LLMClient:       llm,
		PlannerDebounce: 20 * time.Millisecond,
		PlannerInterval: 200 * time.Millisecond,
	})

	wa, ok := mgr.Agents().GetAgent(agent.RoleWorker)
	if !ok {
		t.Fatal("worker agent missing from registry")
	}
	if wa.MaxTurns != 0 {
		t.Fatalf("expected default worker max_turns == 0 (unlimited), got %d", wa.MaxTurns)
	}

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:         "https://unlimited-turns.example.test/signup",
		Authorized:        true,
		TemplateIDs:       []string{"sms_ratelimit"},
		WorkerConcurrency: 1,
		TimeoutMinutes:    5,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if task.WorkerTimeoutSeconds != defaultWorkerTimeoutSeconds {
		t.Fatalf("expected default worker_timeout_seconds=%d, got %d", defaultWorkerTimeoutSeconds, task.WorkerTimeoutSeconds)
	}

	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		intents, _ := mgr.GetTaskIntents(task.ID)
		if len(intents) > 0 && intents[0].Status == "done" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = mgr.StopTask(task.ID)

	if got := workerTurns.Load(); got != 11 {
		t.Fatalf("expected worker to run 11 turns (> 8 without premature cutoff), got %d", got)
	}

	intents, err := mgr.GetTaskIntents(task.ID)
	if err != nil || len(intents) == 0 {
		t.Fatalf("expected at least 1 intent, got err=%v len=%d", err, len(intents))
	}
	if intents[0].Status != "done" {
		t.Fatalf("expected intent status=done, got %q", intents[0].Status)
	}
}

func TestWorkerTimeoutTriggersSettlementTurnAndKeepsPoolHealthy(t *testing.T) {
	var plannerCalls atomic.Int32
	var settlementInvoked atomic.Bool
	var settlementToolsOnly atomic.Bool
	var secondIntentCompleted atomic.Bool

	llm := &funcMockLLM{
		chat: func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			if isPlannerRequest(req) {
				call := plannerCalls.Add(1)
				if call == 1 {
					return agent.ChatResponse{
						Content: "派发两个顺序意图以验证超时结算与 Worker 池健康",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "disp_slow",
								Name: "dispatch_intent",
								Arguments: mustJSONString(map[string]any{
									"title":       "耗时探测意图",
									"description": "模拟长耗时探测触发单意图超时结算",
									"priority":    "high",
								}),
							},
							{
								ID:   "disp_next",
								Name: "dispatch_intent",
								Arguments: mustJSONString(map[string]any{
									"title":       "后续恢复意图",
									"description": "验证超时后同一 Worker 槽位仍健康并能继续领取新意图",
									"priority":    "medium",
								}),
							},
						},
					}, nil
				}
				return agent.ChatResponse{Content: "等待 Worker 执行完毕"}, nil
			}

			// Inspect last user message to distinguish settlement turn vs normal turn.
			lastMsg := ""
			if len(req.Messages) > 0 {
				lastMsg = req.Messages[len(req.Messages)-1].Content
			}
			firstMsg := ""
			if len(req.Messages) > 0 {
				firstMsg = req.Messages[0].Content
			}

			if strings.Contains(lastMsg, "已到达本意图的时间/轮数预算") {
				settlementInvoked.Store(true)
				// Verify tools offered to settlement turn are strictly limited to record_asset / record_fact / record_finding.
				allowed := []string{"record_asset", "record_fact", "record_finding"}
				onlySettlement := len(req.Tools) > 0
				for _, td := range req.Tools {
					if !slices.Contains(allowed, td.Name) {
						onlySettlement = false
						break
					}
				}
				settlementToolsOnly.Store(onlySettlement)

				return agent.ChatResponse{
					Content: "已停止探测并在结算轮次写回关键发现",
					ToolCalls: []agent.ToolCall{
						{
							ID:   "settle_fact_1",
							Name: "record_fact",
							Arguments: mustJSONString(map[string]any{
								"label":      "结算轮次保存的关键线索",
								"summary":    "超时前发现未受保护的发码接口 /api/v1/legacy/send",
								"confidence": "high",
							}),
						},
					},
				}, nil
			}

			if strings.Contains(firstMsg, "耗时探测意图") {
				// Block until the per-intent timeout cancels ctx.
				<-ctx.Done()
				return agent.ChatResponse{}, ctx.Err()
			}

			if strings.Contains(firstMsg, "后续恢复意图") {
				if len(req.Messages) == 1 {
					return agent.ChatResponse{
						Content: "记录后续意图结果",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "next_fact_1",
								Name: "record_fact",
								Arguments: mustJSONString(map[string]any{
									"label":      "后续意图执行成功",
									"summary":    "Worker 槽位在上一意图超时后依然健康",
									"confidence": "high",
								}),
							},
						},
					}, nil
				}
				secondIntentCompleted.Store(true)
				return agent.ChatResponse{
					Content: "后续恢复意图已完成",
				}, nil
			}

			return agent.ChatResponse{Content: "done"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{
		Store:           db.NewMemStore(),
		LLMClient:       llm,
		PlannerDebounce: 20 * time.Millisecond,
		PlannerInterval: 200 * time.Millisecond,
	})

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:                     "https://timeout-test.example.test/register",
		Authorized:                    true,
		TemplateIDs:                   []string{"sms_ratelimit"},
		WorkerConcurrency:             1,
		TimeoutMinutes:                5,
		WorkerTimeoutSeconds:          120,
		WorkerTimeoutOverride:         120 * time.Millisecond,
		WorkerSettlementGraceOverride: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if task.WorkerTimeoutSeconds != 120 {
		t.Fatalf("expected worker_timeout_seconds=120, got %d", task.WorkerTimeoutSeconds)
	}

	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if secondIntentCompleted.Load() {
			intents, _ := mgr.GetTaskIntents(task.ID)
			allTerminal := len(intents) >= 2
			for _, it := range intents {
				if it.Status == "queued" || it.Status == "running" {
					allTerminal = false
				}
			}
			if allTerminal {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = mgr.StopTask(task.ID)

	if !settlementInvoked.Load() {
		t.Fatal("expected Settlement Turn to be invoked when worker_timeout_seconds expired")
	}
	if !settlementToolsOnly.Load() {
		t.Fatal("expected Settlement Turn to only expose record_asset / record_fact / record_finding tools")
	}
	if !secondIntentCompleted.Load() {
		t.Fatal("expected Worker pool to remain healthy and complete the second intent after first intent timed out")
	}

	intents, err := mgr.GetTaskIntents(task.ID)
	if err != nil {
		t.Fatalf("GetTaskIntents failed: %v", err)
	}
	var slowStatus, nextStatus string
	for _, it := range intents {
		if it.Title == "耗时探测意图" {
			slowStatus = it.Status
		}
		if it.Title == "后续恢复意图" {
			nextStatus = it.Status
		}
	}
	if slowStatus != "timed_out" {
		t.Fatalf("expected slow intent status=timed_out, got %q", slowStatus)
	}
	if nextStatus != "done" {
		t.Fatalf("expected second intent status=done, got %q", nextStatus)
	}

	// Verify both the settlement-recorded fact and the timeout fact exist in the Exploration Graph.
	tg, err := mgr.GetTaskGraph(task.ID)
	if err != nil {
		t.Fatalf("GetTaskGraph failed: %v", err)
	}
	var hasSettlementFact, hasTimeoutFact, hasNextFact bool
	for _, n := range tg.Nodes {
		if n.NodeType != NodeTypeFact {
			continue
		}
		text := n.Label + " " + n.Summary
		if strings.Contains(text, "超时前发现未受保护的发码接口") {
			hasSettlementFact = true
		}
		if strings.Contains(text, "意图执行超时收尾") {
			hasTimeoutFact = true
		}
		if strings.Contains(text, "Worker 槽位在上一意图超时后依然健康") {
			hasNextFact = true
		}
	}
	if !hasSettlementFact {
		t.Fatalf("expected settlement-recorded fact in exploration graph")
	}
	if !hasTimeoutFact {
		t.Fatalf("expected timeout fact in exploration graph")
	}
	if !hasNextFact {
		t.Fatalf("expected second intent fact in exploration graph")
	}

	// Verify warning broadcast was emitted.
	broadcasts := mgr.ListBroadcasts(20)
	hasTimeoutWarn := false
	for _, bc := range broadcasts {
		if bc.TaskID == task.ID && bc.Level == "warn" && strings.Contains(bc.Title, "时间预算") {
			hasTimeoutWarn = true
			break
		}
	}
	if !hasTimeoutWarn {
		t.Fatalf("expected warning broadcast for worker timeout, got %+v", broadcasts)
	}
}
