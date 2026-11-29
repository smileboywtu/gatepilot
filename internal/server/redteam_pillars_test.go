package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

type stubRedTeamLLM struct{}

func (s *stubRedTeamLLM) ChatWithTools(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	if strings.Contains(req.SystemPrompt, "MainAgent") {
		if len(req.Messages) > 0 && req.Messages[len(req.Messages)-1].Role == "tool" {
			return agent.ChatResponse{Content: "已通过 MainAgent 添加约束并唤醒 Planner。"}, nil
		}
		return agent.ChatResponse{
			ToolCalls: []agent.ToolCall{
				{
					ID:        "tc_ma_c",
					Name:      "set_constraints",
					Arguments: `{"constraints":[{"type":"deny","description":"禁止请求 /billing 计费接口"}]}`,
				},
			},
		}, nil
	}
	return agent.ChatResponse{Content: "ok"}, nil
}

func (s *stubRedTeamLLM) TestConnection(_ context.Context) error { return nil }

func TestRedTeamPillarsRESTEndpoints(t *testing.T) {
	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mgr := engine.NewManager(engine.ManagerConfig{
		LLMClient:  &stubRedTeamLLM{},
		Store:      store,
		GraphStore: gs,
	})
	srv := NewWithManager(config.Config{}, store, gs, mgr)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Create task with custom primary_objective and intercept_mode.
	createBody := `{
		"name": "红队五支柱接口测试",
		"target_url": "https://portal.example.test/signup",
		"primary_objective": "绕过注册频控并找到最薄弱入口",
		"intercept_mode": "manual",
		"template_ids": ["multi_entry_discovery"],
		"authorized": true
	}`
	resp, err := http.Post(ts.URL+"/api/v1/tasks", "application/json", strings.NewReader(createBody))
	if err != nil {
		t.Fatalf("POST /api/v1/tasks failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp.StatusCode)
	}
	var created apiTask
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode created task failed: %v", err)
	}
	if created.PrimaryObjective != "绕过注册频控并找到最薄弱入口" {
		t.Fatalf("unexpected primary_objective: %q", created.PrimaryObjective)
	}
	if created.InterceptMode != "manual" {
		t.Fatalf("unexpected intercept_mode: %q", created.InterceptMode)
	}

	// 2. Goal & Constraint CRUD APIs.
	getGoalsResp, err := http.Get(ts.URL + "/api/v1/tasks/" + created.ID + "/goals")
	if err != nil || getGoalsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /goals failed: resp=%v err=%v", getGoalsResp, err)
	}
	var goalsPayload struct {
		Goals       []agent.GoalSpec   `json:"goals"`
		Constraints []agent.Constraint `json:"constraints"`
	}
	_ = json.NewDecoder(getGoalsResp.Body).Decode(&goalsPayload)
	getGoalsResp.Body.Close()
	if len(goalsPayload.Goals) != 2 {
		t.Fatalf("expected 2 initial goals (1 primary + 1 template), got %d", len(goalsPayload.Goals))
	}

	// POST /goals
	addGoalResp, err := http.Post(ts.URL+"/api/v1/tasks/"+created.ID+"/goals", "application/json", strings.NewReader(`{"text":"测试小程序注册入口验证码复用","category":"miniapp"}`))
	if err != nil || addGoalResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /goals failed: resp=%v err=%v", addGoalResp, err)
	}
	var addedGoal struct {
		OK   bool           `json:"ok"`
		Goal agent.GoalSpec `json:"goal"`
	}
	_ = json.NewDecoder(addGoalResp.Body).Decode(&addedGoal)
	addGoalResp.Body.Close()
	if !addedGoal.OK || addedGoal.Goal.ID == "" {
		t.Fatalf("unexpected POST /goals response: %+v", addedGoal)
	}

	// PUT /goals/{goalId}
	editReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/tasks/"+created.ID+"/goals/"+addedGoal.Goal.ID, bytes.NewBufferString(`{"text":"测试小程序注册入口验证码复用与暴力猜解","status":"proven"}`))
	editReq.Header.Set("Content-Type", "application/json")
	editResp, err := http.DefaultClient.Do(editReq)
	if err != nil || editResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /goals/{goalId} failed: resp=%v err=%v", editResp, err)
	}
	var editedGoal struct {
		OK   bool           `json:"ok"`
		Goal agent.GoalSpec `json:"goal"`
	}
	_ = json.NewDecoder(editResp.Body).Decode(&editedGoal)
	editResp.Body.Close()
	if editedGoal.Goal.Status != "proven" || !strings.Contains(editedGoal.Goal.Description, "暴力猜解") {
		t.Fatalf("unexpected PUT /goals/{goalId} result: %+v", editedGoal)
	}

	// DELETE /goals/{goalId}
	delGoalReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/tasks/"+created.ID+"/goals/"+addedGoal.Goal.ID, nil)
	delGoalResp, err := http.DefaultClient.Do(delGoalReq)
	if err != nil || delGoalResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /goals/{goalId} failed: resp=%v err=%v", delGoalResp, err)
	}
	delGoalResp.Body.Close()

	// POST /constraints & DELETE /constraints/{constraintId}
	addConsResp, err := http.Post(ts.URL+"/api/v1/tasks/"+created.ID+"/constraints", "application/json", strings.NewReader(`{"type":"deny","description":"禁止请求 /delete 路径"}`))
	if err != nil || addConsResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /constraints failed: resp=%v err=%v", addConsResp, err)
	}
	var addedCons struct {
		OK         bool             `json:"ok"`
		Constraint agent.Constraint `json:"constraint"`
	}
	_ = json.NewDecoder(addConsResp.Body).Decode(&addedCons)
	addConsResp.Body.Close()
	if addedCons.Constraint.ID == "" || addedCons.Constraint.Type != "deny" {
		t.Fatalf("unexpected POST /constraints response: %+v", addedCons)
	}

	delConsReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/tasks/"+created.ID+"/constraints/"+addedCons.Constraint.ID, nil)
	delConsResp, err := http.DefaultClient.Do(delConsReq)
	if err != nil || delConsResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /constraints/{constraintId} failed: resp=%v err=%v", delConsResp, err)
	}
	delConsResp.Body.Close()

	// 3. MainAgent Chat APIs (POST & GET /chat).
	chatResp, err := http.Post(ts.URL+"/api/v1/tasks/"+created.ID+"/chat", "application/json", strings.NewReader(`{"message":"禁止访问 /billing 计费接口"}`))
	if err != nil || chatResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /chat failed: resp=%v err=%v", chatResp, err)
	}
	var chatMsg engine.ChatMessage
	_ = json.NewDecoder(chatResp.Body).Decode(&chatMsg)
	chatResp.Body.Close()
	if chatMsg.Role != "assistant" || len(chatMsg.ActionsTaken) == 0 {
		t.Fatalf("unexpected POST /chat response: %+v", chatMsg)
	}

	listChatResp, err := http.Get(ts.URL + "/api/v1/tasks/" + created.ID + "/chat")
	if err != nil || listChatResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /chat failed: resp=%v err=%v", listChatResp, err)
	}
	var chatList struct {
		Messages []engine.ChatMessage `json:"messages"`
	}
	_ = json.NewDecoder(listChatResp.Body).Decode(&chatList)
	listChatResp.Body.Close()
	if len(chatList.Messages) != 2 {
		t.Fatalf("expected 2 chat messages, got %d", len(chatList.Messages))
	}

	// 4. Intercept toggle & Approvals list APIs.
	putIntReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/tasks/"+created.ID+"/intercept", bytes.NewBufferString(`{"intercept_mode":"custody"}`))
	putIntReq.Header.Set("Content-Type", "application/json")
	putIntResp, err := http.DefaultClient.Do(putIntReq)
	if err != nil || putIntResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /intercept failed: resp=%v err=%v", putIntResp, err)
	}
	var intResp struct {
		InterceptMode string `json:"intercept_mode"`
	}
	_ = json.NewDecoder(putIntResp.Body).Decode(&intResp)
	putIntResp.Body.Close()
	if intResp.InterceptMode != "custody" {
		t.Fatalf("expected intercept_mode=custody, got %q", intResp.InterceptMode)
	}

	taskAprResp, err := http.Get(ts.URL + "/api/v1/tasks/" + created.ID + "/approvals")
	if err != nil || taskAprResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /tasks/{id}/approvals failed: resp=%v err=%v", taskAprResp, err)
	}
	var taskApr struct {
		Approvals     []engine.ApprovalRecord `json:"approvals"`
		InterceptMode string                  `json:"intercept_mode"`
	}
	_ = json.NewDecoder(taskAprResp.Body).Decode(&taskApr)
	taskAprResp.Body.Close()
	if taskApr.InterceptMode != "custody" {
		t.Fatalf("expected intercept_mode=custody from /approvals, got %q", taskApr.InterceptMode)
	}

	globalAprResp, err := http.Get(ts.URL + "/api/v1/approvals")
	if err != nil || globalAprResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/approvals failed: resp=%v err=%v", globalAprResp, err)
	}
	globalAprResp.Body.Close()

	// 5. Verify GET /api/v1/agents returns all 5 built-in agents.
	agentsResp, err := http.Get(ts.URL + "/api/v1/agents")
	if err != nil || agentsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/agents failed: resp=%v err=%v", agentsResp, err)
	}
	var agentsPayload struct {
		Agents []agent.AgentSpec `json:"agents"`
	}
	_ = json.NewDecoder(agentsResp.Body).Decode(&agentsPayload)
	agentsResp.Body.Close()
	if len(agentsPayload.Agents) != 5 {
		t.Fatalf("expected 5 built-in agents from GET /api/v1/agents, got %d", len(agentsPayload.Agents))
	}
}

func TestInterceptConfigRESTEndpoints(t *testing.T) {
	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mgr := engine.NewManager(engine.ManagerConfig{
		LLMClient:  &stubRedTeamLLM{},
		Store:      store,
		GraphStore: gs,
	})
	srv := NewWithManager(config.Config{}, store, gs, mgr)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. GET /api/v1/intercept/config returns defaults.
	getResp, err := http.Get(ts.URL + "/api/v1/intercept/config")
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/intercept/config failed: resp=%v err=%v", getResp, err)
	}
	var defCfg engine.InterceptConfig
	if err := json.NewDecoder(getResp.Body).Decode(&defCfg); err != nil {
		t.Fatalf("decode default InterceptConfig failed: %v", err)
	}
	getResp.Body.Close()
	if defCfg.DefaultMode != engine.InterceptModeOff || defCfg.BurstRepeatThreshold != 5 || defCfg.CustodyFallback != engine.CustodyFallbackEscalateManual {
		t.Fatalf("unexpected default InterceptConfig: %+v", defCfg)
	}
	if defCfg.MCPInterceptEnabled || defCfg.CustodyTimeoutSeconds != engine.DefaultCustodyTimeoutSeconds || defCfg.ManualTimeoutSeconds != engine.DefaultManualTimeoutSeconds || len(defCfg.BuiltinRules) != 3 {
		t.Fatalf("unexpected default built-in rules / timeouts: %+v", defCfg)
	}

	// 2. PUT /api/v1/intercept/config updates & normalizes config.
	putBody := `{
		"default_mode": "manual",
		"burst_repeat_enabled": true,
		"burst_repeat_threshold": 3,
		"sensitive_url_enabled": true,
		"sensitive_keywords": ["pay", "withdraw"],
		"builtin_rules": [
			{"id": "builtin_destructive_http", "enabled": false},
			{"id": "builtin_dangerous_shell", "enabled": true},
			{"id": "builtin_sensitive_files", "enabled": true}
		],
		"custom_rules": [
			{
				"name": "提现接口拦截",
				"tool_pattern": "http_probe",
				"arg_pattern": "withdraw",
				"risk_reason": "涉及资金提现操作",
				"enabled": true
			}
		],
		"custody_profile_id": "llm_1",
		"custody_fallback": "auto_reject",
		"custody_timeout_seconds": 45,
		"manual_timeout_seconds": 180,
		"custody_system_prompt": ""
	}`
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/intercept/config", strings.NewReader(putBody))
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/intercept/config failed: resp=%v err=%v", putResp, err)
	}
	var updatedCfg engine.InterceptConfig
	if err := json.NewDecoder(putResp.Body).Decode(&updatedCfg); err != nil {
		t.Fatalf("decode updated InterceptConfig failed: %v", err)
	}
	putResp.Body.Close()
	if updatedCfg.DefaultMode != engine.InterceptModeManual || updatedCfg.BurstRepeatThreshold != 3 || updatedCfg.CustodyFallback != engine.CustodyFallbackAutoReject {
		t.Fatalf("unexpected updated InterceptConfig: %+v", updatedCfg)
	}
	if updatedCfg.CustodyTimeoutSeconds != 45 || updatedCfg.ManualTimeoutSeconds != 180 {
		t.Fatalf("expected updated timeouts 45/180, got %d/%d", updatedCfg.CustodyTimeoutSeconds, updatedCfg.ManualTimeoutSeconds)
	}
	if len(updatedCfg.BuiltinRules) != 3 || updatedCfg.BuiltinRules[0].Enabled {
		t.Fatalf("expected builtin_destructive_http disabled after PUT, got %+v", updatedCfg.BuiltinRules)
	}
	if updatedCfg.CustodySystemPrompt != engine.DefaultCustodySystemPrompt {
		t.Fatalf("expected empty prompt to restore default, got %q", updatedCfg.CustodySystemPrompt)
	}
	if len(updatedCfg.CustomRules) != 1 || updatedCfg.CustomRules[0].ID == "" {
		t.Fatalf("expected 1 custom rule with generated ID, got %+v", updatedCfg.CustomRules)
	}

	// 3. Invalid default_mode returns 400.
	badReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/intercept/config", strings.NewReader(`{"default_mode":"invalid"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("PUT invalid default_mode failed: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid default_mode, got %d", badResp.StatusCode)
	}

	// 4. POST /api/v1/tasks omitting intercept_mode inherits default_mode ("manual").
	createResp, err := http.Post(ts.URL+"/api/v1/tasks", "application/json", strings.NewReader(`{
		"name": "继承默认拦截模式测试",
		"target_url": "https://inherit.example.test/signup",
		"template_ids": ["multi_entry_discovery"],
		"authorized": true
	}`))
	if err != nil || createResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/tasks failed: resp=%v err=%v", createResp, err)
	}
	var created apiTask
	_ = json.NewDecoder(createResp.Body).Decode(&created)
	createResp.Body.Close()
	if created.InterceptMode != "manual" {
		t.Fatalf("expected task to inherit default_mode=manual, got %q", created.InterceptMode)
	}
}
