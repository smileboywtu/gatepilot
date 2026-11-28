package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

type funcLLMClient struct {
	fn func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error)
}

func (f *funcLLMClient) ChatWithTools(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	return f.fn(ctx, req)
}

func (f *funcLLMClient) TestConnection(_ context.Context) error { return nil }

func TestTwoTierObjectivesAndRound0Decomposer(t *testing.T) {
	ctx := context.Background()

	var decomposerCalled atomic.Int32
	var plannerSawPrimary atomic.Bool
	var plannerSawDeny atomic.Bool

	llm := &funcLLMClient{
		fn: func(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			// Round-0 Goals Decomposer prompt
			if strings.Contains(req.SystemPrompt, "目标与约束拆解器") {
				decomposerCalled.Add(1)
				return agent.ChatResponse{
					ToolCalls: []agent.ToolCall{
						{
							ID:   "tc_dec_goal",
							Name: "set_goals",
							Arguments: mustJSONString(map[string]any{
								"goals": []map[string]any{
									{"text": "重点验证 H5 老版本注册接口是否存在验证码跳过", "category": "h5_bypass"},
								},
							}),
						},
					},
				}, nil
			}
			// Planner Round 1
			if strings.Contains(req.SystemPrompt, "Planner") {
				userPrompt := req.Messages[len(req.Messages)-1].Content
				if strings.Contains(userPrompt, "突破 H5 注册风控") && strings.Contains(userPrompt, "PRIMARY") {
					plannerSawPrimary.Store(true)
				}
				if strings.Contains(userPrompt, "[DENY]") && strings.Contains(userPrompt, "/pay") {
					plannerSawDeny.Store(true)
				}
				return agent.ChatResponse{
					ToolCalls: []agent.ToolCall{
						{
							ID:   "tc_fin",
							Name: "finish_exploration",
							Arguments: mustJSONString(map[string]any{
								"summary": "验证完成",
							}),
						},
					},
				}, nil
			}
			return agent.ChatResponse{Content: "ok"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{
		LLMClient:       llm,
		PlannerDebounce: 20 * time.Millisecond,
		PlannerInterval: 10 * time.Second,
	})

	// Verify 5 built-in agents seeded in AgentRegistry.
	agents := mgr.Agents().ListAgents()
	if len(agents) != 5 {
		t.Fatalf("expected 5 built-in agents, got %d", len(agents))
	}
	for _, role := range []string{agent.RoleMainAgent, agent.RoleGoals, agent.RolePlanner, agent.RoleWorker, agent.RoleRetester} {
		if _, ok := mgr.Agents().GetAgent(role); !ok {
			t.Fatalf("missing built-in agent %q", role)
		}
	}

	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:         "https://redteam.example.test/register",
		PrimaryObjective:  "突破 H5 注册风控并定位全站最薄弱入口",
		Note:              "禁止触碰 /pay 支付接口，不要发送真实短信，仅限测试注册相关路径",
		TemplateIDs:       []string{"multi_entry_discovery", "ip_ratelimit_spoof"},
		Authorized:        true,
		WorkerConcurrency: 1,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	// Verify Two-Tier goals on Task & Exploration Graph before start.
	if task.PrimaryObjective != "突破 H5 注册风控并定位全站最薄弱入口" {
		t.Fatalf("unexpected primary_objective: %q", task.PrimaryObjective)
	}
	if len(task.Goals) != 3 {
		t.Fatalf("expected 3 goals (1 primary + 2 template sub-goals), got %d", len(task.Goals))
	}
	if !task.Goals[0].IsPrimary || task.Goals[0].ID != "goal_primary" {
		t.Fatalf("expected first goal to be primary, got %+v", task.Goals[0])
	}
	if task.Goals[1].ParentGoalID != "goal_primary" || task.Goals[2].ParentGoalID != "goal_primary" {
		t.Fatalf("expected sub-goals linked to goal_primary, got %+v", task.Goals[1:])
	}

	tg, _ := mgr.GetTaskGraph(task.ID)
	spawnsFromPrimary := 0
	for _, e := range tg.Edges {
		if e.Source == "goal_primary" && e.Relation == EdgeSpawns {
			spawnsFromPrimary++
		}
	}
	if spawnsFromPrimary != 2 {
		t.Fatalf("expected 2 spawns edges from goal_primary, got %d", spawnsFromPrimary)
	}

	// Start task -> triggers Round-0 Decomposer before Planner Round 1!
	if err := mgr.StartTask(ctx, task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, _ := mgr.GetTask(task.ID)
		if snap.Status == TaskStatusCompleted {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if decomposerCalled.Load() != 1 {
		t.Fatalf("expected Round-0 decomposer LLM called once, got %d", decomposerCalled.Load())
	}
	if !plannerSawPrimary.Load() {
		t.Fatal("expected Planner Round 1 digest to contain PrimaryObjective and PRIMARY tag")
	}
	if !plannerSawDeny.Load() {
		t.Fatal("expected Planner Round 1 digest to contain Round-0 extracted DENY constraint")
	}

	goals, constraints, err := mgr.GetTaskGoalsAndConstraints(task.ID)
	if err != nil {
		t.Fatalf("GetTaskGoalsAndConstraints failed: %v", err)
	}
	if len(goals) != 4 {
		t.Fatalf("expected 4 goals after Round-0 decomposer (1 primary + 2 template + 1 decomposed), got %d", len(goals))
	}

	hasDenyPay := false
	hasAllowRegister := false
	for _, c := range constraints {
		if c.Type == "deny" && strings.Contains(c.Rule, "/pay") {
			hasDenyPay = true
		}
		if c.Type == "allow" && strings.Contains(c.Rule, "注册") {
			hasAllowRegister = true
		}
	}
	if !hasDenyPay || !hasAllowRegister {
		t.Fatalf("expected extracted deny(/pay) & allow(注册) constraints, got: %+v", constraints)
	}
}

func TestMainAgentLiveChatToolsAndSteerWork(t *testing.T) {
	ctx := context.Background()

	var mainAgentTurn atomic.Int32
	llm := &funcLLMClient{
		fn: func(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			if strings.Contains(req.SystemPrompt, "MainAgent") {
				turn := mainAgentTurn.Add(1)
				if turn == 1 {
					return agent.ChatResponse{
						ToolCalls: []agent.ToolCall{
							{
								ID:   "ma_1",
								Name: "set_goals",
								Arguments: mustJSONString(map[string]any{
									"goals": []map[string]any{
										{"text": "重点测试 /api/v1/signup 的设备指纹伪造绕过", "category": "device"},
									},
								}),
							},
							{
								ID:   "ma_2",
								Name: "set_constraints",
								Arguments: mustJSONString(map[string]any{
									"constraints": []map[string]any{
										{"type": "deny", "description": "禁止请求 /admin 后台管理路径"},
									},
								}),
							},
							{
								ID:   "ma_3",
								Name: "steer_work",
								Arguments: mustJSONString(map[string]any{
									"intent_id": "intent_live_1",
									"message":   "立刻转向测试 /api/v1/signup 的 X-Device-Id 伪造",
								}),
							},
						},
					}, nil
				}
				return agent.ChatResponse{
					Content: "已为您追加设备指纹绕过目标、添加禁止访问 /admin 的约束，并向运行中的 Worker 下发纠偏指令。",
				}, nil
			}
			return agent.ChatResponse{Content: "ok"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{LLMClient: llm})
	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:   "https://chat.example.test/register",
		TemplateIDs: []string{"multi_entry_discovery"},
		Authorized:  true,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	// Register a synthetic active work handle to verify steer_work delivery.
	runner, _ := mgr.getRunner(task.ID)
	steerCh := make(chan string, 4)
	runner.activeMu.Lock()
	runner.activeWorks["intent_live_1"] = &activeWorkHandle{
		intentID:  "intent_live_1",
		workerID:  "worker-1",
		title:     "入口测绘",
		startedAt: time.Now().UTC(),
		steerCh:   steerCh,
		cancel:    func() {},
	}
	runner.activeMu.Unlock()

	reply, err := mgr.ChatWithMainAgent(ctx, task.ID, "加一个设备指纹绕过目标，禁止访问 /admin，并且把 worker-1 纠偏到 /api/v1/signup")
	if err != nil {
		t.Fatalf("ChatWithMainAgent failed: %v", err)
	}
	if reply.Role != "assistant" || !strings.Contains(reply.Content, "纠偏指令") {
		t.Fatalf("unexpected MainAgent reply: %+v", reply)
	}
	if len(reply.ActionsTaken) != 3 {
		t.Fatalf("expected 3 actions_taken, got %d: %+v", len(reply.ActionsTaken), reply.ActionsTaken)
	}

	// Verify steer message reached the active worker channel.
	select {
	case msg := <-steerCh:
		if !strings.Contains(msg, "X-Device-Id") {
			t.Fatalf("unexpected steer message: %q", msg)
		}
	default:
		t.Fatal("expected steer_work to push steering message to active work channel")
	}

	// Verify goal & constraint were persisted.
	goals, constraints, _ := mgr.GetTaskGoalsAndConstraints(task.ID)
	foundGoal := false
	for _, g := range goals {
		if strings.Contains(g.Description, "设备指纹伪造") {
			foundGoal = true
		}
	}
	if !foundGoal {
		t.Fatalf("expected set_goals to add device spoof goal, got %+v", goals)
	}
	foundConstraint := false
	for _, c := range constraints {
		if c.Type == "deny" && strings.Contains(c.Rule, "/admin") {
			foundConstraint = true
		}
	}
	if !foundConstraint {
		t.Fatalf("expected set_constraints to add /admin deny rule, got %+v", constraints)
	}

	// Verify chat history stored both user and assistant messages.
	history := mgr.ListTaskChat(task.ID)
	if len(history) != 2 || history[0].Role != "user" || history[1].Role != "assistant" {
		t.Fatalf("unexpected chat history: %+v", history)
	}
}

func TestHighRiskInterceptManualAndCustodyModes(t *testing.T) {
	ctx := context.Background()

	var hitCount atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer targetSrv.Close()

	// Mock LLM for Agent Custody: approves safe high-repeat probe on /register.
	var custodyDecision atomic.Value
	custodyDecision.Store(`{"decision":"approve","reason":"测试环境授权注册接口小批量频控验证，安全放行"}`)
	llm := &funcLLMClient{
		fn: func(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			if strings.Contains(req.SystemPrompt, "Custody Reviewer") {
				return agent.ChatResponse{Content: custodyDecision.Load().(string)}, nil
			}
			return agent.ChatResponse{Content: "ok"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{LLMClient: llm})
	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:     targetSrv.URL + "/register",
		InterceptMode: InterceptModeManual,
		Authorized:    true,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	runner, _ := mgr.getRunner(task.ID)
	runner.llmClient = llm
	// Build a guarded ToolBox wired with runner.interceptToolCall (same as StartTask).
	tb := agent.NewToolBox(agent.ToolBoxConfig{
		Store:          mgr.store,
		PreExecuteHook: runner.interceptToolCall,
	})

	// --- Case 1: Manual mode blocks Worker goroutine until operator calls approve ---
	callDone := make(chan error, 1)
	go func() {
		_, execErr := tb.Execute(withWorkerID(ctx, "worker-1"), "int_1", "http_probe", mustJSONString(map[string]any{
			"method": "POST",
			"url":    targetSrv.URL + "/api/send-sms",
			"repeat": 1,
		}))
		callDone <- execErr
	}()

	// Wait for pending approval to appear.
	var pendingID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		approvals, _, _ := mgr.ListTaskApprovals(task.ID)
		for _, a := range approvals {
			if a.Status == "pending" {
				pendingID = a.ID
				break
			}
		}
		if pendingID != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatal("expected manual intercept to create a pending approval record")
	}
	// Ensure Worker is still blocked before approval.
	select {
	case err := <-callDone:
		t.Fatalf("expected Worker to stay blocked until decided, but returned early: %v", err)
	case <-time.After(60 * time.Millisecond):
	}
	if hitCount.Load() != 0 {
		t.Fatalf("expected 0 HTTP hits while blocked in manual approval, got %d", hitCount.Load())
	}

	// Approve -> unblocks Worker and executes probe!
	decided, err := mgr.DecideApproval(pendingID, "approve", "允许单次发码探测")
	if err != nil || decided.Status != "approved" {
		t.Fatalf("DecideApproval(approve) failed: rec=%+v err=%v", decided, err)
	}
	if execErr := <-callDone; execErr != nil {
		t.Fatalf("expected approved tool call to succeed, got %v", execErr)
	}
	if hitCount.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit after approval, got %d", hitCount.Load())
	}

	// --- Case 2: Manual mode reject blocks tool execution ---
	rejectDone := make(chan error, 1)
	go func() {
		_, execErr := tb.Execute(withWorkerID(ctx, "worker-1"), "int_2", "http_probe", mustJSONString(map[string]any{
			"method": "POST",
			"url":    targetSrv.URL + "/api/pay/checkout",
			"repeat": 1,
		}))
		rejectDone <- execErr
	}()

	pendingID = ""
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		approvals, _, _ := mgr.ListTaskApprovals(task.ID)
		for _, a := range approvals {
			if a.Status == "pending" {
				pendingID = a.ID
				break
			}
		}
		if pendingID != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatal("expected pending approval for /pay URL")
	}
	decided, err = mgr.DecideApproval(pendingID, "reject", "禁止触碰支付接口")
	if err != nil || decided.Status != "rejected" {
		t.Fatalf("DecideApproval(reject) failed: rec=%+v err=%v", decided, err)
	}
	if execErr := <-rejectDone; execErr == nil || !strings.Contains(execErr.Error(), "拒绝") {
		t.Fatalf("expected rejected tool error, got %v", execErr)
	}
	if hitCount.Load() != 1 {
		t.Fatalf("expected HTTP hit count unchanged (1) after rejection, got %d", hitCount.Load())
	}

	// --- Case 3: approve_similar auto-passes next matching call without blocking ---
	simDone := make(chan error, 1)
	go func() {
		_, execErr := tb.Execute(withWorkerID(ctx, "worker-1"), "int_3", "http_probe", mustJSONString(map[string]any{
			"method": "GET",
			"url":    targetSrv.URL + "/register",
			"repeat": 5,
		}))
		simDone <- execErr
	}()

	pendingID = ""
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		approvals, _, _ := mgr.ListTaskApprovals(task.ID)
		for _, a := range approvals {
			if a.Status == "pending" {
				pendingID = a.ID
				break
			}
		}
		if pendingID != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatal("expected pending approval for repeat>=5")
	}
	if _, err := mgr.DecideApproval(pendingID, "approve_similar", "同类高频压测自动放行"); err != nil {
		t.Fatalf("DecideApproval(approve_similar) failed: %v", err)
	}
	if execErr := <-simDone; execErr != nil {
		t.Fatalf("expected approve_similar call to succeed, got %v", execErr)
	}

	// Second repeat>=5 call should auto-pass synchronously without blocking!
	var wg sync.WaitGroup
	wg.Add(1)
	var secondErr error
	go func() {
		defer wg.Done()
		_, secondErr = tb.Execute(withWorkerID(ctx, "worker-1"), "int_4", "http_probe", mustJSONString(map[string]any{
			"method": "GET",
			"url":    targetSrv.URL + "/register",
			"repeat": 6,
		}))
	}()
	doneCh := make(chan struct{})
	go func() { wg.Wait(); close(doneCh) }()
	select {
	case <-doneCh:
		if secondErr != nil {
			t.Fatalf("expected second repeat>=5 call to auto-pass, got %v", secondErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected approve_similar to auto-pass without blocking")
	}

	// --- Case 4: Custody mode (Agent 高危托管) auto-approves safe call & blocks deny-constraint violation ---
	if _, err := mgr.SetTaskInterceptMode(task.ID, InterceptModeCustody); err != nil {
		t.Fatalf("SetTaskInterceptMode(custody) failed: %v", err)
	}
	if _, err := mgr.AddTaskConstraint(task.ID, "deny", "禁止访问 /secret-admin 路径"); err != nil {
		t.Fatalf("AddTaskConstraint failed: %v", err)
	}

	// 4a. Safe high-repeat probe -> custody agent auto-approves.
	if _, err := tb.Execute(withWorkerID(ctx, "worker-2"), "int_5", "http_probe", mustJSONString(map[string]any{
		"method": "GET",
		"url":    targetSrv.URL + "/register",
		"repeat": 5,
	})); err != nil {
		t.Fatalf("expected custody agent to auto-approve safe /register probe, got %v", err)
	}

	// 4b. Call violating deny constraint -> custody agent deterministically auto-rejects!
	if _, err := tb.Execute(withWorkerID(ctx, "worker-2"), "int_6", "http_probe", mustJSONString(map[string]any{
		"method": "GET",
		"url":    targetSrv.URL + "/secret-admin/users",
		"repeat": 1,
	})); err == nil || !strings.Contains(err.Error(), "高危托管") {
		t.Fatalf("expected custody agent to auto-reject deny constraint violation, got %v", err)
	}

	// Verify global approval audit log recorded all decisions including custody_agent.
	allApprovals := mgr.ListAllApprovals(50)
	var sawAutoApproved, sawAutoRejected bool
	for _, a := range allApprovals {
		if a.DecisionBy == "custody_agent" && a.Status == "auto_approved" {
			sawAutoApproved = true
		}
		if a.DecisionBy == "custody_agent" && a.Status == "auto_rejected" {
			sawAutoRejected = true
		}
	}
	if !sawAutoApproved || !sawAutoRejected {
		t.Fatalf("expected both custody auto_approved and auto_rejected in audit log, got: %+v", allApprovals)
	}
}

// Verify JSON unmarshaling of CreateTaskRequest with new fields.
func TestCreateTaskRequestJSONFields(t *testing.T) {
	raw := `{"target_url":"https://demo.test","primary_objective":"突破登录注册防线","intercept_mode":"custody","authorized":true}`
	var req CreateTaskRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if req.PrimaryObjective != "突破登录注册防线" || req.InterceptMode != InterceptModeCustody {
		t.Fatalf("unexpected decoded request: %+v", req)
	}
}
