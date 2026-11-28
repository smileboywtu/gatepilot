package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
)

func TestSettingsDualProxyWebSearchAndToolCatalog(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	// Mock Tavily search server
	var sawAuth string
	tavilySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"GatePilot Docs","url":"https://gatepilot.example/docs","content":"Registration security guide"}]}`))
	}))
	defer tavilySrv.Close()

	// Live TCP listener for test-proxy
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer func() { _ = proxyLn.Close() }()
	go func() {
		for {
			c, err := proxyLn.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	srv := New(config.Config{Env: "test", EnableTargetLab: false}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. PUT /api/v1/settings sets dual proxies + web_search with api_key; masks api_key in response
	putBody, _ := json.Marshal(map[string]any{
		"global_proxy_url":  "http://" + proxyLn.Addr().String(),
		"request_proxy_url": "http://" + proxyLn.Addr().String(),
		"search_proxy_url":  "http://" + proxyLn.Addr().String(),
		"no_proxy":          "127.0.0.1,localhost,.internal",
		"web_search": map[string]any{
			"enabled":     true,
			"provider":    "tavily",
			"api_key":     "tvly-super-secret-9876",
			"base_url":    tavilySrv.URL,
			"max_results": 7,
		},
	})
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/settings", bytes.NewReader(putBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings failed: %v %v", resp, err)
	}
	rawSettings, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawSettings), "tvly-super-secret") {
		t.Fatalf("raw web_search api_key leaked in settings response: %s", string(rawSettings))
	}
	var updated engine.SystemSettings
	_ = json.Unmarshal(rawSettings, &updated)
	if updated.WebSearch.MaskedKey != "tvly...9876" || !updated.WebSearch.Enabled || updated.WebSearch.Provider != "tavily" || updated.WebSearch.MaxResults != 7 {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}
	if updated.NoProxy != "127.0.0.1,localhost,.internal" {
		t.Fatalf("unexpected no_proxy: %q", updated.NoProxy)
	}

	// 2. Subsequent PUT /api/v1/settings omitting api_key preserves existing web_search api_key
	putBody2, _ := json.Marshal(map[string]any{
		"web_search": map[string]any{
			"max_results": 6,
		},
	})
	req2, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/settings", bytes.NewReader(putBody2))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("second PUT /api/v1/settings failed: %v %v", resp2, err)
	}
	var updated2 engine.SystemSettings
	_ = json.NewDecoder(resp2.Body).Decode(&updated2)
	_ = resp2.Body.Close()
	if updated2.WebSearch.MaskedKey != "tvly...9876" || updated2.WebSearch.MaxResults != 6 {
		t.Fatalf("expected api_key preserved & max_results updated, got %+v", updated2.WebSearch)
	}

	// 3. GET /api/v1/settings never leaks raw api_key
	getResp, err := http.Get(ts.URL + "/api/v1/settings")
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/settings failed: %v %v", getResp, err)
	}
	rawGet, _ := io.ReadAll(getResp.Body)
	_ = getResp.Body.Close()
	if strings.Contains(string(rawGet), "tvly-super-secret") {
		t.Fatalf("raw api_key leaked in GET /api/v1/settings: %s", string(rawGet))
	}

	// 4. POST /api/v1/settings/test-proxy (valid & invalid)
	tpBody, _ := json.Marshal(map[string]any{"proxy_url": "http://" + proxyLn.Addr().String()})
	tpResp, err := http.Post(ts.URL+"/api/v1/settings/test-proxy", "application/json", bytes.NewReader(tpBody))
	if err != nil || tpResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/settings/test-proxy failed: %v %v", tpResp, err)
	}
	var tpRes map[string]any
	_ = json.NewDecoder(tpResp.Body).Decode(&tpRes)
	_ = tpResp.Body.Close()
	if tpRes["ok"] != true {
		t.Fatalf("expected test-proxy ok=true, got %+v", tpRes)
	}

	tpBadBody, _ := json.Marshal(map[string]any{"proxy_url": "ftp://127.0.0.1:21"})
	tpBadResp, err := http.Post(ts.URL+"/api/v1/settings/test-proxy", "application/json", bytes.NewReader(tpBadBody))
	if err != nil || tpBadResp.StatusCode != http.StatusOK {
		t.Fatalf("POST bad test-proxy failed: %v %v", tpBadResp, err)
	}
	var tpBadRes map[string]any
	_ = json.NewDecoder(tpBadResp.Body).Decode(&tpBadRes)
	_ = tpBadResp.Body.Close()
	if tpBadRes["ok"] != false {
		t.Fatalf("expected test-proxy ok=false for ftp scheme, got %+v", tpBadRes)
	}

	// 5. POST /api/v1/settings/test-search uses preserved api_key & bypasses proxy for 127.0.0.1 via NO_PROXY
	tsBody, _ := json.Marshal(map[string]any{"query": "registration rate limit"})
	tsResp, err := http.Post(ts.URL+"/api/v1/settings/test-search", "application/json", bytes.NewReader(tsBody))
	if err != nil || tsResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/settings/test-search failed: %v %v", tsResp, err)
	}
	var searchRes struct {
		OK      bool                 `json:"ok"`
		Results []agent.SearchResult `json:"results"`
		Error   string               `json:"error"`
	}
	_ = json.NewDecoder(tsResp.Body).Decode(&searchRes)
	_ = tsResp.Body.Close()
	if !searchRes.OK || len(searchRes.Results) != 1 || searchRes.Results[0].Title != "GatePilot Docs" {
		t.Fatalf("unexpected test-search result: %+v", searchRes)
	}
	if sawAuth != "Bearer tvly-super-secret-9876" {
		t.Fatalf("expected preserved Tavily API key, got auth=%q", sawAuth)
	}

	// 6. GET /api/v1/tools includes web_search
	toolsResp, err := http.Get(ts.URL + "/api/v1/tools")
	if err != nil || toolsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/tools failed: %v %v", toolsResp, err)
	}
	var toolsOut struct {
		Tools []agent.ToolSpec `json:"tools"`
	}
	_ = json.NewDecoder(toolsResp.Body).Decode(&toolsOut)
	_ = toolsResp.Body.Close()
	foundWebSearch := false
	for _, tl := range toolsOut.Tools {
		if tl.Name == "web_search" && tl.Enabled {
			foundWebSearch = true
			break
		}
	}
	if !foundWebSearch {
		t.Fatalf("expected enabled web_search in GET /api/v1/tools, got %+v", toolsOut.Tools)
	}
}

func TestPostLLMModelsOpenAIAnthropicProfileLookupAndProxy(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	var openAIAuth string
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		openAIAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o","owned_by":"openai"},{"id":"gpt-4o-mini","owned_by":"openai"},{"id":"claude-compat","owned_by":"proxy"}]}`))
	}))
	defer mockOpenAI.Close()

	var anthropicKey, anthropicVer string
	mockAnthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		anthropicKey = r.Header.Get("x-api-key")
		anthropicVer = r.Header.Get("anthropic-version")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-3-7-sonnet","display_name":"Claude 3.7 Sonnet"},{"id":"claude-3-5-haiku","display_name":"Claude 3.5 Haiku"}]}`))
	}))
	defer mockAnthropic.Close()

	srv := New(config.Config{Env: "test", EnableTargetLab: false}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Seed a stored OpenAI profile in LLMPool
	prof, err := srv.Engine().LLMPool().UpsertProfile(agent.LLMProfile{
		ID:       "prof_openai_1",
		Name:     "Stored OpenAI",
		Provider: agent.ProviderOpenAI,
		BaseURL:  mockOpenAI.URL,
		APIKey:   "sk-stored-openai-key",
		Model:    "gpt-4o",
		Enabled:  true,
	})
	if err != nil {
		t.Fatalf("UpsertProfile failed: %v", err)
	}

	// 1. POST /api/v1/llm/models with profile_id (omitting api_key) resolves stored APIKey & sorts alphabetically
	reqBody, _ := json.Marshal(map[string]any{
		"profile_id": prof.ID,
	})
	resp, err := http.Post(ts.URL+"/api/v1/llm/models", "application/json", bytes.NewReader(reqBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/llm/models (openai profile) failed: %v %v", resp, err)
	}
	var openAIOut struct {
		Models []agent.ModelInfo `json:"models"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&openAIOut)
	_ = resp.Body.Close()
	if openAIAuth != "Bearer sk-stored-openai-key" {
		t.Fatalf("expected stored api key header, got %q", openAIAuth)
	}
	if len(openAIOut.Models) != 3 || openAIOut.Models[0].ID != "claude-compat" || openAIOut.Models[1].ID != "gpt-4o" || openAIOut.Models[2].ID != "gpt-4o-mini" {
		t.Fatalf("expected alphabetically sorted openai models, got %+v", openAIOut.Models)
	}

	// 2. POST /api/v1/llm/models for Anthropic
	anthBody, _ := json.Marshal(map[string]any{
		"provider": "anthropic",
		"base_url": mockAnthropic.URL,
		"api_key":  "sk-ant-test-key",
	})
	resp2, err := http.Post(ts.URL+"/api/v1/llm/models", "application/json", bytes.NewReader(anthBody))
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/llm/models (anthropic) failed: %v %v", resp2, err)
	}
	var anthOut struct {
		Models []agent.ModelInfo `json:"models"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&anthOut)
	_ = resp2.Body.Close()
	if anthropicKey != "sk-ant-test-key" || anthropicVer != agent.DefaultAnthropicVersion {
		t.Fatalf("unexpected anthropic headers: key=%q ver=%q", anthropicKey, anthropicVer)
	}
	if len(anthOut.Models) != 2 || anthOut.Models[0].ID != "claude-3-5-haiku" || anthOut.Models[0].Name != "Claude 3.5 Haiku" {
		t.Fatalf("unexpected anthropic models: %+v", anthOut.Models)
	}

	// 3. POST /api/v1/llm/models routes through GlobalProxyURL when configured
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"proxied-model","owned_by":"proxy"}]}`))
	}))
	defer proxySrv.Close()

	srv.Engine().SetSettings(engine.SystemSettings{
		GlobalProxyURL: proxySrv.URL,
		NoProxy:        "localhost",
	})
	proxiedBody, _ := json.Marshal(map[string]any{
		"provider": "openai",
		"base_url": "http://remote-llm.example.test/v1",
		"api_key":  "sk-proxy-test",
	})
	resp3, err := http.Post(ts.URL+"/api/v1/llm/models", "application/json", bytes.NewReader(proxiedBody))
	if err != nil || resp3.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/llm/models (via global proxy) failed: %v %v", resp3, err)
	}
	var proxiedOut struct {
		Models []agent.ModelInfo `json:"models"`
	}
	_ = json.NewDecoder(resp3.Body).Decode(&proxiedOut)
	_ = resp3.Body.Close()
	if proxyHits.Load() != 1 || len(proxiedOut.Models) != 1 || proxiedOut.Models[0].ID != "proxied-model" {
		t.Fatalf("expected /llm/models routed through GlobalProxyURL, hits=%d out=%+v", proxyHits.Load(), proxiedOut)
	}
}
