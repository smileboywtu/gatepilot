package engine

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestTaskTimeoutGracefulWrapupAndBroadcasts(t *testing.T) {
	slowLLM := &wrapupMockLLM{
		dispatched: make(chan struct{}, 1),
		workerHit:  make(chan struct{}, 4),
	}
	mgr := NewManager(ManagerConfig{
		LLMClient: slowLLM,
	})

	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		Company:             "星云科技",
		TargetURL:           "https://auth.nebula.example.com/signup",
		TemplateIDs:         []string{"multi_entry_discovery"},
		Authorized:          true,
		WorkerConcurrency:   4,
		TimeoutMinutes:      10,
		TimeoutOverride:     140 * time.Millisecond,
		WrapupGraceOverride: 1 * time.Second,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if task.WorkerConcurrency != 4 || task.TimeoutMinutes != 10 || task.Company != "星云科技" {
		t.Fatalf("unexpected task config: concurrency=%d timeout=%d company=%q", task.WorkerConcurrency, task.TimeoutMinutes, task.Company)
	}

	evCh, unsub := mgr.SubscribeEvents(task.ID)
	defer unsub()

	var seenWrappingUp atomic.Bool
	var seenBroadcast atomic.Bool
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		for evt := range evCh {
			if evt.Type == EventBroadcast {
				seenBroadcast.Store(true)
			}
			if evt.Type == EventTaskStatus {
				if st, ok := evt.Data["status"].(TaskStatus); ok {
					if st == TaskStatusWrappingUp {
						seenWrappingUp.Store(true)
					}
					if st == TaskStatusCompleted {
						return
					}
				}
			}
		}
	}()

	if err := mgr.StartTask(context.Background(), task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for timeout graceful wrap-up to complete")
	}

	finalTask, err := mgr.GetTask(task.ID)
	if err != nil {
		t.Fatalf("GetTask failed: %v", err)
	}
	if finalTask.Status != TaskStatusCompleted {
		t.Fatalf("expected status completed after wrap-up, got %s", finalTask.Status)
	}
	if finalTask.TerminalReason != TerminalReasonTimeoutWrapup {
		t.Fatalf("expected terminal_reason=timeout_wrapup, got %q", finalTask.TerminalReason)
	}
	if finalTask.WrapupSummary == "" || !strings.Contains(finalTask.WrapupSummary, "优雅收尾") {
		t.Fatalf("expected Chinese wrapup_summary, got %q", finalTask.WrapupSummary)
	}
	if finalTask.DeadlineAt == nil || finalTask.FinishedAt == nil {
		t.Fatalf("expected non-nil deadline_at and finished_at")
	}
	if !seenWrappingUp.Load() {
		t.Fatal("expected TaskStatusWrappingUp SSE transition event")
	}
	if !seenBroadcast.Load() {
		t.Fatal("expected EventBroadcast SSE event")
	}

	// Verify broadcasts stored on task AND global board
	if len(finalTask.Broadcasts) < 3 {
		t.Fatalf("expected >=3 task broadcasts, got %d", len(finalTask.Broadcasts))
	}
	hasWrapupBroadcast := false
	for _, b := range finalTask.Broadcasts {
		if b.Category == "wrapup" && strings.Contains(b.Title, "超时") {
			hasWrapupBroadcast = true
		}
	}
	if !hasWrapupBroadcast {
		t.Fatalf("expected wrapup timeout broadcast in %+v", finalTask.Broadcasts)
	}
	if len(mgr.ListBroadcasts(30)) < 3 {
		t.Fatalf("expected global broadcasts populated, got %d", len(mgr.ListBroadcasts(30)))
	}

	// Verify 3-tier Asset Graph hierarchy seeded for Company -> Domain -> URL
	ag, err := mgr.GetGlobalAssetGraph(context.Background(), task.ProjectID)
	if err != nil {
		t.Fatalf("GetGlobalAssetGraph failed: %v", err)
	}
	hasCompany, hasDomain, hasURL := false, false, false
	for _, n := range ag.Nodes {
		switch n.NodeType {
		case graph.NodeTypeCompany:
			if n.Name == "星云科技" {
				hasCompany = true
			}
		case graph.NodeTypeDomain:
			if n.Name == "auth.nebula.example.com" {
				hasDomain = true
			}
		case graph.NodeTypeURL:
			if strings.Contains(n.Name, "/signup") {
				hasURL = true
			}
		}
	}
	if !hasCompany || !hasDomain || !hasURL {
		t.Fatalf("expected 3-tier company->domain->url nodes, got %+v", ag.Nodes)
	}
}

type wrapupMockLLM struct {
	mu         sync.Mutex
	dispatched chan struct{}
	workerHit  chan struct{}
	round      int
}

func (m *wrapupMockLLM) TestConnection(_ context.Context) error { return nil }

func (m *wrapupMockLLM) ChatWithTools(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	isPlanner := false
	for _, td := range req.Tools {
		if td.Name == "dispatch_intent" {
			isPlanner = true
			break
		}
	}

	if isPlanner {
		m.mu.Lock()
		m.round++
		r := m.round
		m.mu.Unlock()
		if r == 1 {
			select {
			case m.dispatched <- struct{}{}:
			default:
			}
			return agent.ChatResponse{
				Content: "派发并发探索意图",
				ToolCalls: []agent.ToolCall{
					{
						ID:   "disp_1",
						Name: "dispatch_intent",
						Arguments: mustJSONString(map[string]any{
							"title":       "深度探测注册接口",
							"instruction": "探测注册风控",
							"priority":    "high",
						}),
					},
				},
			}, nil
		}
		// Keep waiting until timeout triggers wrap-up
		select {
		case <-ctx.Done():
			return agent.ChatResponse{}, ctx.Err()
		case <-time.After(500 * time.Millisecond):
			return agent.ChatResponse{Content: "等待中"}, nil
		}
	}

	select {
	case m.workerHit <- struct{}{}:
	default:
	}
	// Simulate an in-flight worker step that finishes quickly during grace period
	select {
	case <-ctx.Done():
		return agent.ChatResponse{}, ctx.Err()
	case <-time.After(180 * time.Millisecond):
		return agent.ChatResponse{Content: "在途步骤已安全完成"}, nil
	}
}
