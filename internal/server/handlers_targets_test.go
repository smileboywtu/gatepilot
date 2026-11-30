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
