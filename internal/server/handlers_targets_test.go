package server

import (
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

func TestTargetsWorkspaceAndTaskHistoryContextAPI(t *testing.T) {
	ctx := context.Background()
	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mgr := engine.NewManager(engine.ManagerConfig{
		Store:      store,
		GraphStore: gs,
	})
	srv := NewWithManager(config.Config{}, store, gs, mgr)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Task 1 on www.acme.example + Task 2 on api.acme.example (same main_domain) + Task 3 on other.example.
	t1, err := mgr.CreateTask(ctx, engine.CreateTaskRequest{
		TargetURL:  "https://www.acme.example/",
		Company:    "智软科技",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	_, _, err = store.UpsertCentralFinding(ctx, db.CentralFinding{
		ID:           "find_hist_1",
		ProjectID:    "global",
		RunID:        t1.ID,
		TargetID:     t1.TargetID,
		MainDomain:   "acme.example",
		Host:         "www.acme.example",
		Path:         "/api/auth/register",
		VulnType:     "cwe-799:missing_captcha_or_verification",
		Status:       "open",
		Severity:     "high",
		Title:        "注册接口缺少人机验证",
		EntryPoint:   "POST /api/auth/register",
		AuthMethod:   "email",
		Summary:      "可直接脚本批量建号",
		SourceTaskID: t1.ID,
		LastTaskID:   t1.ID,
	})
	if err != nil {
		t.Fatalf("UpsertCentralFinding: %v", err)
	}

	t2, err := mgr.CreateTask(ctx, engine.CreateTaskRequest{
		TargetURL:  "https://api.acme.example/v1/signup",
		Company:    "智软科技",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}
	t3, err := mgr.CreateTask(ctx, engine.CreateTaskRequest{
		TargetURL:  "https://auth.other.example/",
		Company:    "Other",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t3: %v", err)
	}

	// 1. GET /api/v1/targets -> 2 targets (acme.example, other.example)
	resp, err := http.Get(ts.URL + "/api/v1/targets")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/targets failed: err=%v resp=%v", err, resp)
	}
	var listResp struct {
		Targets []apiTargetSummary `json:"targets"`
		Total   int                `json:"total"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listResp)
	_ = resp.Body.Close()
	if listResp.Total != 2 {
		t.Fatalf("expected 2 targets, got %d: %+v", listResp.Total, listResp.Targets)
	}

	// 2. GET /api/v1/targets/acme.example -> hosts include www & api, findings=1, tasks=2
	resp, err = http.Get(ts.URL + "/api/v1/targets/acme.example")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/targets/acme.example failed: err=%v resp=%v", err, resp)
	}
	var wsResp apiTargetWorkspaceResponse
	_ = json.NewDecoder(resp.Body).Decode(&wsResp)
	_ = resp.Body.Close()
	if wsResp.Target.MainDomain != "acme.example" || len(wsResp.Target.Hosts) != 2 || len(wsResp.Findings) != 1 || len(wsResp.Tasks) != 2 {
		t.Fatalf("unexpected workspace response: %+v", wsResp)
	}

	// 3. GET /api/v1/findings?target=acme.example&status=open&severity=high
	resp, err = http.Get(ts.URL + "/api/v1/findings?target=acme.example&status=open&severity=high")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/findings failed: err=%v resp=%v", err, resp)
	}
	var findList struct {
		Findings []db.CentralFinding `json:"findings"`
		Total    int                 `json:"total"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&findList)
	_ = resp.Body.Close()
	if findList.Total != 1 || findList.Findings[0].MainDomain != "acme.example" {
		t.Fatalf("unexpected findings list: %+v", findList)
	}

	// 4. GET /api/v1/tasks/{t2}/history-context -> sees t1's finding & planner_preview
	resp, err = http.Get(ts.URL + "/api/v1/tasks/" + t2.ID + "/history-context")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET t2 history-context failed: err=%v resp=%v", err, resp)
	}
	var histResp struct {
		TaskID         string                      `json:"task_id"`
		Context        engine.TargetHistoryContext `json:"context"`
		PlannerPreview string                      `json:"planner_preview"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&histResp)
	_ = resp.Body.Close()
	if !histResp.Context.HasHistory || histResp.Context.OpenFindingCount != 1 || !strings.Contains(histResp.PlannerPreview, "不是本次任务的实测结果") {
		t.Fatalf("unexpected t2 history context: %+v", histResp)
	}

	// 5. GET /api/v1/tasks/{t3}/history-context -> zero cross-site leak!
	resp, err = http.Get(ts.URL + "/api/v1/tasks/" + t3.ID + "/history-context")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET t3 history-context failed: err=%v resp=%v", err, resp)
	}
	var t3Hist struct {
		Context engine.TargetHistoryContext `json:"context"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&t3Hist)
	_ = resp.Body.Close()
	if t3Hist.Context.OpenFindingCount != 0 || t3Hist.Context.MainDomain != "other.example" {
		t.Fatalf("cross-site leak in t3 history context: %+v", t3Hist)
	}

	_ = agent.RolePlanner
}

func TestPatchFindingTriageAndAuditHistory(t *testing.T) {
	ctx := context.Background()
	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mgr := engine.NewManager(engine.ManagerConfig{
		Store:      store,
		GraphStore: gs,
	})
	srv := NewWithManager(config.Config{}, store, gs, mgr)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	t1, err := mgr.CreateTask(ctx, engine.CreateTaskRequest{
		TargetURL:  "https://www.acme.example/",
		Company:    "智软科技",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	t2, err := mgr.CreateTask(ctx, engine.CreateTaskRequest{
		TargetURL:  "https://api.acme.example/v1/register",
		Company:    "智软科技",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}

	_, _, err = store.UpsertCentralFinding(ctx, db.CentralFinding{
		ID:           "find_triage_1",
		ProjectID:    "global",
		RunID:        t1.ID,
		TargetID:     t1.TargetID,
		MainDomain:   "acme.example",
		Host:         "www.acme.example",
		Path:         "/api/auth/register",
		VulnType:     "cwe-799:missing_captcha_or_verification",
		Status:       "open",
		Severity:     "high",
		Title:        "注册接口缺少人机验证",
		EntryPoint:   "POST /api/auth/register",
		AuthMethod:   "email",
		SourceTaskID: t1.ID,
		LastTaskID:   t1.ID,
	})
	if err != nil {
		t.Fatalf("UpsertCentralFinding: %v", err)
	}

	beforeHist, _ := store.ListFindingStatusHistory(ctx, "find_triage_1")
	beforeCount := len(beforeHist)

	// 1. Valid PATCH updating status=duplicate, severity=medium, with operator="alice"
	req, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/v1/findings/find_triage_1",
		strings.NewReader(`{"status":"duplicate","severity":"medium","reason":"与历史任务重复","operator":"alice"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH finding failed: err=%v status=%v", err, resp)
	}
	var patchResp struct {
		OK           bool                          `json:"ok"`
		Finding      apiCentralFinding             `json:"finding"`
		HistoryEntry db.FindingStatusHistoryRecord `json:"history_entry"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&patchResp)
	_ = resp.Body.Close()

	if !patchResp.OK || patchResp.Finding.Status != "duplicate" || patchResp.Finding.Severity != "medium" {
		t.Fatalf("unexpected PATCH response: %+v", patchResp)
	}
	if patchResp.HistoryEntry.Operator != "alice" || patchResp.HistoryEntry.ToStatus != "duplicate" {
		t.Fatalf("unexpected history entry: %+v", patchResp.HistoryEntry)
	}
	afterHist, _ := store.ListFindingStatusHistory(ctx, "find_triage_1")
	if len(afterHist) != beforeCount+1 {
		t.Fatalf("expected finding_status_history +1 (before=%d after=%d)", beforeCount, len(afterHist))
	}

	// 2. Verify Target Workspace open_findings_count dropped to 0, duplicate_findings_count=1,
	// AND Task 2 historical baseline open_finding_count also dropped to 0!
	wsHTTP, err := http.Get(ts.URL + "/api/v1/targets/acme.example")
	if err != nil || wsHTTP.StatusCode != http.StatusOK {
		t.Fatalf("GET workspace failed: %v", err)
	}
	var wsResp apiTargetWorkspaceResponse
	_ = json.NewDecoder(wsHTTP.Body).Decode(&wsResp)
	_ = wsHTTP.Body.Close()
	if wsResp.Target.OpenFindingsCount != 0 || wsResp.Target.DuplicateFindingsCount != 1 {
		t.Fatalf("expected target open=0 duplicate=1 after triage, got open=%d dup=%d",
			wsResp.Target.OpenFindingsCount, wsResp.Target.DuplicateFindingsCount)
	}

	histHTTP, err := http.Get(ts.URL + "/api/v1/tasks/" + t2.ID + "/history-context")
	if err != nil || histHTTP.StatusCode != http.StatusOK {
		t.Fatalf("GET history-context failed: %v", err)
	}
	var histResp struct {
		Context engine.TargetHistoryContext `json:"context"`
	}
	_ = json.NewDecoder(histHTTP.Body).Decode(&histResp)
	_ = histHTTP.Body.Close()
	if histResp.Context.OpenFindingCount != 0 || histResp.Context.DuplicateCount != 1 {
		t.Fatalf("expected task history baseline open=0 duplicate=1 after triage, got open=%d dup=%d",
			histResp.Context.OpenFindingCount, histResp.Context.DuplicateCount)
	}

	// 3. Valid PATCH with empty operator -> 200 and audit history +1 again
	req2, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/v1/findings/find_triage_1",
		strings.NewReader(`{"status":"open","reason":"人工恢复"}`))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("PATCH finding with empty operator failed: err=%v status=%v", err, resp2)
	}
	_ = resp2.Body.Close()
	afterHist2, _ := store.ListFindingStatusHistory(ctx, "find_triage_1")
	if len(afterHist2) != beforeCount+2 {
		t.Fatalf("expected finding_status_history +2, got %d", len(afterHist2))
	}

	// 4. Invalid status -> 400
	reqBad, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/v1/findings/find_triage_1",
		strings.NewReader(`{"status":"bogus_status"}`))
	reqBad.Header.Set("Content-Type", "application/json")
	respBad, err := http.DefaultClient.Do(reqBad)
	if err != nil || respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid status, got err=%v resp=%v", err, respBad)
	}
	_ = respBad.Body.Close()
}
