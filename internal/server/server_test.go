package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
)

func TestTemplatesCORSAndHealth(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")
	lanOrigin := "http://192.168.1.50:5173"
	srv := New(config.Config{
		Env:            "test",
		AllowedOrigins: []string{lanOrigin},
	}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. CORS preflight for explicitly allowlisted LAN Vite dev server
	optReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/v1/templates", nil)
	optReq.Header.Set("Origin", lanOrigin)
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil {
		t.Fatalf("OPTIONS failed: %v", err)
	}
	_ = optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", optResp.StatusCode)
	}
	if got := optResp.Header.Get("Access-Control-Allow-Origin"); got != lanOrigin {
		t.Fatalf("expected CORS origin %q, got %q", lanOrigin, got)
	}

	// 1b. Disallowed cross-origin preflight must return 403 without ACAO header
	badOptReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/v1/templates", nil)
	badOptReq.Header.Set("Origin", "https://evil.example")
	badOptResp, err := http.DefaultClient.Do(badOptReq)
	if err != nil {
		t.Fatalf("disallowed OPTIONS failed: %v", err)
	}
	_ = badOptResp.Body.Close()
	if badOptResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed Origin preflight, got %d", badOptResp.StatusCode)
	}
	if got := badOptResp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected empty ACAO for disallowed Origin, got %q", got)
	}

	// 1c. Disallowed Origin on GET must not receive ACAO or ACAC headers
	badGetReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/templates", nil)
	badGetReq.Header.Set("Origin", "https://evil.example")
	badGetResp, err := http.DefaultClient.Do(badGetReq)
	if err != nil {
		t.Fatalf("disallowed GET failed: %v", err)
	}
	_ = badGetResp.Body.Close()
	if got := badGetResp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected empty ACAO on GET for disallowed Origin, got %q", got)
	}
	if got := badGetResp.Header.Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("expected empty ACAC on GET for disallowed Origin, got %q", got)
	}

	// 2. Health endpoint reflects status and llm_configured (and /lab is not mounted)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz failed: %v %v", resp, err)
	}
	var health map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&health)
	_ = resp.Body.Close()
	if health["status"] != "ok" || health["llm_configured"] != false {
		t.Fatalf("unexpected health payload: %+v", health)
	}
	if _, hasLab := health["target_lab_enabled"]; hasLab {
		t.Fatalf("expected target_lab_enabled removed from health payload: %+v", health)
	}
	labResp, err := http.Get(ts.URL + "/lab/info")
	if err != nil {
		t.Fatalf("GET /lab/info request error: %v", err)
	}
	_ = labResp.Body.Close()
	if labResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for removed /lab/info, got %d", labResp.StatusCode)
	}

	// 3. GET /api/v1/templates returns built-in templates and presets
	resp, err = http.Get(ts.URL + "/api/v1/templates")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get templates failed: %v %v", resp, err)
	}
	var tplResp struct {
		Templates []agent.TestTemplate   `json:"templates"`
		Presets   []agent.TemplatePreset `json:"presets"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&tplResp)
	_ = resp.Body.Close()
	if len(tplResp.Templates) != 9 {
		t.Fatalf("expected 9 templates, got %d", len(tplResp.Templates))
	}
	if len(tplResp.Presets) != 4 {
		t.Fatalf("expected 4 presets, got %d", len(tplResp.Presets))
	}
}

func TestLLMConfigMaskingPreservationAndTestConnection(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test-secret-1234567890" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"pong"}}]}`))
	}))
	defer mockLLM.Close()

	srv := New(config.Config{Env: "test"}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Auto-start task without LLM configured must fail with clear Chinese error
	createBody, _ := json.Marshal(map[string]any{
		"name":         "未配置 LLM 测试",
		"target_url":   "https://auth.example.com/register",
		"template_ids": []string{"multi_entry_discovery"},
		"auto_start":   true,
	})
	resp, err := http.Post(ts.URL+"/api/v1/tasks", "application/json", bytes.NewReader(createBody))
	if err != nil {
		t.Fatalf("post task failed: %v", err)
	}
	rawErr, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when auto_start without LLM key, got %d: %s", resp.StatusCode, string(rawErr))
	}
	if !strings.Contains(string(rawErr), "LLM 配置") {
		t.Fatalf("expected clear Chinese LLM config error, got: %s", string(rawErr))
	}

	// 2. PUT /api/v1/llm/config sets key and returns masked_key without leaking raw api_key
	putBody, _ := json.Marshal(map[string]any{
		"provider":   "openai",
		"base_url":   mockLLM.URL,
		"api_key":    "sk-test-secret-1234567890",
		"model":      "gpt-4o-mini",
		"max_tokens": 2048,
	})
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/llm/config", bytes.NewReader(putBody))
	putReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(putReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT llm config failed: %v %v", resp, err)
	}
	rawCfg, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawCfg), "sk-test-secret-1234567890") {
		t.Fatalf("raw api_key leaked in PUT response: %s", string(rawCfg))
	}
	var cfgOut apiLLMConfig
	_ = json.Unmarshal(rawCfg, &cfgOut)
	if !cfgOut.Configured || cfgOut.MaskedKey != "sk-t...7890" || cfgOut.Model != "gpt-4o-mini" {
		t.Fatalf("unexpected llm config response: %+v", cfgOut)
	}

	// 3. PUT /api/v1/llm/config without api_key preserves existing key
	updateModelBody, _ := json.Marshal(map[string]any{
		"provider":   "openai",
		"base_url":   mockLLM.URL,
		"model":      "gpt-4o",
		"max_tokens": 4096,
	})
	putReq2, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/llm/config", bytes.NewReader(updateModelBody))
	putReq2.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(putReq2)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT llm config (preserve key) failed: %v %v", resp, err)
	}
	var cfgOut2 apiLLMConfig
	_ = json.NewDecoder(resp.Body).Decode(&cfgOut2)
	_ = resp.Body.Close()
	if !cfgOut2.Configured || cfgOut2.MaskedKey != "sk-t...7890" || cfgOut2.Model != "gpt-4o" {
		t.Fatalf("expected key preserved after model update, got %+v", cfgOut2)
	}

	// 4. GET /api/v1/llm/config never exposes raw api_key
	resp, err = http.Get(ts.URL + "/api/v1/llm/config")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET llm config failed: %v %v", resp, err)
	}
	rawGet, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawGet), "sk-test-secret-1234567890") {
		t.Fatalf("raw api_key leaked in GET response: %s", string(rawGet))
	}

	// 5. POST /api/v1/llm/test verifies connectivity against mock OpenAI endpoint
	resp, err = http.Post(ts.URL+"/api/v1/llm/test", "application/json", strings.NewReader("{}"))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST llm test failed: %v %v", resp, err)
	}
	var testRes apiLLMTestResult
	_ = json.NewDecoder(resp.Body).Decode(&testRes)
	_ = resp.Body.Close()
	if !testRes.OK {
		t.Fatalf("expected llm test ok=true, got %+v", testRes)
	}
}

func TestDefaultOriginAllowlistAndAPITokenAuth(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")
	srv := New(config.Config{
		Env:      "test",
		APIToken: "gp-secret-api-token",
	}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Default CORS allows localhost/127.0.0.1 and rejects arbitrary origins
	okOpt, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/v1/templates", nil)
	okOpt.Header.Set("Origin", "http://localhost:5173")
	okOptResp, err := http.DefaultClient.Do(okOpt)
	if err != nil {
		t.Fatalf("localhost OPTIONS failed: %v", err)
	}
	_ = okOptResp.Body.Close()
	if okOptResp.StatusCode != http.StatusNoContent || okOptResp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("expected 204 + ACAO for localhost, got %d / %q", okOptResp.StatusCode, okOptResp.Header.Get("Access-Control-Allow-Origin"))
	}

	evilOpt, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/v1/templates", nil)
	evilOpt.Header.Set("Origin", "https://attacker.example")
	evilOptResp, err := http.DefaultClient.Do(evilOpt)
	if err != nil {
		t.Fatalf("attacker OPTIONS failed: %v", err)
	}
	_ = evilOptResp.Body.Close()
	if evilOptResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for attacker origin, got %d", evilOptResp.StatusCode)
	}

	// 2. /healthz stays accessible without API token
	hResp, err := http.Get(ts.URL + "/healthz")
	if err != nil || hResp.StatusCode != http.StatusOK {
		t.Fatalf("expected /healthz 200 without token, got %v %v", hResp, err)
	}
	_ = hResp.Body.Close()

	// 3. /api/v1/* rejects missing or invalid Bearer token with 401
	noTokResp, err := http.Get(ts.URL + "/api/v1/templates")
	if err != nil {
		t.Fatalf("GET without token failed: %v", err)
	}
	_ = noTokResp.Body.Close()
	if noTokResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when API token missing, got %d", noTokResp.StatusCode)
	}

	badTokReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/templates", nil)
	badTokReq.Header.Set("Authorization", "Bearer wrong-token")
	badTokResp, err := http.DefaultClient.Do(badTokReq)
	if err != nil {
		t.Fatalf("GET with wrong token failed: %v", err)
	}
	_ = badTokResp.Body.Close()
	if badTokResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when API token wrong, got %d", badTokResp.StatusCode)
	}

	// 4. Valid Bearer token + allowed Origin succeeds with 200
	goodReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/templates", nil)
	goodReq.Header.Set("Authorization", "Bearer gp-secret-api-token")
	goodReq.Header.Set("Origin", "http://127.0.0.1:5173")
	goodResp, err := http.DefaultClient.Do(goodReq)
	if err != nil {
		t.Fatalf("GET with valid token failed: %v", err)
	}
	_ = goodResp.Body.Close()
	if goodResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with valid Bearer token, got %d", goodResp.StatusCode)
	}
	if goodResp.Header.Get("Access-Control-Allow-Origin") != "http://127.0.0.1:5173" {
		t.Fatalf("expected ACAO for 127.0.0.1, got %q", goodResp.Header.Get("Access-Control-Allow-Origin"))
	}
}
