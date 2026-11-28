package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
)

func TestStartTaskFailsGracefullyWithoutLLM(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:   "https://example.com",
		TemplateIDs: []string{"multi_entry_discovery"},
		Authorized:  true,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	err = mgr.StartTask(context.Background(), task.ID)
	if !errors.Is(err, agent.ErrLLMNotConfigured) {
		t.Fatalf("expected ErrLLMNotConfigured, got %v", err)
	}
	if !strings.Contains(err.Error(), "请先在「LLM 配置」页面配置可用的模型 API Key") {
		t.Fatalf("unexpected error message: %q", err.Error())
	}

	got, err := mgr.GetTask(task.ID)
	if err != nil {
		t.Fatalf("GetTask failed: %v", err)
	}
	if got.Status != TaskStatusFailed {
		t.Fatalf("expected task status failed, got %s", got.Status)
	}
}

func TestEndToEndAutonomousExploration(t *testing.T) {
	var patched atomic.Bool
	var dyedCount atomic.Int32
	var signupCalls atomic.Int32

	// Dynamic target server with arbitrary non-hardcoded paths (/custom-signup/v9/create).
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(guardrails.DefaultDyeHeader) != "" {
			dyedCount.Add(1)
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<h1>Custom Portal</h1>
				<script src="/assets/signup-app.js"></script>
			</body></html>`))
		case "/assets/signup-app.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`
				export function registerUser(payload) {
					return fetch("/custom-signup/v9/create", {
						method: "POST",
						headers: {"Content-Type": "application/json", "X-Forwarded-For": "10.0.0.1"},
						body: JSON.stringify(payload)
					});
				}
			`))
		case "/custom-signup/v9/create":
			signupCalls.Add(1)
			if patched.Load() {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"rate_limited"}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"status":"created","user_id":"u_test"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer targetSrv.Close()

	mockLLM := &scriptedAutonomousLLM{targetURL: targetSrv.URL}
	memStore := db.NewMemStore()
	memGraph := graph.NewMemGraphStore()

	mgr := NewManager(ManagerConfig{
		LLMClient:     mockLLM,
		Store:         memStore,
		GraphStore:    memGraph,
		BaseTransport: targetSrv.Client().Transport,
	})

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		ProjectID:   "proj_e2e",
		TargetURL:   targetSrv.URL,
		TemplateIDs: []string{"multi_entry_discovery", "ip_ratelimit_spoof"},
		Authorized:  true,
		MaxRequests: 30,
		MaxQPS:      100,
		WorkerCount: 2,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	evCh, unsub := mgr.SubscribeEvents(task.ID)
	defer unsub()

	var evMu sync.Mutex
	seenEventTypes := make(map[string]int)
	doneCollecting := make(chan struct{})
	go func() {
		defer close(doneCollecting)
		for evt := range evCh {
			evMu.Lock()
			seenEventTypes[evt.Type]++
			evMu.Unlock()
			if evt.Type == EventTaskStatus {
				if st, ok := evt.Data["status"].(TaskStatus); ok && (st == TaskStatusCompleted || st == TaskStatusFailed || st == TaskStatusStopped) {
					return
				}
			}
		}
	}()

	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	select {
	case <-doneCollecting:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for autonomous exploration to complete")
	}

	// Verify final task state.
	finalTask, err := mgr.GetTask(task.ID)
	if err != nil {
		t.Fatalf("GetTask failed: %v", err)
	}
	if finalTask.Status != TaskStatusCompleted {
		t.Fatalf("expected task completed, got %s (err=%q)", finalTask.Status, finalTask.Error)
	}
	if finalTask.RequestsUsed < 4 {
		t.Fatalf("expected at least 4 guarded HTTP requests, got %d", finalTask.RequestsUsed)
	}
	if dyedCount.Load() < 4 {
		t.Fatalf("expected all requests to carry dye header, dyedCount=%d", dyedCount.Load())
	}
	if signupCalls.Load() < 3 {
		t.Fatalf("expected dynamic endpoint /custom-signup/v9/create to be probed >=3 times, got %d", signupCalls.Load())
	}

	// Verify Dual Graph (Assets + Exploration Nodes/Edges/Anchors).
	tg, err := mgr.GetTaskGraph(task.ID)
	if err != nil {
		t.Fatalf("GetTaskGraph failed: %v", err)
	}
	foundDynamicAsset := false
	for _, a := range tg.Assets.Nodes {
		if strings.Contains(a.Name, "/custom-signup/v9/create") {
			foundDynamicAsset = true
		}
	}
	if !foundDynamicAsset {
		t.Fatalf("expected dynamic endpoint /custom-signup/v9/create in Asset Graph, got %+v", tg.Assets.Nodes)
	}

	nodeCounts := map[string]int{}
	for _, n := range tg.Nodes {
		nodeCounts[n.NodeType]++
	}
	for _, nt := range []string{NodeTypeGoal, NodeTypeIntent, NodeTypeFact, NodeTypeFinding} {
		if nodeCounts[nt] == 0 {
			t.Fatalf("expected at least 1 %s node in exploration graph, counts=%v", nt, nodeCounts)
		}
	}
	if len(tg.Edges) == 0 || len(tg.Anchors) == 0 {
		t.Fatalf("expected non-empty edges (%d) and anchors (%d)", len(tg.Edges), len(tg.Anchors))
	}

	// Verify Global Asset Graph persistence.
	globalAssets, err := mgr.GetGlobalAssetGraph(context.Background(), "proj_e2e")
	if err != nil || len(globalAssets.Nodes) == 0 {
		t.Fatalf("expected global asset graph to persist discovered assets, got %+v err=%v", globalAssets, err)
	}

	// Verify recorded traffic in db.Store is dyed.
	traffic, err := mgr.ListTaskTraffic(context.Background(), task.ID, 50)
	if err != nil || len(traffic) < 4 {
		t.Fatalf("expected >=4 traffic records, got %d err=%v", len(traffic), err)
	}
	for _, tr := range traffic {
		if !tr.Dyed {
			t.Fatalf("expected traffic record %s to be dyed", tr.ID)
		}
	}

	// Verify SSE events emitted across the whole lifecycle.
	evMu.Lock()
	for _, wantEvt := range []string{
		EventTaskStatus,
		EventPlannerThink,
		EventIntentDispatched,
		EventWorkerToolCall,
		EventWorkerToolResult,
		EventGraphUpdated,
		EventFindingCreated,
	} {
		if seenEventTypes[wantEvt] == 0 {
			t.Errorf("expected SSE event type %q to be emitted, seen=%v", wantEvt, seenEventTypes)
		}
	}
	evMu.Unlock()

	// Verify Findings & RetestFinding after patching target server!
	findings, err := mgr.GetTaskFindings(task.ID)
	if err != nil || len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d err=%v", len(findings), err)
	}
	if findings[0].RetestStatus != graph.RetestStatusOpen || len(findings[0].EvidenceIDs) == 0 {
		t.Fatalf("unexpected finding: %+v", findings[0])
	}
	if finalTask.Score >= 100 {
		t.Fatalf("expected defense score to drop after finding, got %d", finalTask.Score)
	}

	// Flip target server to patched (429 Too Many Requests) and retest!
	patched.Store(true)
	retestRes, err := mgr.RetestFinding(context.Background(), task.ID, findings[0].ID)
	if err != nil {
		t.Fatalf("RetestFinding failed: %v", err)
	}
	if retestRes.NewStatus != graph.RetestStatusFixed {
		t.Fatalf("expected retest status fixed after patching, got %+v", retestRes)
	}
	updatedFindings, _ := mgr.GetTaskFindings(task.ID)
	if updatedFindings[0].RetestStatus != graph.RetestStatusFixed {
		t.Fatalf("expected stored finding status fixed, got %s", updatedFindings[0].RetestStatus)
	}
	updatedTask, _ := mgr.GetTask(task.ID)
	if updatedTask.Score != 100 {
		t.Fatalf("expected defense score to recover to 100 after fix, got %d", updatedTask.Score)
	}
}

func TestLifecyclePauseResumeStopAndHumanHint(t *testing.T) {
	// Blocking mock LLM that waits briefly so we can exercise Pause/Resume/HumanHint/Stop safely.
	slowLLM := &blockingMockLLM{started: make(chan struct{}, 1)}
	mgr := NewManager(ManagerConfig{LLMClient: slowLLM})

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:   "http://127.0.0.1:18080",
		TemplateIDs: []string{"multi_entry_discovery"},
		Authorized:  true,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	<-slowLLM.started

	if err := mgr.PauseTask(task.ID); err != nil {
		t.Fatalf("PauseTask failed: %v", err)
	}
	snap, _ := mgr.GetTask(task.ID)
	if snap.Status != TaskStatusPaused {
		t.Fatalf("expected paused, got %s", snap.Status)
	}

	hintNode, err := mgr.AddHumanHint(task.ID, "重点检查 /v2/signup 端点")
	if err != nil || hintNode.NodeType != NodeTypeHint {
		t.Fatalf("AddHumanHint failed: %+v err=%v", hintNode, err)
	}

	if err := mgr.ResumeTask(task.ID); err != nil {
		t.Fatalf("ResumeTask failed: %v", err)
	}
	snap, _ = mgr.GetTask(task.ID)
	if snap.Status != TaskStatusRunning {
		t.Fatalf("expected running after resume, got %s", snap.Status)
	}

	if err := mgr.StopTask(task.ID); err != nil {
		t.Fatalf("StopTask failed: %v", err)
	}
	snap, _ = mgr.GetTask(task.ID)
	if snap.Status != TaskStatusStopped {
		t.Fatalf("expected stopped, got %s", snap.Status)
	}

	all := mgr.ListTasks()
	if len(all) != 1 || all[0].ID != task.ID {
		t.Fatalf("ListTasks returned unexpected tasks: %+v", all)
	}
}

// --- Mock LLMs for deterministic testing ---

type scriptedAutonomousLLM struct {
	targetURL string

	mu           sync.Mutex
	plannerRound int
	workerTurn   int
	discoveredEP string
	assetID      string
	trafficIDs   []string
}

func (m *scriptedAutonomousLLM) TestConnection(_ context.Context) error { return nil }

func (m *scriptedAutonomousLLM) ChatWithTools(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	isPlanner := false
	for _, td := range req.Tools {
		if td.Name == "dispatch_intent" {
			isPlanner = true
			break
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if isPlanner {
		m.plannerRound++
		if m.plannerRound == 1 {
			return agent.ChatResponse{
				Content: "第一轮规划：先测绘注册入口并验证动态发现的接口是否存在 IP 频控缺陷。",
				ToolCalls: []agent.ToolCall{
					{
						ID:   "p_todo_1",
						Name: "update_todo_list",
						Arguments: mustJSONString(map[string]any{
							"items": []map[string]any{
								{"id": "todo_1", "title": "动态测绘注册入口与频控检测", "status": "in_progress", "priority": "high"},
							},
						}),
					},
					{
						ID:   "p_disp_1",
						Name: "dispatch_intent",
						Arguments: mustJSONString(map[string]any{
							"goal_id":     "goal_1_multi_entry_discovery",
							"todo_id":     "todo_1",
							"title":       "抓取页面与 JS 动态发现注册端点并探测频控",
							"instruction": "使用 fetch_page_and_js 发现真实注册 API，然后用 http_probe 连续发送 3 次请求验证是否存在频控缺陷。",
							"target_hint": m.targetURL,
							"priority":    "high",
						}),
					},
				},
			}, nil
		}

		// Round 2+: if finding is present in digest, mark all goals proven and finish!
		userDigest := req.Messages[len(req.Messages)-1].Content
		if strings.Contains(userDigest, "(finding)") {
			return agent.ChatResponse{
				Content: "已收到确凿漏洞证据，标记全部目标验证完成并结束探索。",
				ToolCalls: []agent.ToolCall{
					{
						ID:   "p_prove_1",
						Name: "mark_goal_proven",
						Arguments: mustJSONString(map[string]any{
							"goal_id": "goal_1_multi_entry_discovery",
							"summary": "已动态测绘到注册端点 " + m.discoveredEP,
						}),
					},
					{
						ID:   "p_prove_2",
						Name: "mark_goal_proven",
						Arguments: mustJSONString(map[string]any{
							"goal_id": "goal_2_ip_ratelimit_spoof",
							"summary": "已验证注册端点缺失 IP 频控保护",
						}),
					},
					{
						ID:   "p_finish",
						Name: "finish_exploration",
						Arguments: mustJSONString(map[string]any{
							"summary": "全部目标已验证完成",
						}),
					},
				},
			}, nil
		}
		return agent.ChatResponse{Content: "等待 Worker 完成探测"}, nil
	}

	// Worker multi-turn loop.
	m.workerTurn++
	switch m.workerTurn {
	case 1:
		return agent.ChatResponse{
			Content: "先抓取目标首页与 JS 脚本以动态发现注册接口",
			ToolCalls: []agent.ToolCall{
				{
					ID:        "w_1",
					Name:      "fetch_page_and_js",
					Arguments: mustJSONString(map[string]any{"url": m.targetURL}),
				},
			},
		}, nil
	case 2:
		// Parse dynamically discovered endpoint from fetch_page_and_js tool output!
		lastMsg := req.Messages[len(req.Messages)-1]
		var fetchRes struct {
			DiscoveredEndpoints []string `json:"discovered_endpoints"`
		}
		_ = json.Unmarshal([]byte(lastMsg.Content), &fetchRes)
		for _, ep := range fetchRes.DiscoveredEndpoints {
			if strings.Contains(ep, "create") || strings.Contains(ep, "signup") {
				m.discoveredEP = ep
				break
			}
		}
		return agent.ChatResponse{
			Content: "已动态发现接口 " + m.discoveredEP + "，写入资产图谱并发起频控探测",
			ToolCalls: []agent.ToolCall{
				{
					ID:   "w_2a",
					Name: "record_asset",
					Arguments: mustJSONString(map[string]any{
						"node_type": "endpoint",
						"name":      m.discoveredEP,
						"metadata":  map[string]any{"method": "POST"},
					}),
				},
				{
					ID:   "w_2b",
					Name: "http_probe",
					Arguments: mustJSONString(map[string]any{
						"method":  "POST",
						"url":     m.targetURL + m.discoveredEP,
						"headers": map[string]string{"X-Forwarded-For": "203.0.113.10"},
						"body":    `{"email":"gp_test_1@example.com"}`,
						"repeat":  3,
					}),
				},
			},
		}, nil
	case 3:
		// Extract asset_id and traffic_ids from prior tool responses.
		for _, msg := range req.Messages {
			if msg.Role != "tool" {
				continue
			}
			if msg.Name == "record_asset" {
				var aRes struct {
					AssetID string `json:"asset_id"`
				}
				_ = json.Unmarshal([]byte(msg.Content), &aRes)
				if aRes.AssetID != "" {
					m.assetID = aRes.AssetID
				}
			}
			if msg.Name == "http_probe" {
				var pRes struct {
					Attempts []struct {
						TrafficID string `json:"traffic_id"`
					} `json:"attempts"`
				}
				_ = json.Unmarshal([]byte(msg.Content), &pRes)
				for _, att := range pRes.Attempts {
					if att.TrafficID != "" {
						m.trafficIDs = append(m.trafficIDs, att.TrafficID)
					}
				}
			}
		}
		firstTraffic := ""
		if len(m.trafficIDs) > 0 {
			firstTraffic = m.trafficIDs[0]
		}
		return agent.ChatResponse{
			Content: "连续 3 次注册均返回 201，记录事实与高危缺陷",
			ToolCalls: []agent.ToolCall{
				{
					ID:   "w_3a",
					Name: "record_fact",
					Arguments: mustJSONString(map[string]any{
						"asset_id":   m.assetID,
						"traffic_id": firstTraffic,
						"summary":    "动态发现的注册接口连续 3 次提交均返回 201 Created，未触发限流",
						"confidence": "high",
					}),
				},
				{
					ID:   "w_3b",
					Name: "record_finding",
					Arguments: mustJSONString(map[string]any{
						"asset_id":     m.assetID,
						"severity":     "high",
						"title":        "注册接口缺失 IP 频控保护",
						"entry_point":  m.discoveredEP,
						"auth_method":  "email",
						"summary":      "对动态发现的 " + m.discoveredEP + " 连续 3 次注册请求均返回 201，未触发限流或人机验证。",
						"remediation":  "在网关与业务层增加基于可信客户端 IP 的令牌桶频控，忽略未受信任代理传入的 X-Forwarded-For。",
						"evidence_ids": m.trafficIDs,
					}),
				},
			},
		}, nil
	default:
		return agent.ChatResponse{Content: "已完成本次意图探测并提交全部证据。"}, nil
	}
}

type blockingMockLLM struct {
	started chan struct{}
	once    sync.Once
}

func (b *blockingMockLLM) TestConnection(_ context.Context) error { return nil }

func (b *blockingMockLLM) ChatWithTools(ctx context.Context, _ agent.ChatRequest) (agent.ChatResponse, error) {
	b.once.Do(func() { b.started <- struct{}{} })
	select {
	case <-ctx.Done():
		return agent.ChatResponse{}, ctx.Err()
	case <-time.After(150 * time.Millisecond):
		return agent.ChatResponse{Content: "等待中"}, nil
	}
}
