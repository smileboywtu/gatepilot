package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/mcp"
)

func newMockMCPHTTPServer(t *testing.T, expectedAuth string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expectedAuth != "" && r.Header.Get("Authorization") != expectedAuth {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"protocolVersion":"2025-03-26","serverInfo":{"name":"intel-mcp","version":"1.2.3"},"capabilities":{"tools":{}}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"tools":[{"name":"whois_lookup","description":"查询域名 WHOIS 注册信息","inputSchema":{"type":"object","properties":{"domain":{"type":"string"}},"required":["domain"]}}]}}`))
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &params)
			domain, _ := params.Arguments["domain"].(string)
			resp := map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "WHOIS result for " + domain + ": Registrar=Example"},
					},
					"isError": false,
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
		}
	}))
}

func TestMCPRESTCRUDTestSyncToolsAndWorkerDispatch(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	const secretAuth = "Bearer mcp-secret-token-9999"
	mcpSrv := newMockMCPHTTPServer(t, secretAuth)
	defer mcpSrv.Close()

	srv := New(config.Config{Env: "test"}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. POST /api/v1/mcp/servers
	createPayload, _ := json.Marshal(map[string]any{
		"name":      "ThreatIntel",
		"transport": "http",
		"url":       mcpSrv.URL,
		"headers": map[string]string{
			"Authorization": secretAuth,
		},
		"enabled": true,
	})
	resp, err := http.Post(ts.URL+"/api/v1/mcp/servers", "application/json", bytes.NewReader(createPayload))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/mcp/servers failed: resp=%v err=%v", resp, err)
	}
	rawCreated, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawCreated), "mcp-secret-token-9999") {
		t.Fatalf("raw MCP Authorization header leaked in POST response: %s", string(rawCreated))
	}
	var created mcp.ServerConfig
	if err := json.Unmarshal(rawCreated, &created); err != nil || created.ID == "" {
		t.Fatalf("failed to decode created MCP server: %s err=%v", string(rawCreated), err)
	}

	// 2. GET /api/v1/mcp/servers -> masked headers
	listResp, err := http.Get(ts.URL + "/api/v1/mcp/servers")
	if err != nil || listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/mcp/servers failed: resp=%v err=%v", listResp, err)
	}
	rawList, _ := io.ReadAll(listResp.Body)
	_ = listResp.Body.Close()
	if strings.Contains(string(rawList), "mcp-secret-token-9999") {
		t.Fatalf("raw MCP Authorization header leaked in GET list: %s", string(rawList))
	}
	var listBody struct {
		Servers []mcp.ServerConfig `json:"servers"`
	}
	_ = json.Unmarshal(rawList, &listBody)
	if len(listBody.Servers) != 1 || listBody.Servers[0].ID != created.ID {
		t.Fatalf("unexpected MCP servers list: %+v", listBody.Servers)
	}

	// 3. PUT /api/v1/mcp/servers/{id} echoing back masked header preserves secret
	updatePayload, _ := json.Marshal(map[string]any{
		"name":      "ThreatIntel",
		"transport": "http",
		"url":       mcpSrv.URL,
		"headers":   listBody.Servers[0].Headers,
		"enabled":   true,
	})
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/mcp/servers/"+created.ID, bytes.NewReader(updatePayload))
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/mcp/servers/{id} failed: resp=%v err=%v", putResp, err)
	}
	_ = putResp.Body.Close()

	// 4. POST /api/v1/mcp/servers/{id}/test
	testResp, err := http.Post(ts.URL+"/api/v1/mcp/servers/"+created.ID+"/test", "application/json", strings.NewReader("{}"))
	if err != nil || testResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/mcp/servers/{id}/test failed: resp=%v err=%v", testResp, err)
	}
	var testRes mcp.TestResult
	_ = json.NewDecoder(testResp.Body).Decode(&testRes)
	_ = testResp.Body.Close()
	if !testRes.OK || testRes.ToolCount != 1 || testRes.ServerName != "intel-mcp" {
		t.Fatalf("unexpected MCP test result: %+v", testRes)
	}

	// 5. POST /api/v1/mcp/servers/{id}/sync
	syncResp, err := http.Post(ts.URL+"/api/v1/mcp/servers/"+created.ID+"/sync", "application/json", strings.NewReader("{}"))
	if err != nil || syncResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/mcp/servers/{id}/sync failed: resp=%v err=%v", syncResp, err)
	}
	var syncBody struct {
		Server mcp.ServerConfig `json:"server"`
	}
	_ = json.NewDecoder(syncResp.Body).Decode(&syncBody)
	_ = syncResp.Body.Close()
	if !syncBody.Server.Healthy || len(syncBody.Server.Tools) != 1 {
		t.Fatalf("unexpected MCP sync result: %+v", syncBody.Server)
	}
	qualifiedName := syncBody.Server.Tools[0].QualifiedName
	if !strings.HasPrefix(qualifiedName, "mcp_") {
		t.Fatalf("expected qualified MCP tool name starting with mcp_, got %q", qualifiedName)
	}

	// 6. GET /api/v1/tools exposes enabled MCP remote tool with category "mcp"
	toolsResp, err := http.Get(ts.URL + "/api/v1/tools")
	if err != nil || toolsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/tools failed: resp=%v err=%v", toolsResp, err)
	}
	var toolsBody struct {
		Tools []agent.ToolSpec `json:"tools"`
	}
	_ = json.NewDecoder(toolsResp.Body).Decode(&toolsBody)
	_ = toolsResp.Body.Close()
	foundMCPTool := false
	for _, tool := range toolsBody.Tools {
		if tool.Name == qualifiedName && tool.Category == "mcp" && tool.Enabled {
			foundMCPTool = true
			break
		}
	}
	if !foundMCPTool {
		t.Fatalf("expected %q (category=mcp) in GET /api/v1/tools, got %+v", qualifiedName, toolsBody.Tools)
	}

	// 7. Worker ToolBox exposes & dispatches mcp_* tool via mcp.Manager.CallTool
	tb := agent.NewToolBox(agent.ToolBoxConfig{
		Guard:        guardrails.New(guardrails.Policy{Authorized: true, AllowedHosts: []string{"example.com"}}),
		MCPManager:   srv.Engine().MCP(),
		ToolRegistry: srv.Engine().Tools(),
		AllowedTools: []string{"http_probe", "fetch_page_and_js"},
	})
	defs := tb.Definitions()
	hasDef := false
	for _, d := range defs {
		if d.Name == qualifiedName {
			hasDef = true
			break
		}
	}
	if !hasDef {
		t.Fatalf("expected Worker ToolBox.Definitions() to contain %q", qualifiedName)
	}
	out, err := tb.Execute(context.Background(), "intent_1", qualifiedName, `{"domain":"example.com"}`)
	if err != nil {
		t.Fatalf("ToolBox.Execute(%q) failed: %v", qualifiedName, err)
	}
	if !strings.Contains(out, "WHOIS result for example.com") {
		t.Fatalf("unexpected MCP tool output: %s", out)
	}

	// 8. DELETE /api/v1/mcp/servers/{id}
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/mcp/servers/"+created.ID, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/v1/mcp/servers/{id} failed: resp=%v err=%v", delResp, err)
	}
	_ = delResp.Body.Close()

	if len(srv.Engine().MCP().ListServers()) != 0 {
		t.Fatalf("expected 0 MCP servers after delete")
	}
}

func TestActiveLLMProfileAPIAndPriority(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	var hitP1, hitP2 atomic.Int32
	mockOpenAI := func(counter *atomic.Int32, reply string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"` + reply + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
		}))
	}
	s1 := mockOpenAI(&hitP1, "from-p1")
	defer s1.Close()
	s2 := mockOpenAI(&hitP2, "from-p2")
	defer s2.Close()

	srv := New(config.Config{Env: "test"}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Add profile 1 -> auto-activated
	p1Body, _ := json.Marshal(map[string]any{
		"id": "p1", "name": "Profile 1", "provider": "openai",
		"base_url": s1.URL, "api_key": "sk-p1-1234567890", "model": "gpt-p1", "enabled": true,
	})
	r1, err := http.Post(ts.URL+"/api/v1/llm/profiles", "application/json", bytes.NewReader(p1Body))
	if err != nil || r1.StatusCode != http.StatusCreated {
		t.Fatalf("create p1 failed: %v %v", r1, err)
	}
	_ = r1.Body.Close()

	// Add profile 2 -> p1 remains active
	p2Body, _ := json.Marshal(map[string]any{
		"id": "p2", "name": "Profile 2", "provider": "openai",
		"base_url": s2.URL, "api_key": "sk-p2-1234567890", "model": "gpt-p2", "enabled": true,
	})
	r2, err := http.Post(ts.URL+"/api/v1/llm/profiles", "application/json", bytes.NewReader(p2Body))
	if err != nil || r2.StatusCode != http.StatusCreated {
		t.Fatalf("create p2 failed: %v %v", r2, err)
	}
	_ = r2.Body.Close()

	// GET /api/v1/llm/profiles returns active_profile_id == "p1"
	getProfiles := func() (string, agent.LLMRouting) {
		resp, err := http.Get(ts.URL + "/api/v1/llm/profiles")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/llm/profiles failed: %v %v", resp, err)
		}
		defer func() { _ = resp.Body.Close() }()
		var body struct {
			ActiveProfileID string           `json:"active_profile_id"`
			Routing         agent.LLMRouting `json:"routing"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return body.ActiveProfileID, body.Routing
	}

	activeID, _ := getProfiles()
	if activeID != "p1" {
		t.Fatalf("expected auto-activated active_profile_id=p1, got %q", activeID)
	}

	// Activate p2 via POST /api/v1/llm/profiles/p2/activate
	actResp, err := http.Post(ts.URL+"/api/v1/llm/profiles/p2/activate", "application/json", strings.NewReader("{}"))
	if err != nil || actResp.StatusCode != http.StatusOK {
		t.Fatalf("activate p2 failed: %v %v", actResp, err)
	}
	var actBody struct {
		ActiveProfileID string           `json:"active_profile_id"`
		Profile         agent.LLMProfile `json:"profile"`
	}
	_ = json.NewDecoder(actResp.Body).Decode(&actBody)
	_ = actResp.Body.Close()
	if actBody.ActiveProfileID != "p2" || actBody.Profile.ID != "p2" {
		t.Fatalf("unexpected activate response: %+v", actBody)
	}

	// ChatForRole with no task/role override prioritizes ActiveProfileID (p2) first
	chatResp, usedProf, err := srv.Engine().LLMPool().ChatForRole(
		context.Background(),
		agent.RoleWorker,
		nil,
		"",
		agent.ChatRequest{Messages: []agent.Message{{Role: "user", Content: "hi"}}},
		nil,
	)
	if err != nil {
		t.Fatalf("ChatForRole failed: %v", err)
	}
	if usedProf.ID != "p2" || chatResp.Content != "from-p2" || hitP2.Load() != 1 || hitP1.Load() != 0 {
		t.Fatalf("expected active profile p2 to be prioritized, got prof=%s content=%q hitP1=%d hitP2=%d",
			usedProf.ID, chatResp.Content, hitP1.Load(), hitP2.Load())
	}

	// Deleting p2 re-selects p1 as active_profile_id
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/llm/profiles/p2", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete p2 failed: %v %v", delResp, err)
	}
	_ = delResp.Body.Close()

	activeAfterDel, _ := getProfiles()
	if activeAfterDel != "p1" {
		t.Fatalf("expected active_profile_id to re-select p1 after deleting p2, got %q", activeAfterDel)
	}
}

func TestTaskLevelRetesterAndWrapupFields(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	srv := New(config.Config{Env: "test"}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	createBody, _ := json.Marshal(map[string]any{
		"name":                 "Task-Level Config Test",
		"target_url":           "https://example.com/signup",
		"template_ids":         []string{"register_entry_recon"},
		"retester_profile_id":  "prof_retester_custom",
		"wrapup_grace_seconds": 42,
		"auto_start":           false,
	})
	resp, err := http.Post(ts.URL+"/api/v1/tasks", "application/json", bytes.NewReader(createBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/tasks failed: %v %v", resp, err)
	}
	var created apiTask
	_ = json.NewDecoder(resp.Body).Decode(&created)
	_ = resp.Body.Close()

	if created.RetesterProfileID != "prof_retester_custom" {
		t.Fatalf("expected retester_profile_id=prof_retester_custom, got %q", created.RetesterProfileID)
	}
	if created.WrapupGraceSeconds != 42 {
		t.Fatalf("expected wrapup_grace_seconds=42, got %d", created.WrapupGraceSeconds)
	}

	// Verify GET /api/v1/tasks/{id} returns them too
	getResp, err := http.Get(ts.URL + "/api/v1/tasks/" + created.ID)
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/tasks/{id} failed: %v %v", getResp, err)
	}
	var detail apiTaskDetail
	_ = json.NewDecoder(getResp.Body).Decode(&detail)
	_ = getResp.Body.Close()
	if detail.Task.RetesterProfileID != "prof_retester_custom" || detail.Task.WrapupGraceSeconds != 42 {
		t.Fatalf("GET task detail missing task-level fields: %+v", detail.Task)
	}
}

type mockSideQALLM struct {
	reply    string
	lastUser string
}

func (m *mockSideQALLM) ChatWithTools(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	if len(req.Messages) > 0 {
		m.lastUser = req.Messages[len(req.Messages)-1].Content
	}
	return agent.ChatResponse{Content: m.reply}, nil
}

func (m *mockSideQALLM) TestConnection(_ context.Context) error { return nil }

func TestSideQuestionModeFallbackAndMockLLM(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	// Part A: Fallback mode (no LLM configured)
	srvFallback := New(config.Config{Env: "test"}, db.NewMemStore())
	tsFallback := httptest.NewServer(srvFallback.Handler())
	defer tsFallback.Close()

	taskReq, _ := json.Marshal(map[string]any{
		"name":         "旁路问答兜底测试",
		"target_url":   "https://target.example.com/register",
		"template_ids": []string{"register_entry_recon"},
		"auto_start":   false,
	})
	createResp, err := http.Post(tsFallback.URL+"/api/v1/tasks", "application/json", bytes.NewReader(taskReq))
	if err != nil || createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create task failed: %v %v", createResp, err)
	}
	var taskFallback apiTask
	_ = json.NewDecoder(createResp.Body).Decode(&taskFallback)
	_ = createResp.Body.Close()

	askResp, err := http.Post(tsFallback.URL+"/api/v1/tasks/"+taskFallback.ID+"/ask", "application/json", strings.NewReader(`{"question":"目前发现了多少资产？"}`))
	if err != nil || askResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /ask fallback failed: %v %v", askResp, err)
	}
	var qaItem engine.SideQAItem
	_ = json.NewDecoder(askResp.Body).Decode(&qaItem)
	_ = askResp.Body.Close()

	if qaItem.ID == "" || qaItem.TaskID != taskFallback.ID || qaItem.Model != "fallback-snapshot" {
		t.Fatalf("unexpected fallback QA item: %+v", qaItem)
	}
	if !strings.Contains(qaItem.Answer, "target.example.com") || !strings.Contains(qaItem.Answer, "已发现资产") {
		t.Fatalf("expected deterministic Chinese snapshot summary, got: %s", qaItem.Answer)
	}

	// GET /api/v1/tasks/{id}/qa returns the recorded item
	qaListResp, err := http.Get(tsFallback.URL + "/api/v1/tasks/" + taskFallback.ID + "/qa")
	if err != nil || qaListResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /qa failed: %v %v", qaListResp, err)
	}
	var qaList struct {
		Items []engine.SideQAItem `json:"items"`
	}
	_ = json.NewDecoder(qaListResp.Body).Decode(&qaList)
	_ = qaListResp.Body.Close()
	if len(qaList.Items) != 1 || qaList.Items[0].ID != qaItem.ID {
		t.Fatalf("unexpected QA list: %+v", qaList.Items)
	}

	// Verify task status was NOT mutated by side question
	afterTask, err := srvFallback.Engine().GetTask(taskFallback.ID)
	if err != nil || afterTask.Status != engine.TaskStatusPending {
		t.Fatalf("side question must not mutate task status, got %s err=%v", afterTask.Status, err)
	}

	// Part B: With Mock LLM
	mockLLM := &mockSideQALLM{reply: "当前任务处于待启动状态，已初始化 3 个基础资产节点，尚未发现高危缺陷。"}
	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mgr := engine.NewManager(engine.ManagerConfig{
		LLMClient:  mockLLM,
		Store:      store,
		GraphStore: gs,
	})
	srvLLM := NewWithManager(config.Config{Env: "test"}, store, gs, mgr)
	tsLLM := httptest.NewServer(srvLLM.Handler())
	defer tsLLM.Close()

	createResp2, err := http.Post(tsLLM.URL+"/api/v1/tasks", "application/json", bytes.NewReader(taskReq))
	if err != nil || createResp2.StatusCode != http.StatusCreated {
		t.Fatalf("create task (LLM) failed: %v %v", createResp2, err)
	}
	var taskLLM apiTask
	_ = json.NewDecoder(createResp2.Body).Decode(&taskLLM)
	_ = createResp2.Body.Close()

	askResp2, err := http.Post(tsLLM.URL+"/api/v1/tasks/"+taskLLM.ID+"/ask", "application/json", strings.NewReader(`{"question":"现在进展如何？"}`))
	if err != nil || askResp2.StatusCode != http.StatusOK {
		t.Fatalf("POST /ask (mock LLM) failed: %v %v", askResp2, err)
	}
	var qaLLM engine.SideQAItem
	_ = json.NewDecoder(askResp2.Body).Decode(&qaLLM)
	_ = askResp2.Body.Close()

	if qaLLM.Answer != mockLLM.reply || qaLLM.Model != "override" {
		t.Fatalf("unexpected mock LLM QA item: %+v", qaLLM)
	}
	if !strings.Contains(mockLLM.lastUser, "target.example.com") || !strings.Contains(mockLLM.lastUser, "现在进展如何？") {
		t.Fatalf("expected live task snapshot and user question in LLM prompt, got: %s", mockLLM.lastUser)
	}
}
