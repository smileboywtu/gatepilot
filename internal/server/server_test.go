package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
)

func TestEndToEndDyedProbeAgainstTargetLab(t *testing.T) {
	store := db.NewMemStore()
	cfg := config.Config{
		Env:             "test",
		EnableTargetLab: true,
		DyeHMACSecret:   "test-hmac-secret",
	}
	srv := New(cfg, store)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	u, _ := url.Parse(ts.URL)

	// 1. Create an authorized project scoped strictly to the local Target Lab.
	projPayload := map[string]any{
		"id":            "proj_lab",
		"name":          "Target Lab Demo",
		"authorized":    true,
		"allowed_hosts": []string{u.Host},
		"allowed_paths": []string{"/lab/"},
		"max_qps":       100,
		"max_requests":  20,
	}
	b, _ := json.Marshal(projPayload)
	resp, err := http.Post(ts.URL+"/api/v1/projects", "application/json", bytes.NewReader(b))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project failed: %v %v", resp, err)
	}
	_ = resp.Body.Close()

	// 2. Probe strong Main App entry -> expect 403 from Target Lab (recorded).
	probeApp, _ := json.Marshal(map[string]any{
		"project_id": "proj_lab",
		"run_id":     "run_m1",
		"step_id":    "step_app",
		"method":     "POST",
		"url":        ts.URL + "/lab/api/v2/app/register",
		"body":       `{"account":"gp_test_app_1"}`,
	})
	resp, err = http.Post(ts.URL+"/api/v1/probe", "application/json", bytes.NewReader(probeApp))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("probe app failed: %v %v", resp, err)
	}
	var appOut map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&appOut)
	_ = resp.Body.Close()
	if int(appOut["status_code"].(float64)) != http.StatusForbidden {
		t.Fatalf("expected target app 403, got %v", appOut)
	}

	// 3. Probe weak H5 entry -> expect 201 from Target Lab with dyed shadow bonus.
	probeH5, _ := json.Marshal(map[string]any{
		"project_id": "proj_lab",
		"run_id":     "run_m1",
		"step_id":    "step_h5",
		"method":     "POST",
		"url":        ts.URL + "/lab/h5/register",
		"body":       `{"account":"gp_test_h5_1"}`,
	})
	resp, err = http.Post(ts.URL+"/api/v1/probe", "application/json", bytes.NewReader(probeH5))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("probe h5 failed: %v %v", resp, err)
	}
	var h5Out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&h5Out)
	_ = resp.Body.Close()
	if int(h5Out["status_code"].(float64)) != http.StatusCreated {
		t.Fatalf("expected target h5 201, got %v", h5Out)
	}

	// 4. Probe out-of-scope host -> Guardrails must block with 403.
	probeOut, _ := json.Marshal(map[string]any{
		"project_id": "proj_lab",
		"run_id":     "run_m1",
		"method":     "GET",
		"url":        "https://example.com/register",
	})
	resp, err = http.Post(ts.URL+"/api/v1/probe", "application/json", bytes.NewReader(probeOut))
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected out-of-scope probe blocked with 403, got %v %v", resp, err)
	}
	_ = resp.Body.Close()

	// 5. Verify traffic recorder captured all 3 attempts (2 dyed + 1 blocked).
	resp, err = http.Get(ts.URL + "/api/v1/traffic?run_id=run_m1")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("list traffic failed: %v %v", resp, err)
	}
	var trafficOut struct {
		Records []db.TrafficRecord `json:"records"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&trafficOut)
	_ = resp.Body.Close()
	if len(trafficOut.Records) != 3 {
		t.Fatalf("expected 3 traffic records, got %d", len(trafficOut.Records))
	}
}
