package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/mail"
)

// scriptedLLMClient drives deterministic Planner + Worker turns for end-to-end API testing.
type scriptedLLMClient struct {
	mu          sync.Mutex
	targetURL   string
	registerURL string
	plannerStep int
	workerStep  int
	lastTraffic string
	lastAssetID string
}

func (m *scriptedLLMClient) TestConnection(_ context.Context) error {
	return nil
}

func (m *scriptedLLMClient) ChatWithTools(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.Contains(req.SystemPrompt, "Planner") {
		m.plannerStep++
		if m.plannerStep == 1 {
			return agent.ChatResponse{
				Content: "首先派发入口测绘与短板探测意图。",
				ToolCalls: []agent.ToolCall{
					{
						ID:   "p_todo_1",
						Name: "update_todo_list",
						Arguments: mustMarshal(map[string]any{
							"items": []map[string]any{
								{"id": "todo_1", "title": "测绘注册入口并探测 H5 接口", "status": "in_progress", "priority": "high"},
							},
						}),
					},
					{
						ID:   "p_dispatch_1",
						Name: "dispatch_intent",
						Arguments: mustMarshal(map[string]any{
							"goal_id":     "goal_1_multi_entry_discovery",
							"todo_id":     "todo_1",
							"title":       "探测目标注册页面与提交接口",
							"instruction": "抓取页面并探测注册接口是否缺少频控与验证码",
							"target_hint": m.targetURL,
							"priority":    "high",
						}),
					},
				},
			}, nil
		}
		return agent.ChatResponse{
			Content: "目标已验证完毕，结束探索。",
			ToolCalls: []agent.ToolCall{
				{
					ID:   "p_proven_1",
					Name: "mark_goal_proven",
					Arguments: mustMarshal(map[string]any{
						"goal_id": "goal_1_multi_entry_discovery",
						"summary": "已发现弱防护 H5 注册接口并留存证据",
					}),
				},
				{
					ID:        "p_finish_1",
					Name:      "finish_exploration",
					Arguments: `{"summary":"探索完成"}`,
				},
			},
		}, nil
	}

	// Worker turns: extract traffic_id / asset_id from previous tool outputs.
	for _, msg := range req.Messages {
		if msg.Role == "tool" {
			var parsed map[string]any
			if json.Unmarshal([]byte(msg.Content), &parsed) == nil {
				if aid, ok := parsed["asset_id"].(string); ok && aid != "" {
					m.lastAssetID = aid
				}
				if attempts, ok := parsed["attempts"].([]any); ok && len(attempts) > 0 {
					if att, ok := attempts[0].(map[string]any); ok {
						if tid, ok := att["traffic_id"].(string); ok && tid != "" {
							m.lastTraffic = tid
						}
					}
				}
			}
		}
	}

	m.workerStep++
	switch m.workerStep {
	case 1:
		return agent.ChatResponse{
			Content: "先抓取注册页面并提取接口。",
			ToolCalls: []agent.ToolCall{
				{
					ID:        "w_fetch_1",
					Name:      "fetch_page_and_js",
					Arguments: mustMarshal(map[string]any{"url": m.targetURL}),
				},
			},
		}, nil
	case 2:
		return agent.ChatResponse{
			Content: "对发现的注册端点发送探测请求并写入资产。",
			ToolCalls: []agent.ToolCall{
				{
					ID:   "w_asset_1",
					Name: "record_asset",
					Arguments: mustMarshal(map[string]any{
						"node_type": "endpoint",
						"name":      "POST /signup/h5",
						"metadata": map[string]any{
							"method":      "POST",
							"url":         m.registerURL,
							"auth_method": "sms",
						},
					}),
				},
				{
					ID:   "w_probe_1",
					Name: "http_probe",
					Arguments: mustMarshal(map[string]any{
						"method": "POST",
						"url":    m.registerURL,
						"body":   `{"account":"gp_test_001"}`,
						"repeat": 1,
					}),
				},
			},
		}, nil
	case 3:
		evIDs := []string{}
		if m.lastTraffic != "" {
			evIDs = append(evIDs, m.lastTraffic)
		}
		return agent.ChatResponse{
			Content: "确认存在无验证码直调注册缺陷，写入 Fact 与 Finding。",
			ToolCalls: []agent.ToolCall{
				{
					ID:   "w_fact_1",
					Name: "record_fact",
					Arguments: mustMarshal(map[string]any{
						"asset_id":   m.lastAssetID,
						"traffic_id": m.lastTraffic,
						"summary":    "POST /signup/h5 无需验证码即可直接注册成功",
						"confidence": "high",
					}),
				},
				{
					ID:   "w_find_1",
					Name: "record_finding",
					Arguments: mustMarshal(map[string]any{
						"asset_id":     m.lastAssetID,
						"severity":     "high",
						"title":        "H5 注册接口缺少验证码与频控防护",
						"entry_point":  m.registerURL,
						"auth_method":  "sms",
						"summary":      "纯 HTTP 请求可直接完成注册返回 201。",
						"remediation":  "在 H5 注册入口强制校验服务端人机验证码并启用 IP/设备频控。",
						"evidence_ids": evIDs,
					}),
				},
			},
		}, nil
	default:
		return agent.ChatResponse{
			Content: "探测完成，已记录资产、事实与高危缺陷。",
		}, nil
	}
}

func mustMarshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAutonomousExplorationFullEndToEndAPI(t *testing.T) {
	// Mock target application whose H5 registration endpoint starts vulnerable (201)
	// and can be patched (429) to verify finding retest!
	var targetMu sync.Mutex
	patched := false
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><body><form action="/signup/h5" method="POST"><input name="account"/></form></body></html>`))
		case "/signup/h5":
			targetMu.Lock()
			isPatched := patched
			targetMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if isPatched {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"rate limited"}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"status":"registered","dyed":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer targetSrv.Close()

	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mockLLM := &scriptedLLMClient{
		targetURL:   targetSrv.URL + "/register",
		registerURL: targetSrv.URL + "/signup/h5",
	}
	mgr := engine.NewManager(engine.ManagerConfig{
		LLMClient:  mockLLM,
		Store:      store,
		GraphStore: gs,
	})
	srv := NewWithManager(config.Config{
		Env:           "test",
		DyeHMACSecret: "integration-hmac-secret",
	}, store, gs, mgr)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Create task with selected templates + optional cURL seed (auto_start=false first so we can attach SSE)
	createPayload, _ := json.Marshal(map[string]any{
		"name":         "H5 注册防线自主评估",
		"target_url":   targetSrv.URL + "/register",
		"template_ids": []string{"multi_entry_discovery"},
		"note":         "重点检查 H5 落地页注册口",
		"har_or_curl":  fmt.Sprintf(`curl -X POST "%s/signup/h5" -H "Content-Type: application/json" -d '{"account":"gp_seed"}'`, targetSrv.URL),
		"max_qps":      50,
		"max_requests": 40,
		"auto_start":   false,
	})
	resp, err := http.Post(ts.URL+"/api/v1/tasks", "application/json", bytes.NewReader(createPayload))
	if err != nil || resp.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("create task failed: status=%v err=%v body=%s", resp.StatusCode, err, string(raw))
	}
	var createdTask apiTask
	_ = json.NewDecoder(resp.Body).Decode(&createdTask)
	_ = resp.Body.Close()
	if createdTask.ID == "" || createdTask.Name != "H5 注册防线自主评估" || createdTask.Status != "pending" {
		t.Fatalf("unexpected created task: %+v", createdTask)
	}

	// 2. Attach real SSE stream to GET /api/v1/tasks/{id}/events
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/tasks/"+createdTask.ID+"/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE connect failed: %v", err)
	}
	if ct := sseResp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}

	sseEventsCh := make(chan apiActivityEvent, 64)
	go func() {
		defer sseResp.Body.Close()
		scanner := bufio.NewScanner(sseResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				var evt apiActivityEvent
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt) == nil {
					sseEventsCh <- evt
				}
			}
		}
	}()

	// 3. Inject a human-in-the-loop hint via POST /api/v1/tasks/{id}/hint
	hintBody, _ := json.Marshal(map[string]any{"content": "请优先验证 /signup/h5 是否缺少验证码"})
	resp, err = http.Post(ts.URL+"/api/v1/tasks/"+createdTask.ID+"/hint", "application/json", bytes.NewReader(hintBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("post hint failed: %v %v", resp, err)
	}
	var hintOut struct {
		OK     bool   `json:"ok"`
		HintID string `json:"hint_id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&hintOut)
	_ = resp.Body.Close()
	if !hintOut.OK || hintOut.HintID == "" {
		t.Fatalf("unexpected hint response: %+v", hintOut)
	}

	// 4. Start task via POST /api/v1/tasks/{id}/start
	resp, err = http.Post(ts.URL+"/api/v1/tasks/"+createdTask.ID+"/start", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("start task failed: status=%v err=%v body=%s", resp.StatusCode, err, string(raw))
	}
	_ = resp.Body.Close()

	// 5. Wait for task to reach completed status
	deadline := time.Now().Add(5 * time.Second)
	var detail apiTaskDetail
	for time.Now().Before(deadline) {
		r, err := http.Get(ts.URL + "/api/v1/tasks/" + createdTask.ID)
		if err == nil && r.StatusCode == http.StatusOK {
			_ = json.NewDecoder(r.Body).Decode(&detail)
			_ = r.Body.Close()
			if detail.Task.Status == "completed" || detail.Task.Status == "failed" {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	if detail.Task.Status != "completed" {
		t.Fatalf("expected task completed, got status=%q err=%q", detail.Task.Status, detail.Task.ErrorMessage)
	}
	if len(detail.Todos) == 0 || len(detail.Intents) == 0 || len(detail.Activities) == 0 {
		t.Fatalf("expected non-empty todos/intents/activities, got todos=%d intents=%d activities=%d",
			len(detail.Todos), len(detail.Intents), len(detail.Activities))
	}

	// Verify SSE delivered real-time events
	sseCancel()
	receivedSSE := 0
	for {
		select {
		case <-sseEventsCh:
			receivedSSE++
		default:
			goto sseDone
		}
	}
sseDone:
	if receivedSSE == 0 {
		t.Fatal("expected at least 1 real-time SSE ActivityEvent")
	}

	// 6. GET /api/v1/tasks/{id}/graph
	resp, err = http.Get(ts.URL + "/api/v1/tasks/" + createdTask.ID + "/graph")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get task graph failed: %v %v", resp, err)
	}
	var taskGraph apiTaskGraphResponse
	_ = json.NewDecoder(resp.Body).Decode(&taskGraph)
	_ = resp.Body.Close()
	if len(taskGraph.Nodes) < 4 || len(taskGraph.Edges) < 2 || len(taskGraph.Anchors) < 1 {
		t.Fatalf("expected populated exploration graph, got nodes=%d edges=%d anchors=%d",
			len(taskGraph.Nodes), len(taskGraph.Edges), len(taskGraph.Anchors))
	}

	// 7. GET /api/v1/tasks/{id}/findings & POST /api/v1/findings/{id}/retest
	resp, err = http.Get(ts.URL + "/api/v1/tasks/" + createdTask.ID + "/findings")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get task findings failed: %v %v", resp, err)
	}
	var findingsResp struct {
		Findings []apiFinding `json:"findings"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&findingsResp)
	_ = resp.Body.Close()
	if len(findingsResp.Findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findingsResp.Findings))
	}
	findingID := findingsResp.Findings[0].ID

	// Patch target endpoint and retest finding -> should transition to fixed!
	targetMu.Lock()
	patched = true
	targetMu.Unlock()

	resp, err = http.Post(ts.URL+"/api/v1/findings/"+findingID+"/retest", "application/json", strings.NewReader(`{}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("retest finding failed: status=%v err=%v body=%s", resp.StatusCode, err, string(raw))
	}
	var retestResp struct {
		OK      bool       `json:"ok"`
		Finding apiFinding `json:"finding"`
		Message string     `json:"message"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&retestResp)
	_ = resp.Body.Close()
	if !retestResp.OK || retestResp.Finding.RetestStatus != "fixed" {
		t.Fatalf("expected retest fixed, got %+v", retestResp)
	}

	// 8. GET /api/v1/tasks/{id}/report?format=markdown & format=json
	resp, err = http.Get(ts.URL + "/api/v1/tasks/" + createdTask.ID + "/report?format=markdown")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get markdown report failed: %v %v", resp, err)
	}
	mdBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/markdown") || !strings.Contains(string(mdBytes), createdTask.ID) {
		t.Fatalf("unexpected markdown report: ct=%q body=%s", resp.Header.Get("Content-Type"), string(mdBytes))
	}

	resp, err = http.Get(ts.URL + "/api/v1/tasks/" + createdTask.ID + "/report?format=json")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get json report failed: %v %v", resp, err)
	}
	var jsonRep map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&jsonRep)
	_ = resp.Body.Close()
	if jsonRep["run_id"] != createdTask.ID {
		t.Fatalf("expected json report run_id=%s, got %v", createdTask.ID, jsonRep["run_id"])
	}

	// 9. GET /api/v1/assets/graph & POST /api/v1/assets/import
	harImport, _ := json.Marshal(map[string]any{
		"format": "har",
		"content": fmt.Sprintf(`{"log":{"version":"1.2","entries":[{"request":{"method":"POST","url":"%s/api/v1/email/send-code","headers":[{"name":"Content-Type","value":"application/json"}],"postData":{"mimeType":"application/json","text":"{\"email\":\"a@b.test\"}"}}}]}}`, targetSrv.URL),
	})
	resp, err = http.Post(ts.URL+"/api/v1/assets/import", "application/json", bytes.NewReader(harImport))
	if err != nil || resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("import assets failed: status=%v err=%v body=%s", resp.StatusCode, err, string(raw))
	}
	var impRes importAssetResult
	_ = json.NewDecoder(resp.Body).Decode(&impRes)
	_ = resp.Body.Close()
	if impRes.ImportedCount != 1 || impRes.EndpointsAdded < 1 {
		t.Fatalf("unexpected import result: %+v", impRes)
	}

	resp, err = http.Get(ts.URL + "/api/v1/assets/graph")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get asset graph failed: %v %v", resp, err)
	}
	var assetGraph apiAssetGraphResponse
	_ = json.NewDecoder(resp.Body).Decode(&assetGraph)
	_ = resp.Body.Close()
	if len(assetGraph.Nodes) == 0 || len(assetGraph.Edges) == 0 {
		t.Fatalf("expected populated global asset graph, got %+v", assetGraph)
	}

	// 10. GET /api/v1/traffic?task_id=... and ?run_id=...
	for _, query := range []string{"?task_id=" + createdTask.ID, "?run_id=" + createdTask.ID} {
		resp, err = http.Get(ts.URL + "/api/v1/traffic" + query)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("list traffic (%s) failed: %v %v", query, resp, err)
		}
		var trafficOut struct {
			Records []apiTrafficRecord `json:"records"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&trafficOut)
		_ = resp.Body.Close()
		if len(trafficOut.Records) == 0 {
			t.Fatalf("expected recorded traffic for %s", query)
		}
		if !trafficOut.Records[0].Dyed || trafficOut.Records[0].TaskID != createdTask.ID {
			t.Fatalf("unexpected traffic record: %+v", trafficOut.Records[0])
		}
	}

	// 11. Mail Config (PUT/GET), Test, and Webhook
	mockWorker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" && r.Header.Get("Authorization") == "Bearer secret-cf-token" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer mockWorker.Close()

	cfCfg := mail.CloudflareConfig{
		Domain:      "mail-lab.example.org",
		WorkerURL:   mockWorker.URL,
		WebhookURL:  ts.URL + "/api/v1/webhooks/mail",
		SecretToken: "secret-cf-token",
		Mode:        mail.ModePush,
		Enabled:     true,
	}
	cfgBytes, _ := json.Marshal(cfCfg)
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/mail/config", bytes.NewReader(cfgBytes))
	putReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(putReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT mail config failed: %v %v", resp, err)
	}
	rawPutMail, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawPutMail), "secret-cf-token") {
		t.Fatalf("plaintext secret_token leaked in PUT mail config response: %s", string(rawPutMail))
	}
	var putMailOut apiMailConfig
	_ = json.Unmarshal(rawPutMail, &putMailOut)
	if !putMailOut.HasSecret || putMailOut.MaskedToken != "secr...oken" || putMailOut.SecretToken != "" {
		t.Fatalf("unexpected masked mail config response: %+v", putMailOut)
	}

	// GET /api/v1/mail/config must never expose plaintext secret_token
	getMailResp, err := http.Get(ts.URL + "/api/v1/mail/config")
	if err != nil || getMailResp.StatusCode != http.StatusOK {
		t.Fatalf("GET mail config failed: %v %v", getMailResp, err)
	}
	rawGetMail, _ := io.ReadAll(getMailResp.Body)
	_ = getMailResp.Body.Close()
	if strings.Contains(string(rawGetMail), "secret-cf-token") {
		t.Fatalf("plaintext secret_token leaked in GET mail config response: %s", string(rawGetMail))
	}

	// PUT with empty secret_token and PUT with masked_token must preserve existing secret
	for _, preserveTok := range []string{"", putMailOut.MaskedToken} {
		cfCfgUpdate := cfCfg
		cfCfgUpdate.SecretToken = preserveTok
		uBytes, _ := json.Marshal(cfCfgUpdate)
		uReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/mail/config", bytes.NewReader(uBytes))
		uReq.Header.Set("Content-Type", "application/json")
		uResp, uErr := http.DefaultClient.Do(uReq)
		if uErr != nil || uResp.StatusCode != http.StatusOK {
			t.Fatalf("PUT preserve secret (%q) failed: %v %v", preserveTok, uResp, uErr)
		}
		_ = uResp.Body.Close()
	}

	// POST /api/v1/mail/test with empty secret_token in body preserves stored secret
	overrideBody, _ := json.Marshal(map[string]any{
		"domain":       cfCfg.Domain,
		"worker_url":   cfCfg.WorkerURL,
		"webhook_url":  cfCfg.WebhookURL,
		"mode":         cfCfg.Mode,
		"enabled":      true,
		"secret_token": "",
	})
	resp, err = http.Post(ts.URL+"/api/v1/mail/test", "application/json", bytes.NewReader(overrideBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST mail test failed: %v %v", resp, err)
	}
	var mailTestRes mailTestResponse
	_ = json.NewDecoder(resp.Body).Decode(&mailTestRes)
	_ = resp.Body.Close()
	if !mailTestRes.OK {
		t.Fatalf("expected mail test OK, got %+v", mailTestRes)
	}

	webhookBody := `{"to":"gp_test_user@mail-lab.example.org","from":"noreply@example.org","subject":"Your verification code","text":"Your OTP code is 482910"}`
	whReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/webhooks/mail", strings.NewReader(webhookBody))
	whReq.Header.Set("Content-Type", "application/json")
	whReq.Header.Set("Authorization", "Bearer secret-cf-token")
	resp, err = http.DefaultClient.Do(whReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("authorized webhook failed: %v %v", resp, err)
	}
	var whOut struct {
		Status        string `json:"status"`
		ExtractedCode string `json:"extracted_code"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&whOut)
	_ = resp.Body.Close()
	if whOut.Status != "ok" || whOut.ExtractedCode != "482910" {
		t.Fatalf("expected extracted_code=482910, got %+v", whOut)
	}
}
