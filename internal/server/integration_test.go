package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/mail"
)

func TestFullEndToEndAPIIntegration(t *testing.T) {
	store := db.NewMemStore()
	cfg := config.Config{
		Env:             "test",
		Addr:            "127.0.0.1:8080",
		EnableTargetLab: true,
		DyeHMACSecret:   "integration-hmac-secret",
	}
	srv := New(cfg, store)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}

	// 0. Verify CORS preflight for local Vite dev server and auto-seeded Built-in Target Lab project.
	optReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/v1/projects", nil)
	optReq.Header.Set("Origin", "http://localhost:5173")
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil {
		t.Fatalf("OPTIONS request failed: %v", err)
	}
	_ = optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 for CORS preflight, got %d", optResp.StatusCode)
	}
	if got := optResp.Header.Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("expected CORS Allow-Origin http://localhost:5173, got %q", got)
	}

	listProjResp, err := http.Get(ts.URL + "/api/v1/projects")
	if err != nil || listProjResp.StatusCode != http.StatusOK {
		t.Fatalf("list projects failed: %v %v", listProjResp, err)
	}
	var seededList struct {
		Projects []db.Project `json:"projects"`
	}
	_ = json.NewDecoder(listProjResp.Body).Decode(&seededList)
	_ = listProjResp.Body.Close()
	foundSeed := false
	for _, p := range seededList.Projects {
		if p.ID == defaultTargetLabProjectID && p.Authorized {
			foundSeed = true
			break
		}
	}
	if !foundSeed {
		t.Fatalf("expected auto-seeded authorized Built-in Target Lab project %q, got %+v", defaultTargetLabProjectID, seededList.Projects)
	}

	// 1. Create a new authorized project scoped to the test server's Target Lab.
	createBody, _ := json.Marshal(map[string]any{
		"name":          "E2E Target Lab Project",
		"description":   "Full integration test project",
		"authorized":    true,
		"allowed_hosts": []string{u.Host},
		"allowed_paths": []string{"/lab/"},
		"max_qps":       500,
		"max_requests":  300,
	})
	resp, err := http.Post(ts.URL+"/api/v1/projects", "application/json", bytes.NewReader(createBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project failed: %v %v", resp, err)
	}
	var proj db.Project
	_ = json.NewDecoder(resp.Body).Decode(&proj)
	_ = resp.Body.Close()
	if proj.ID == "" {
		t.Fatal("expected created project to have non-empty ID")
	}

	// 2a. Import cURL command into the project.
	curlPayload, _ := json.Marshal(map[string]any{
		"format":  "curl",
		"content": `curl -X POST "` + ts.URL + `/lab/api/v2/app/register" -H "X-Device-ID: 11111111-2222-4333-8444-555555555555" -H "Content-Type: application/json" -d '{"account":"gp_test_1","captcha_token":"valid-captcha-1"}'`,
	})
	resp, err = http.Post(ts.URL+"/api/v1/projects/"+proj.ID+"/import", "application/json", bytes.NewReader(curlPayload))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("import curl failed: %v %v", resp, err)
	}
	var curlImportOut struct {
		ImportedEntries     int            `json:"imported_entries"`
		DiscoveredEndpoints []string       `json:"discovered_endpoints"`
		AssetGraph          graphLayerView `json:"asset_graph"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&curlImportOut)
	_ = resp.Body.Close()
	if curlImportOut.ImportedEntries != 1 || len(curlImportOut.AssetGraph.Nodes) == 0 {
		t.Fatalf("unexpected curl import result: %+v", curlImportOut)
	}

	// 2b. Import HAR JSON into the same project (should merge into Asset Graph).
	harJSON := `{
		"log": {
			"version": "1.2",
			"entries": [
				{
					"request": {
						"method": "POST",
						"url": "` + ts.URL + `/lab/h5/register",
						"headers": [{"name": "Content-Type", "value": "application/json"}],
						"postData": {"mimeType": "application/json", "text": "{\"account\":\"gp_test_h5\"}"}
					}
				},
				{
					"request": {
						"method": "POST",
						"url": "` + ts.URL + `/lab/api/v1/email/send-code",
						"headers": [{"name": "Content-Type", "value": "application/json"}],
						"postData": {"mimeType": "application/json", "text": "{\"email\":\"gp_test@lab.example.test\"}"}
					}
				}
			]
		}
	}`
	harPayload, _ := json.Marshal(map[string]any{
		"format":  "har",
		"content": harJSON,
	})
	resp, err = http.Post(ts.URL+"/api/v1/projects/"+proj.ID+"/import", "application/json", bytes.NewReader(harPayload))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("import har failed: %v %v", resp, err)
	}
	var harImportOut struct {
		ImportedEntries     int            `json:"imported_entries"`
		DiscoveredEndpoints []string       `json:"discovered_endpoints"`
		AssetGraph          graphLayerView `json:"asset_graph"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&harImportOut)
	_ = resp.Body.Close()
	if harImportOut.ImportedEntries != 2 {
		t.Fatalf("expected 2 endpoints from HAR, got %d", harImportOut.ImportedEntries)
	}

	// 3. Inspect GET /api/v1/projects/{id}/graph before running assessment.
	resp, err = http.Get(ts.URL + "/api/v1/projects/" + proj.ID + "/graph")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get project graph failed: %v %v", resp, err)
	}
	var graphsBefore projectGraphsResponse
	_ = json.NewDecoder(resp.Body).Decode(&graphsBefore)
	_ = resp.Body.Close()
	if len(graphsBefore.AssetGraph.Nodes) < 6 || len(graphsBefore.AssetGraph.Edges) < 4 {
		t.Fatalf("expected merged asset graph from cURL + HAR, got %d nodes / %d edges",
			len(graphsBefore.AssetGraph.Nodes), len(graphsBefore.AssetGraph.Edges))
	}

	// 4. Start full PB-01~PB-07 assessment run against built-in Target Lab.
	runReqBody, _ := json.Marshal(map[string]any{
		"project_id": proj.ID,
	})
	resp, err = http.Post(ts.URL+"/api/v1/runs", "application/json", bytes.NewReader(runReqBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("start run failed: status=%v err=%v body=%s", resp.StatusCode, err, string(raw))
	}
	var run1 apiRunReport
	_ = json.NewDecoder(resp.Body).Decode(&run1)
	_ = resp.Body.Close()
	if run1.RunID == "" || run1.ProjectID != proj.ID {
		t.Fatalf("unexpected run1 metadata: %+v", run1)
	}
	if len(run1.Results) == 0 || len(run1.Matrix) == 0 || len(run1.Findings) == 0 {
		t.Fatalf("expected non-empty results/matrix/findings, got results=%d matrix=%d findings=%d",
			len(run1.Results), len(run1.Matrix), len(run1.Findings))
	}
	if run1.WeakestLink == "" || run1.WeakestLink == "app_v2" {
		t.Fatalf("expected weakest link to identify a weak Target Lab entry, got %q", run1.WeakestLink)
	}
	if run1.RequestsUsed == 0 {
		t.Fatal("expected RequestsUsed > 0")
	}
	if run1.Summary == "" {
		t.Fatal("expected synthesized executive summary")
	}

	// 5. Inspect GET /api/v1/runs and GET /api/v1/runs/{id}.
	resp, err = http.Get(ts.URL + "/api/v1/runs?project_id=" + proj.ID)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("list runs failed: %v %v", resp, err)
	}
	var runsList struct {
		Runs []apiRunReport `json:"runs"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&runsList)
	_ = resp.Body.Close()
	if len(runsList.Runs) != 1 || runsList.Runs[0].RunID != run1.RunID {
		t.Fatalf("expected 1 run matching %s, got %+v", run1.RunID, runsList.Runs)
	}

	resp, err = http.Get(ts.URL + "/api/v1/runs/" + run1.RunID)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get run failed: %v %v", resp, err)
	}
	var inspectedRun apiRunReport
	_ = json.NewDecoder(resp.Body).Decode(&inspectedRun)
	_ = resp.Body.Close()
	if inspectedRun.RunID != run1.RunID || inspectedRun.Score != run1.Score {
		t.Fatalf("inspected run mismatch: got %+v, want run_id=%s score=%d", inspectedRun, run1.RunID, run1.Score)
	}

	// Verify exploration_graph is now populated in GET /api/v1/projects/{id}/graph.
	resp, err = http.Get(ts.URL + "/api/v1/projects/" + proj.ID + "/graph")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get project graph after run failed: %v %v", resp, err)
	}
	var graphsAfter projectGraphsResponse
	_ = json.NewDecoder(resp.Body).Decode(&graphsAfter)
	_ = resp.Body.Close()
	if len(graphsAfter.ExplorationGraph.Nodes) == 0 || len(graphsAfter.ExplorationGraph.Edges) == 0 {
		t.Fatalf("expected populated exploration_graph after run, got %+v", graphsAfter.ExplorationGraph)
	}

	// 6. Export Markdown and JSON reports.
	resp, err = http.Get(ts.URL + "/api/v1/runs/" + run1.RunID + "/report?format=markdown")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get markdown report failed: %v %v", resp, err)
	}
	mdBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Fatalf("expected text/markdown content-type, got %q", ct)
	}
	if !strings.Contains(string(mdBytes), "# GatePilot Assessment Report:") || !strings.Contains(string(mdBytes), run1.RunID) {
		t.Fatalf("unexpected markdown report content: %s", string(mdBytes))
	}

	resp, err = http.Get(ts.URL + "/api/v1/runs/" + run1.RunID + "/report?format=json")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get json report failed: %v %v", resp, err)
	}
	var jsonReport map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&jsonReport); err != nil {
		t.Fatalf("decode json report failed: %v", err)
	}
	_ = resp.Body.Close()
	if jsonReport["run_id"] != run1.RunID {
		t.Fatalf("expected json report run_id=%s, got %v", run1.RunID, jsonReport["run_id"])
	}

	// 7. Retest run via POST /api/v1/runs/{id}/retest.
	resp, err = http.Post(ts.URL+"/api/v1/runs/"+run1.RunID+"/retest", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("retest run failed: %v %v", resp, err)
	}
	var run2 apiRunReport
	_ = json.NewDecoder(resp.Body).Decode(&run2)
	_ = resp.Body.Close()
	if run2.RunID == "" || run2.RunID == run1.RunID {
		t.Fatalf("expected distinct retest run ID, got %q", run2.RunID)
	}
	if run2.Retest == nil || run2.Retest.PreviousRunID != run1.RunID {
		t.Fatalf("expected retest metadata referencing %s, got %+v", run1.RunID, run2.Retest)
	}

	// 8. Verify recorded dyed traffic via GET /api/v1/traffic.
	resp, err = http.Get(ts.URL + "/api/v1/traffic?run_id=" + run1.RunID + "&limit=100")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("list traffic failed: %v %v", resp, err)
	}
	var trafficOut struct {
		Records []db.TrafficRecord `json:"records"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&trafficOut)
	_ = resp.Body.Close()
	if len(trafficOut.Records) == 0 {
		t.Fatal("expected recorded traffic for run1")
	}
	for _, rec := range trafficOut.Records {
		if !rec.Dyed {
			t.Errorf("expected traffic record %s to be dyed", rec.ID)
		}
	}

	// 9. Test Mail Config (PUT/GET), connectivity test (POST /api/v1/mail/test), and webhook ingest (POST /api/v1/webhooks/mail).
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
	_ = resp.Body.Close()

	resp, err = http.Get(ts.URL + "/api/v1/mail/config")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET mail config failed: %v %v", resp, err)
	}
	var gotMailCfg mail.CloudflareConfig
	_ = json.NewDecoder(resp.Body).Decode(&gotMailCfg)
	_ = resp.Body.Close()
	if gotMailCfg.Domain != cfCfg.Domain || gotMailCfg.Mode != mail.ModePush || !gotMailCfg.Enabled {
		t.Fatalf("mail config mismatch: got %+v", gotMailCfg)
	}

	resp, err = http.Post(ts.URL+"/api/v1/mail/test", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST mail test failed: %v %v", resp, err)
	}
	var testRes mailTestResponse
	_ = json.NewDecoder(resp.Body).Decode(&testRes)
	_ = resp.Body.Close()
	if !testRes.OK || testRes.StatusCode != http.StatusOK {
		t.Fatalf("expected mail connectivity test OK, got %+v", testRes)
	}

	// Unauthorized webhook should be rejected with 401.
	webhookBody := `{"to":"gp_test_user@mail-lab.example.org","from":"noreply@example.org","subject":"Your verification code","text":"Your OTP code is 482910"}`
	resp, err = http.Post(ts.URL+"/api/v1/webhooks/mail", "application/json", strings.NewReader(webhookBody))
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthorized webhook, got %v %v", resp, err)
	}
	_ = resp.Body.Close()

	// Authorized webhook should ingest and extract OTP code 482910.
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
		t.Fatalf("expected webhook extracted_code=482910, got %+v", whOut)
	}
}
