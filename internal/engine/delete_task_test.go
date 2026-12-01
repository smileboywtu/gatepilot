package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestDeleteTaskPreserveVsDeleteConversations(t *testing.T) {
	store := db.NewMemStore()
	gStore := graph.NewMemGraphStore()
	mgr := NewManager(ManagerConfig{
		Store:      store,
		GraphStore: gStore,
	})
	defer mgr.Close()

	ctx := context.Background()

	// Task 1: delete with DeleteConversations=false -> conversations detached and preserved.
	t1, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://alpha.example.com/login",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	if _, err := mgr.ChatWithMainAgent(ctx, t1.ID, "请汇报当前目标"); err != nil {
		t.Fatalf("ChatWithMainAgent t1: %v", err)
	}

	preview1, err := mgr.PreviewTaskDelete(ctx, t1.ID)
	if err != nil {
		t.Fatalf("PreviewTaskDelete t1: %v", err)
	}
	if preview1.ConversationsCount < 2 {
		t.Fatalf("expected >= 2 conversation messages in preview, got %d", preview1.ConversationsCount)
	}

	res1, err := mgr.DeleteTask(ctx, t1.ID, DeleteTaskOptions{DeleteConversations: false})
	if err != nil {
		t.Fatalf("DeleteTask t1: %v", err)
	}
	if res1.AlreadyDeleted {
		t.Fatalf("expected AlreadyDeleted=false for t1")
	}
	if res1.Counts.ConversationsDeleted != 0 || res1.Counts.ConversationsDetached < 2 {
		t.Fatalf("expected conversations detached >= 2, deleted=0; got deleted=%d detached=%d",
			res1.Counts.ConversationsDeleted, res1.Counts.ConversationsDetached)
	}
	if _, err := mgr.GetTask(t1.ID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("expected t1 removed from memory, got err=%v", err)
	}

	detachedMsgs, err := mgr.ListConversations(ctx, db.ConversationQuery{
		SourceTaskID: t1.ID,
		DetachedOnly: true,
	})
	if err != nil {
		t.Fatalf("ListConversations detached: %v", err)
	}
	if len(detachedMsgs) < 2 {
		t.Fatalf("expected >= 2 detached messages for t1, got %d", len(detachedMsgs))
	}
	for _, m := range detachedMsgs {
		if m.TaskID != "" || m.DetachedAt == nil || m.SourceTaskID != t1.ID {
			t.Fatalf("unexpected detached message metadata: %+v", m)
		}
	}

	// Task 2: delete with DeleteConversations=true -> conversations permanently removed.
	t2, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://beta.example.com/register",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}
	if _, err := mgr.ChatWithMainAgent(ctx, t2.ID, "测试对话删除"); err != nil {
		t.Fatalf("ChatWithMainAgent t2: %v", err)
	}
	res2, err := mgr.DeleteTask(ctx, t2.ID, DeleteTaskOptions{DeleteConversations: true})
	if err != nil {
		t.Fatalf("DeleteTask t2: %v", err)
	}
	if res2.Counts.ConversationsDeleted < 2 || res2.Counts.ConversationsDetached != 0 {
		t.Fatalf("expected conversations deleted >= 2; got deleted=%d detached=%d",
			res2.Counts.ConversationsDeleted, res2.Counts.ConversationsDetached)
	}
	rem2, err := mgr.ListConversations(ctx, db.ConversationQuery{SourceTaskID: t2.ID})
	if err != nil {
		t.Fatalf("ListConversations t2: %v", err)
	}
	if len(rem2) != 0 {
		t.Fatalf("expected 0 remaining conversations for t2, got %d", len(rem2))
	}
}

func TestDeleteTaskRunningBlockedForceAndObserversClosed(t *testing.T) {
	store := db.NewMemStore()
	mgr := NewManager(ManagerConfig{
		Store:                  store,
		TaskDeleteDrainTimeout: 2 * time.Second,
	})
	defer mgr.Close()

	ctx := context.Background()
	tk, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://active.example.com/auth",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	runner, err := mgr.getRunner(tk.ID)
	if err != nil {
		t.Fatalf("getRunner: %v", err)
	}
	// Simulate an active running task with an attached SSE subscriber, WS observer, and cached keyframe.
	runCtx, cancelRun := context.WithCancel(context.Background())
	runner.mu.Lock()
	runner.task.Status = TaskStatusRunning
	runner.plannerCancel = cancelRun
	runner.mu.Unlock()
	runner.wg.Add(1)
	go func() {
		defer runner.wg.Done()
		<-runCtx.Done()
	}()

	sseCh, sseUnsub := mgr.SubscribeEvents(tk.ID)
	defer sseUnsub()

	kfID := mgr.BrowserManager().PublishSyntheticFrame(tk.ID, "sess-1", tk.TargetURL, "Login", "desktop", "navigate", "test", 640, 480, []byte{0xff, 0xd8, 0xff, 0xd9}, true)
	if kfID == "" {
		t.Fatalf("expected non-empty synthetic keyframe id")
	}
	obs, _, err := mgr.BrowserManager().SubscribeLive(tk.ID, "sess-1")
	if err != nil {
		t.Fatalf("SubscribeLive: %v", err)
	}
	defer obs.Close()

	// Preview must indicate active status, requires_force=true, and live observer counts.
	prev, err := mgr.PreviewTaskDelete(ctx, tk.ID)
	if err != nil {
		t.Fatalf("PreviewTaskDelete: %v", err)
	}
	if !prev.IsActive || !prev.RequiresForce || prev.ActiveWSObservers != 1 || prev.ActiveSSESubscribers != 1 || prev.CachedKeyframes != 1 {
		t.Fatalf("unexpected active preview: %+v", prev)
	}

	// Default DeleteTask (Force=false) must be blocked with ErrTaskRunning.
	if _, err := mgr.DeleteTask(ctx, tk.ID, DeleteTaskOptions{}); !errors.Is(err, ErrTaskRunning) {
		t.Fatalf("expected ErrTaskRunning without Force, got %v", err)
	}

	// Force=true stops running task, closes SSE and WS observers, and clears keyframes.
	res, err := mgr.DeleteTask(ctx, tk.ID, DeleteTaskOptions{Force: true})
	if err != nil {
		t.Fatalf("DeleteTask(Force=true): %v", err)
	}
	if res.Counts.WSObserversClosed != 1 || res.Counts.SSESubscribersClosed != 1 || res.Counts.KeyframesCleared != 1 {
		t.Fatalf("expected closed observers/keyframes, got %+v", res.Counts)
	}

	select {
	case _, open := <-sseCh:
		if open {
			t.Fatalf("expected SSE channel closed on task deletion")
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for SSE channel closure")
	}

	select {
	case <-obs.Done():
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for WS observer closure")
	}

	if _, _, ok := mgr.BrowserManager().GetLiveKeyframe(tk.ID, kfID); ok {
		t.Fatalf("expected keyframe purged on task deletion")
	}
}

func TestDeleteTaskDrainTimeoutRollback(t *testing.T) {
	store := db.NewMemStore()
	mgr := NewManager(ManagerConfig{
		Store:                  store,
		TaskDeleteDrainTimeout: 120 * time.Millisecond,
	})
	defer mgr.Close()

	ctx := context.Background()
	tk, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://drain.example.com/signup",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	runner, _ := mgr.getRunner(tk.ID)
	runner.mu.Lock()
	runner.task.Status = TaskStatusRunning
	runner.mu.Unlock()

	// Hold an in-flight operation longer than the drain timeout.
	release, err := mgr.beginTaskOp(tk.ID)
	if err != nil {
		t.Fatalf("beginTaskOp: %v", err)
	}

	if _, err := mgr.DeleteTask(ctx, tk.ID, DeleteTaskOptions{Force: true}); !errors.Is(err, ErrTaskDeleteDrainTimeout) {
		release()
		t.Fatalf("expected ErrTaskDeleteDrainTimeout, got %v", err)
	}

	// Barrier must be released and task rolled back safely to paused.
	if mgr.IsTaskDeleting(tk.ID) {
		release()
		t.Fatalf("expected deleting barrier cleared after drain timeout")
	}
	snap, err := mgr.GetTask(tk.ID)
	if err != nil {
		release()
		t.Fatalf("expected task preserved after drain timeout, got %v", err)
	}
	if snap.Status != TaskStatusPaused {
		release()
		t.Fatalf("expected task rolled back to paused, got %s", snap.Status)
	}

	// Release the stuck op and verify retry succeeds.
	release()
	res, err := mgr.DeleteTask(ctx, tk.ID, DeleteTaskOptions{Force: true})
	if err != nil {
		t.Fatalf("retry DeleteTask after release: %v", err)
	}
	if res.AlreadyDeleted || res.Deleted != tk.ID {
		t.Fatalf("unexpected retry result: %+v", res)
	}
}

func TestDeleteTaskScopedLayersSharedAssetsAndLLMUsagePreserved(t *testing.T) {
	dataDir := t.TempDir()
	store := db.NewMemStore()
	gStore := graph.NewMemGraphStore()
	mgr := NewManager(ManagerConfig{
		Store:      store,
		GraphStore: gStore,
		DataDir:    dataDir,
	})

	ctx := context.Background()

	// Seed global LLM usage before task deletion.
	mgr.LLMPool().RestoreUsage(agent.LLMUsageSnapshot{
		Total: agent.UsageSummary{
			Requests:         7,
			PromptTokens:     1200,
			CompletionTokens: 450,
			TotalTokens:      1650,
		},
	})

	t1, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://shared.example.com/login",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	t2, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://shared.example.com/register",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}

	// Seed shared and exclusive assets.
	_ = gStore.UpsertAssetNode(ctx, graph.AssetNode{ID: "asset_exclusive", ProjectID: "global", NodeType: graph.NodeTypeURL, Name: "https://shared.example.com/login"})
	_ = gStore.UpsertAssetNode(ctx, graph.AssetNode{ID: "asset_shared", ProjectID: "global", NodeType: graph.NodeTypeURL, Name: "https://shared.example.com/common"})
	_, _ = store.UpsertTaskAsset(ctx, db.TaskAssetRecord{TaskID: t1.ID, AssetID: "asset_exclusive", TargetID: t1.TargetID, Tested: true})
	_, _ = store.UpsertTaskAsset(ctx, db.TaskAssetRecord{TaskID: t1.ID, AssetID: "asset_shared", TargetID: t1.TargetID, Tested: true})
	_, _ = store.UpsertTaskAsset(ctx, db.TaskAssetRecord{TaskID: t2.ID, AssetID: "asset_shared", TargetID: t2.TargetID, Tested: true})

	// Seed traffic, traces, and findings for t1.
	_ = store.SaveTraffic(ctx, db.TrafficRecord{ID: "tf_1", RunID: t1.ID, Method: "POST", URL: t1.TargetURL})
	_ = store.AppendWorkerTrace(ctx, db.WorkerTraceRecord{TaskID: t1.ID, IntentID: "i1", StepID: "s1", Summary: "probe"})
	_ = store.AppendAgentTrace(ctx, db.AgentTraceRecord{TaskID: t1.ID, ActorRole: "planner", RunRef: "r1", StepID: "s1", Summary: "plan"})
	_, _, _ = store.UpsertCentralFinding(ctx, db.CentralFinding{
		ID:           "f_t1",
		ProjectID:    "global",
		RunID:        t1.ID,
		TargetID:     t1.TargetID,
		MainDomain:   t1.MainDomain,
		Host:         "shared.example.com",
		Path:         "/login",
		VulnType:     "rate_limit_missing",
		Severity:     "high",
		Title:        "Missing rate limit",
		SourceTaskID: t1.ID,
		LastTaskID:   t1.ID,
	})

	// Delete t1 with DeleteAssets=true, DeleteTraffic=true, DeleteTraces=true, DeleteFindings=false (preserve finding!).
	res1, err := mgr.DeleteTask(ctx, t1.ID, DeleteTaskOptions{
		DeleteTraces:      true,
		DeleteTraffic:     true,
		DeleteFindings:    false,
		DeleteAssets:      true,
		PruneOrphanTarget: true,
	})
	if err != nil {
		t.Fatalf("DeleteTask t1: %v", err)
	}
	if res1.Counts.TracesDeleted != 2 || res1.Counts.TrafficDeleted != 1 {
		t.Fatalf("unexpected traces/traffic counts: %+v", res1.Counts)
	}
	if res1.Counts.FindingsDeleted != 0 || res1.Counts.FindingsDetached != 1 {
		t.Fatalf("expected finding detached not deleted: %+v", res1.Counts)
	}
	if res1.Counts.AssetsDeleted < 1 || res1.Counts.AssetsDetached < 1 {
		t.Fatalf("expected >=1 exclusive asset deleted + >=1 shared asset detached, got %+v", res1.Counts)
	}
	if res1.Counts.TargetsPruned != 0 {
		t.Fatalf("expected target kept because t2 and finding still exist, got pruned=%d", res1.Counts.TargetsPruned)
	}

	// Verify asset_exclusive is deleted while asset_shared remains in GraphStore.
	ag, _ := gStore.GetAssetGraph(ctx, "global")
	hasShared := false
	for _, n := range ag.Nodes {
		if n.ID == "asset_exclusive" {
			t.Fatalf("expected asset_exclusive deleted, but still present")
		}
		if n.ID == "asset_shared" {
			hasShared = true
		}
	}
	if !hasShared {
		t.Fatalf("expected asset_shared preserved, got %+v", ag.Nodes)
	}
	// Verify finding survived with detached run_id.
	fSaved, err := store.GetCentralFindingByID(ctx, "f_t1")
	if err != nil || fSaved.RunID != "" {
		t.Fatalf("expected finding preserved with empty run_id, got f=%+v err=%v", fSaved, err)
	}

	// Idempotent second delete on t1.
	res1Again, err := mgr.DeleteTask(ctx, t1.ID, DeleteTaskOptions{})
	if err != nil || !res1Again.AlreadyDeleted {
		t.Fatalf("expected idempotent AlreadyDeleted=true, got res=%+v err=%v", res1Again, err)
	}

	// Delete t2 as well so ALL tasks are gone, then restart Manager from DataDir and verify LLM usage persists.
	if _, err := mgr.DeleteTask(ctx, t2.ID, DeleteTaskOptions{DeleteAssets: true}); err != nil {
		t.Fatalf("DeleteTask t2: %v", err)
	}
	audits, err := mgr.ListTaskDeleteAudits(ctx, "", 10)
	if err != nil || len(audits) < 2 {
		t.Fatalf("expected >= 2 audit records, got len=%d err=%v", len(audits), err)
	}
	mgr.Close()

	mgr2 := NewManager(ManagerConfig{
		Store:      store,
		GraphStore: gStore,
		DataDir:    dataDir,
	})
	defer mgr2.Close()

	if len(mgr2.ListTasks()) != 0 {
		t.Fatalf("expected 0 tasks after restart, got %d", len(mgr2.ListTasks()))
	}
	usage := mgr2.LLMPool().GetUsage()
	if usage.Total.TotalTokens != 1650 || usage.Total.Requests != 7 {
		t.Fatalf("expected global LLM usage preserved across delete+restart, got %+v", usage.Total)
	}
}

func TestBatchTaskDeleteAndPreview(t *testing.T) {
	store := db.NewMemStore()
	mgr := NewManager(ManagerConfig{Store: store})
	defer mgr.Close()

	ctx := context.Background()
	tIdle, err := mgr.CreateTask(ctx, CreateTaskRequest{TargetURL: "https://one.example.com", Authorized: true})
	if err != nil {
		t.Fatalf("CreateTask tIdle: %v", err)
	}
	tRunning, err := mgr.CreateTask(ctx, CreateTaskRequest{TargetURL: "https://two.example.com", Authorized: true})
	if err != nil {
		t.Fatalf("CreateTask tRunning: %v", err)
	}
	runner, _ := mgr.getRunner(tRunning.ID)
	runner.mu.Lock()
	runner.task.Status = TaskStatusRunning
	runner.mu.Unlock()

	prev, err := mgr.PreviewBatchTaskDelete(ctx, []string{tIdle.ID, tRunning.ID, "task_missing"})
	if err != nil {
		t.Fatalf("PreviewBatchTaskDelete: %v", err)
	}
	if prev.Summary.TotalTasks != 2 || prev.Summary.ActiveTasks != 1 || !prev.Summary.RequiresForce || len(prev.MissingIDs) != 1 {
		t.Fatalf("unexpected batch preview: %+v", prev)
	}

	// Batch delete without force: tIdle succeeds, tRunning fails with TASK_RUNNING.
	res, err := mgr.DeleteTasksBatch(ctx, []string{tIdle.ID, tRunning.ID}, DeleteTaskOptions{Force: false})
	if err != nil {
		t.Fatalf("DeleteTasksBatch: %v", err)
	}
	if res.Succeeded != 1 || res.Failed != 1 {
		t.Fatalf("expected 1 succeeded + 1 failed, got %+v", res)
	}
	if res.Items[1].Code != "TASK_RUNNING" {
		t.Fatalf("expected TASK_RUNNING code for running task, got %+v", res.Items[1])
	}
}
