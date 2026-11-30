package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestPlannerToolsCatalogAndAgentRegistry(t *testing.T) {
	mgr := NewManager(ManagerConfig{})

	wantPlannerTools := []string{
		"dispatch_intent",
		"list_active_works",
		"steer_work",
		"kill_work",
		"update_todos",
		"prove_goal",
	}

	tools := mgr.Tools().ListTools()
	byName := make(map[string]agent.ToolSpec, len(tools))
	for _, ts := range tools {
		byName[ts.Name] = ts
	}
	for _, name := range wantPlannerTools {
		spec, ok := byName[name]
		if !ok {
			t.Fatalf("missing planner tool %q in ToolRegistry", name)
		}
		if spec.Category != "planner" {
			t.Fatalf("expected planner tool %q category=planner, got %q", name, spec.Category)
		}
		if !spec.Enabled {
			t.Fatalf("expected planner tool %q enabled by default", name)
		}
	}

	plannerAgent, ok := mgr.Agents().GetAgent(agent.RolePlanner)
	if !ok {
		t.Fatal("planner agent missing from AgentRegistry")
	}
	for _, name := range wantPlannerTools {
		if !slices.Contains(plannerAgent.EnabledTools, name) {
			t.Fatalf("expected planner agent EnabledTools to contain %q, got %v", name, plannerAgent.EnabledTools)
		}
	}
}

func TestPlannerEventDrivenDebounceCoalescing(t *testing.T) {
	var plannerRounds atomic.Int32
	round1Done := make(chan struct{})
	round2Digest := make(chan string, 1)

	llm := &funcMockLLM{
		chat: func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			if isPlannerRequest(req) {
				r := plannerRounds.Add(1)
				userMsg := req.Messages[len(req.Messages)-1].Content
				if r == 1 {
					// Dispatch a slow-ish worker so task stays running while we fire bursty graph updates.
					close(round1Done)
					return agent.ChatResponse{
						Content: "第 1 轮派发意图",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "d1",
								Name: "dispatch_intent",
								Arguments: mustJSONString(map[string]any{
									"title":       "持续观测任务",
									"description": "等待事件防抖测试完成",
									"priority":    "high",
								}),
							},
						},
					}, nil
				}
				select {
				case round2Digest <- userMsg:
				default:
				}
				return agent.ChatResponse{
					Content: "收到合并后的事件批次，标记完成",
					ToolCalls: []agent.ToolCall{
						{
							ID:   "p1",
							Name: "prove_goal",
							Arguments: mustJSONString(map[string]any{
								"goal_id":          "goal_1_multi_entry_discovery",
								"evidence_summary": "防抖合并验证完成",
							}),
						},
					},
				}, nil
			}
			// Worker blocks until cancelled or timeout.
			select {
			case <-ctx.Done():
				return agent.ChatResponse{}, ctx.Err()
			case <-time.After(600 * time.Millisecond):
				return agent.ChatResponse{Content: "worker done"}, nil
			}
		},
	}

	mgr := NewManager(ManagerConfig{
		LLMClient:       llm,
		PlannerDebounce: 120 * time.Millisecond,
		PlannerInterval: 10 * time.Second,
	})

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:         "https://debounce.example.com/signup",
		TemplateIDs:       []string{"multi_entry_discovery"},
		Authorized:        true,
		WorkerConcurrency: 1,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}
	defer func() { _ = mgr.StopTask(task.ID) }()

	select {
	case <-round1Done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for planner round 1")
	}

	// Emit a rapid burst of 5 graph mutations within <10ms; debounce (120ms) must coalesce them into ONE Planner round!
	runner, err := mgr.getRunner(task.ID)
	if err != nil {
		t.Fatalf("getRunner failed: %v", err)
	}
	_, _ = runner.RecordAsset(context.Background(), agent.AssetInput{NodeType: "endpoint", Name: "POST /api/reg1"})
	_, _ = runner.RecordAsset(context.Background(), agent.AssetInput{NodeType: "endpoint", Name: "POST /api/reg2"})
	_, _ = runner.RecordFact(context.Background(), agent.FactInput{Summary: "burst fact 1"})
	_, _ = runner.RecordFact(context.Background(), agent.FactInput{Summary: "burst fact 2"})
	_, _ = mgr.AddHumanHint(task.ID, "重点看 /api/reg2")

	var digest string
	select {
	case digest = <-round2Digest:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coalesced planner round 2")
	}

	// Aligned with ARTEX: mid-intent RecordAsset/RecordFact silently persist to dual graphs
	// without waking Planner, while AddHumanHint wakes Planner immediately and Planner sees
	// all newly recorded assets, facts, and the human hint in one single round 2 digest.
	if !strings.Contains(digest, "[human_hint]") {
		t.Fatalf("expected [human_hint] trigger in round 2 digest, got:\n%s", digest)
	}
	if !strings.Contains(digest, "POST /api/reg1") || !strings.Contains(digest, "POST /api/reg2") || !strings.Contains(digest, "burst fact 1") {
		t.Fatalf("expected silently persisted assets and facts in round 2 digest, got:\n%s", digest)
	}
	if !strings.Contains(digest, "重点看 /api/reg2") {
		t.Fatalf("expected human hint detail in round 2 digest, got:\n%s", digest)
	}
	// Shortly after round 2, no extra spurious rounds should have fired for the same burst.
	time.Sleep(60 * time.Millisecond)
	if got := plannerRounds.Load(); got != 2 {
		t.Fatalf("expected rapid burst to coalesce into exactly 2 planner rounds total, got %d", got)
	}
}

func TestPlannerPeriodicTickerAndMidRunSteerWork(t *testing.T) {
	workerTurn1Started := make(chan struct{})
	workerSawSteer := make(chan string, 1)
	var workerTurn atomic.Int32
	var plannerSawPeriodic atomic.Bool

	llm := &funcMockLLM{
		chat: func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			if isPlannerRequest(req) {
				lastMsg := req.Messages[len(req.Messages)-1]

				// Sub-turn after list_active_works: parse running intent_id and call steer_work!
				if lastMsg.Role == "tool" && lastMsg.Name == "list_active_works" {
					var res struct {
						ActiveWorks []ActiveWorkInfo `json:"active_works"`
					}
					if err := json.Unmarshal([]byte(lastMsg.Content), &res); err == nil && len(res.ActiveWorks) > 0 {
						return agent.ChatResponse{
							Content: "发现 Worker 在常规路径停留过久，下发实时纠偏指令转向 /v2/sms-otp。",
							ToolCalls: []agent.ToolCall{
								{
									ID:   "p_steer_1",
									Name: "steer_work",
									Arguments: mustJSONString(map[string]any{
										"intent_id": res.ActiveWorks[0].IntentID,
										"message":   "停止重试旧接口，立即改测 /v2/sms-otp 的 X-Forwarded-For 频控绕过",
									}),
								},
							},
						}, nil
					}
					return agent.ChatResponse{Content: "无在途 Worker"}, nil
				}

				digest := lastMsg.Content
				if strings.Contains(digest, "[init]") {
					return agent.ChatResponse{
						Content: "初始化：派发慢速探测意图",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "p_disp_1",
								Name: "dispatch_intent",
								Arguments: mustJSONString(map[string]any{
									"goal_id":     "goal_1_multi_entry_discovery",
									"title":       "探测注册发码接口",
									"description": "检查注册与发码流程",
									"priority":    "high",
								}),
							},
						},
					}, nil
				}

				if strings.Contains(digest, "[periodic_check]") && !plannerSawPeriodic.Swap(true) {
					return agent.ChatResponse{
						Content: "周期巡检触发：先查询所有运行中 Worker 状态。",
						ToolCalls: []agent.ToolCall{
							{
								ID:        "p_list_1",
								Name:      "list_active_works",
								Arguments: `{}`,
							},
						},
					}, nil
				}

				if strings.Contains(digest, "[intent_done]") {
					return agent.ChatResponse{
						Content: "Worker 已按纠偏指令完成探测，标记目标达成。",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "p_prove_1",
								Name: "prove_goal",
								Arguments: mustJSONString(map[string]any{
									"goal_id":          "goal_1_multi_entry_discovery",
									"evidence_summary": "Worker 接收纠偏指令并完成验证",
								}),
							},
						},
					}, nil
				}
				return agent.ChatResponse{Content: "继续观察"}, nil
			}

			// Worker execution: Turn 1 takes long enough for periodic_check (80ms) to wake Planner & steer_work.
			turn := workerTurn.Add(1)
			if turn == 1 {
				close(workerTurn1Started)
				select {
				case <-ctx.Done():
					return agent.ChatResponse{}, ctx.Err()
				case <-time.After(220 * time.Millisecond):
				}
				return agent.ChatResponse{
					Content: "第 1 轮记录初步事实",
					ToolCalls: []agent.ToolCall{
						{
							ID:   "w_fact_1",
							Name: "record_fact",
							Arguments: mustJSONString(map[string]any{
								"summary": "正在检查旧注册接口",
							}),
						},
					},
				}, nil
			}

			// Turn 2: verify Planner's steering message was injected into Worker's messages!
			for _, m := range req.Messages {
				if m.Role == "user" && strings.Contains(m.Content, "/v2/sms-otp") {
					select {
					case workerSawSteer <- m.Content:
					default:
					}
				}
			}
			return agent.ChatResponse{Content: "已收到纠偏指令并完成 /v2/sms-otp 验证"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{
		LLMClient:       llm,
		PlannerDebounce: 40 * time.Millisecond,
		PlannerInterval: 70 * time.Millisecond,
	})

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:         "https://steer.example.com/signup",
		TemplateIDs:       []string{"multi_entry_discovery"},
		Authorized:        true,
		WorkerConcurrency: 1,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	select {
	case <-workerTurn1Started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker turn 1 to start")
	}

	var steeredPrompt string
	select {
	case steeredPrompt = <-workerSawSteer:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for running Worker to receive Planner steer_work message")
	}

	if !strings.Contains(steeredPrompt, "Planner 实时纠偏指令") || !strings.Contains(steeredPrompt, "/v2/sms-otp") {
		t.Fatalf("unexpected steered message delivered to worker: %q", steeredPrompt)
	}

	// Wait for task completion.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, _ := mgr.GetTask(task.ID)
		if snap.Status == TaskStatusCompleted {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	snap, _ := mgr.GetTask(task.ID)
	if snap.Status != TaskStatusCompleted {
		t.Fatalf("expected task completed, got %s", snap.Status)
	}

	// Verify broadcast & activity for Planner 纠偏 Worker.
	hasSteerBroadcast := false
	for _, bc := range snap.Broadcasts {
		if bc.Title == "Planner 纠偏 Worker" && strings.Contains(bc.Detail, "/v2/sms-otp") {
			hasSteerBroadcast = true
			break
		}
	}
	if !hasSteerBroadcast {
		t.Fatalf("expected 'Planner 纠偏 Worker' broadcast, got %+v", snap.Broadcasts)
	}

	activities, _ := mgr.GetTaskActivities(task.ID)
	hasSteerActivity := false
	for _, act := range activities {
		if act.Type == EventWorkerSteered && strings.Contains(act.Message, "/v2/sms-otp") {
			hasSteerActivity = true
			break
		}
	}
	if !hasSteerActivity {
		t.Fatalf("expected EventWorkerSteered activity, got %+v", activities)
	}

	// Verify ToolRegistry call_count incremented for Planner tools.
	for _, toolName := range []string{"dispatch_intent", "list_active_works", "steer_work", "prove_goal"} {
		spec, ok := mgr.Tools().GetTool(toolName)
		if !ok || spec.CallCount < 1 {
			t.Fatalf("expected ToolRegistry call_count>=1 for %q, got ok=%v count=%d", toolName, ok, spec.CallCount)
		}
	}
}

func TestPlannerKillWorkCancelsIntentAndReusesWorkerSlot(t *testing.T) {
	var killedOnce atomic.Bool
	firstWorkerCancelled := make(chan struct{}, 1)
	secondIntentFinished := make(chan string, 1)

	llm := &funcMockLLM{
		chat: func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			if isPlannerRequest(req) {
				lastMsg := req.Messages[len(req.Messages)-1]
				if lastMsg.Role == "tool" && lastMsg.Name == "list_active_works" {
					var res struct {
						ActiveWorks []ActiveWorkInfo `json:"active_works"`
					}
					if err := json.Unmarshal([]byte(lastMsg.Content), &res); err == nil && len(res.ActiveWorks) > 0 {
						return agent.ChatResponse{
							Content: "检测到低效意图陷入阻塞，立即调用 kill_work 中止并释放 Worker 槽位。",
							ToolCalls: []agent.ToolCall{
								{
									ID:   "p_kill_1",
									Name: "kill_work",
									Arguments: mustJSONString(map[string]any{
										"intent_id": res.ActiveWorks[0].IntentID,
										"reason":    "持续阻塞无有效进展，中止以切换到高价值备选意图",
									}),
								},
							},
						}, nil
					}
					return agent.ChatResponse{Content: "无运行中意图"}, nil
				}

				digest := lastMsg.Content
				if strings.Contains(digest, "[init]") {
					// Dispatch TWO intents while WorkerConcurrency=1:
					// Intent 1 (high) gets stuck; Intent 2 (medium) waits in Frontier queue for the freed slot!
					return agent.ChatResponse{
						Content: "派发两个意图（1 个高优会阻塞，1 个备选排队等待槽位）",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "p_disp_stuck",
								Name: "dispatch_intent",
								Arguments: mustJSONString(map[string]any{
									"goal_id":     "goal_1_multi_entry_discovery",
									"title":       "阻塞意图-A",
									"description": "模拟卡死分支",
									"priority":    "high",
								}),
							},
							{
								ID:   "p_disp_next",
								Name: "dispatch_intent",
								Arguments: mustJSONString(map[string]any{
									"goal_id":     "goal_1_multi_entry_discovery",
									"title":       "备选意图-B",
									"description": "槽位释放后应由同一 Worker 立即领取执行",
									"priority":    "medium",
								}),
							},
						},
					}, nil
				}

				if strings.Contains(digest, "[periodic_check]") && !killedOnce.Swap(true) {
					return agent.ChatResponse{
						Content: "周期巡检发现 Worker 阻塞，查看在途任务。",
						ToolCalls: []agent.ToolCall{
							{
								ID:        "p_list_active",
								Name:      "list_active_works",
								Arguments: `{}`,
							},
						},
					}, nil
				}

				if strings.Contains(digest, "备选意图-B") && strings.Contains(digest, "[intent_done]") {
					return agent.ChatResponse{
						Content: "备选意图-B 已顺利完成，标记目标验证完成。",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "p_prove_done",
								Name: "prove_goal",
								Arguments: mustJSONString(map[string]any{
									"goal_id":          "goal_1_multi_entry_discovery",
									"evidence_summary": "中止低效意图后，备选意图成功完成验证",
								}),
							},
						},
					}, nil
				}
				return agent.ChatResponse{Content: "等待队列执行"}, nil
			}

			// Worker side: check which intent was claimed!
			prompt := req.Messages[0].Content
			if strings.Contains(prompt, "阻塞意图-A") {
				// Simulate stuck worker waiting until its per-intent context is cancelled by kill_work!
				<-ctx.Done()
				select {
				case firstWorkerCancelled <- struct{}{}:
				default:
				}
				return agent.ChatResponse{}, ctx.Err()
			}

			if strings.Contains(prompt, "备选意图-B") {
				select {
				case secondIntentFinished <- prompt:
				default:
				}
				return agent.ChatResponse{Content: "备选意图-B 执行成功"}, nil
			}
			return agent.ChatResponse{Content: "done"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{
		LLMClient:       llm,
		PlannerDebounce: 30 * time.Millisecond,
		PlannerInterval: 60 * time.Millisecond,
	})

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:         "https://killwork.example.com/signup",
		TemplateIDs:       []string{"multi_entry_discovery"},
		Authorized:        true,
		WorkerConcurrency: 1, // Single Worker slot proves the slot stays alive after kill_work!
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	select {
	case <-firstWorkerCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for stuck Worker intent to be cancelled by kill_work")
	}

	select {
	case <-secondIntentFinished:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for freed Worker slot to claim and finish next queued intent")
	}

	// Wait for task completion.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, _ := mgr.GetTask(task.ID)
		if snap.Status == TaskStatusCompleted {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	intents, err := mgr.GetTaskIntents(task.ID)
	if err != nil {
		t.Fatalf("GetTaskIntents failed: %v", err)
	}
	var cancelledFound, doneFound bool
	for _, it := range intents {
		if it.Title == "阻塞意图-A" && it.Status == "cancelled" && strings.Contains(it.Error, "持续阻塞无有效进展") {
			cancelledFound = true
		}
		if it.Title == "备选意图-B" && it.Status == "done" {
			doneFound = true
		}
	}
	if !cancelledFound || !doneFound {
		t.Fatalf("expected 阻塞意图-A=cancelled and 备选意图-B=done, got intents=%+v", intents)
	}

	// Verify cancellation reason was attached as a Fact node in the Exploration Graph.
	tg, _ := mgr.GetTaskGraph(task.ID)
	hasCancelFact := false
	for _, n := range tg.Nodes {
		if n.NodeType == NodeTypeFact && strings.Contains(n.Summary, "持续阻塞无有效进展") {
			hasCancelFact = true
			break
		}
	}
	if !hasCancelFact {
		t.Fatalf("expected cancellation reason recorded as Fact node, got nodes=%+v", tg.Nodes)
	}

	// Verify broadcast "Planner 中止低效意图".
	snap, _ := mgr.GetTask(task.ID)
	hasKillBroadcast := false
	for _, bc := range snap.Broadcasts {
		if bc.Title == "Planner 中止低效意图" {
			hasKillBroadcast = true
			break
		}
	}
	if !hasKillBroadcast {
		t.Fatalf("expected 'Planner 中止低效意图' broadcast, got %+v", snap.Broadcasts)
	}

	spec, _ := mgr.Tools().GetTool("kill_work")
	if spec.CallCount < 1 {
		t.Fatalf("expected kill_work call_count>=1, got %d", spec.CallCount)
	}
}

func TestWorkerStoreOnlyContextInjection(t *testing.T) {
	memGraph := graph.NewMemGraphStore()
	memStore := db.NewMemStore()
	frontier := NewMemFrontierStore()

	workerPromptCh := make(chan string, 1)
	var targetAssetID string
	var assetMu sync.Mutex

	llm := &funcMockLLM{
		chat: func(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			if isPlannerRequest(req) {
				digest := req.Messages[len(req.Messages)-1].Content
				if strings.Contains(digest, "[init]") {
					assetMu.Lock()
					aid := targetAssetID
					assetMu.Unlock()
					return agent.ChatResponse{
						Content: "Planner 秘密上下文：PLANNER_PRIVATE_SECRET_DO_NOT_LEAK",
						ToolCalls: []agent.ToolCall{
							{
								ID:   "p_disp_ctx",
								Name: "dispatch_intent",
								Arguments: mustJSONString(map[string]any{
									"goal_id":        "goal_1_multi_entry_discovery",
									"parent_node_id": "goal_1_multi_entry_discovery",
									"asset_ids":      []string{aid},
									"title":          "针对指定资产执行深度探测",
									"description":    "仅依据 Store 注入的资产元数据与既有事实执行探测",
									"priority":       "high",
								}),
							},
						},
					}, nil
				}
				return agent.ChatResponse{
					Content: "探测完成",
					ToolCalls: []agent.ToolCall{
						{
							ID:   "p_prove_ctx",
							Name: "prove_goal",
							Arguments: mustJSONString(map[string]any{
								"goal_id":          "goal_1_multi_entry_discovery",
								"evidence_summary": "上下文注入验证通过",
							}),
						},
					},
				}, nil
			}

			// Worker receives initial prompt built strictly from FrontierStore + GraphStore + TaskStateReader.
			select {
			case workerPromptCh <- req.Messages[0].Content:
			default:
			}
			return agent.ChatResponse{Content: "store context verified"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{
		LLMClient:       llm,
		Store:           memStore,
		GraphStore:      memGraph,
		FrontierStore:   frontier,
		PlannerDebounce: 30 * time.Millisecond,
		PlannerInterval: 10 * time.Second,
	})

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		ProjectID:         "proj_ctx",
		Company:           "天穹安全",
		TargetURL:         "https://reg.tianqiong.example.com/signup",
		TemplateIDs:       []string{"multi_entry_discovery"},
		Authorized:        true,
		WorkerConcurrency: 1,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	// Pre-seed a specific discovered endpoint in GraphStore + anchored Fact before starting.
	runner, err := mgr.getRunner(task.ID)
	if err != nil {
		t.Fatalf("getRunner failed: %v", err)
	}
	epAssetID, err := runner.RecordAsset(context.Background(), agent.AssetInput{
		NodeType: "endpoint",
		Name:     "POST /v3/mobile/register",
		Metadata: map[string]any{
			"url":         "https://reg.tianqiong.example.com/v3/mobile/register",
			"method":      "POST",
			"auth_method": "sms_otp",
			"custom_tag":  "risk-high-entry",
		},
	})
	if err != nil {
		t.Fatalf("RecordAsset failed: %v", err)
	}
	assetMu.Lock()
	targetAssetID = epAssetID
	assetMu.Unlock()

	_, err = runner.RecordFact(context.Background(), agent.FactInput{
		AssetID:    epAssetID,
		Summary:    "历史观测：/v3/mobile/register 接受任意 X-Device-Id 且无图形验证码",
		Detail:     "HTTP 200 OK 返回 otp_sent=true",
		Confidence: "high",
	})
	if err != nil {
		t.Fatalf("RecordFact failed: %v", err)
	}

	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	var workerPrompt string
	select {
	case workerPrompt = <-workerPromptCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Worker prompt")
	}

	// 1. Worker must receive 3-tier GraphStore asset metadata (company -> domain -> url) for intent.AssetIDs.
	for _, want := range []string{
		epAssetID,
		"天穹安全",
		"reg.tianqiong.example.com",
		"POST /v3/mobile/register",
		"risk-high-entry",
		"历史观测：/v3/mobile/register 接受任意 X-Device-Id 且无图形验证码",
		"安全约束:",
	} {
		if !strings.Contains(workerPrompt, want) {
			t.Fatalf("expected Worker store-injected prompt to contain %q, got:\n%s", want, workerPrompt)
		}
	}

	// 2. Worker must NEVER receive Planner's private LLM conversation text.
	if strings.Contains(workerPrompt, "PLANNER_PRIVATE_SECRET_DO_NOT_LEAK") {
		t.Fatalf("Worker prompt leaked Planner conversation history:\n%s", workerPrompt)
	}

	// Wait for clean completion.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, _ := mgr.GetTask(task.ID)
		if snap.Status == TaskStatusCompleted {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	snap, _ := mgr.GetTask(task.ID)
	if snap.Status != TaskStatusCompleted {
		t.Fatalf("expected task completed, got %s", snap.Status)
	}
}

// --- Test Helpers ---

type funcMockLLM struct {
	chat func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error)
}

func (f *funcMockLLM) TestConnection(_ context.Context) error { return nil }

func (f *funcMockLLM) ChatWithTools(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	return f.chat(ctx, req)
}

func isPlannerRequest(req agent.ChatRequest) bool {
	for _, td := range req.Tools {
		if td.Name == "dispatch_intent" || td.Name == "list_active_works" {
			return true
		}
	}
	return false
}
