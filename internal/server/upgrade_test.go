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
	"github.com/smileboywtu/gatepilot/internal/engine"
)

func TestUpgradeRESTEndpointsProfilesSettingsCatalogAndAssets(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_API_KEY", "")

	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "pong"}}],
			"usage": {"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18}
		}`))
	}))
	defer mockOpenAI.Close()

	srv := New(config.Config{Env: "test", EnableTargetLab: false}, db.NewMemStore())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. POST /api/v1/llm/profiles creates a profile with masked_key & default 0 (unlimited) max_tokens
	createProfBody, _ := json.Marshal(map[string]any{
		"name":             "OpenAI Reasoning",
		"provider":         "openai",
		"base_url":         mockOpenAI.URL,
		"api_key":          "sk-profile-secret-987654321",
		"model":            "o3-mini",
		"thinking_enabled": true,
		"reasoning_effort": "high",
		"enabled":          true,
	})
	resp, err := http.Post(ts.URL+"/api/v1/llm/profiles", "application/json", bytes.NewReader(createProfBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/llm/profiles failed: %v %v", resp, err)
	}
	rawProf, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(rawProf), "sk-profile-secret") {
		t.Fatalf("raw api_key leaked in profile response: %s", string(rawProf))
	}
	var prof agent.LLMProfile
	_ = json.Unmarshal(rawProf, &prof)
	if prof.ID == "" || prof.MaxTokens != 0 || prof.MaskedKey != "sk-p...4321" || !prof.ThinkingEnabled || prof.ReasoningEffort != "high" {
		t.Fatalf("unexpected created profile: %+v", prof)
	}

	// 2. GET /healthz now reports llm_configured=true
	resp, err = http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz failed: %v %v", resp, err)
	}
	var health map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&health)
	_ = resp.Body.Close()
	if health["llm_configured"] != true {
		t.Fatalf("expected llm_configured=true, got %+v", health)
	}

	// 3. PUT /api/v1/llm/profiles/{id} preserves api_key when omitted
	updateProfBody, _ := json.Marshal(map[string]any{
		"name":  "OpenAI Reasoning v2",
		"model": "o3",
	})
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/llm/profiles/"+prof.ID, bytes.NewReader(updateProfBody))
	putReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(putReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT profile failed: %v %v", resp, err)
	}
	var updatedProf agent.LLMProfile
	_ = json.NewDecoder(resp.Body).Decode(&updatedProf)
	_ = resp.Body.Close()
	if updatedProf.MaskedKey != "sk-p...4321" || updatedProf.Model != "o3" {
		t.Fatalf("expected api_key preserved & model updated, got %+v", updatedProf)
	}

	// 4. POST /api/v1/llm/profiles/{id}/test
	resp, err = http.Post(ts.URL+"/api/v1/llm/profiles/"+prof.ID+"/test", "application/json", strings.NewReader("{}"))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST profile test failed: %v %v", resp, err)
	}
	var testRes apiLLMTestResult
	_ = json.NewDecoder(resp.Body).Decode(&testRes)
	_ = resp.Body.Close()
	if !testRes.OK {
		t.Fatalf("expected profile test OK, got %+v", testRes)
	}

	// 5. PUT /api/v1/llm/routing & GET /api/v1/llm/profiles
	routingBody, _ := json.Marshal(map[string]any{
		"default_chain":      []string{prof.ID},
		"planner_profile_id": prof.ID,
		"worker_profile_id":  prof.ID,
	})
	routeReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/llm/routing", bytes.NewReader(routingBody))
	routeReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(routeReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT routing failed: %v %v", resp, err)
	}
	_ = resp.Body.Close()

	resp, err = http.Get(ts.URL + "/api/v1/llm/profiles")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET profiles failed: %v %v", resp, err)
	}
	var listResp struct {
		Profiles []agent.LLMProfile `json:"profiles"`
		Routing  agent.LLMRouting   `json:"routing"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listResp)
	_ = resp.Body.Close()
	if len(listResp.Profiles) != 1 || listResp.Routing.PlannerProfileID != prof.ID {
		t.Fatalf("unexpected profiles/routing: %+v", listResp)
	}

	// 6. GET /api/v1/llm/usage
	resp, err = http.Get(ts.URL + "/api/v1/llm/usage")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET llm usage failed: %v %v", resp, err)
	}
	var usage agent.LLMUsageSnapshot
	_ = json.NewDecoder(resp.Body).Decode(&usage)
	_ = resp.Body.Close()
	if usage.ByModel == nil || usage.ByRole == nil {
		t.Fatalf("expected initialized usage slices, got %+v", usage)
	}

	// 7. GET/PUT /api/v1/settings (with clamping)
	settingsBody, _ := json.Marshal(map[string]any{
		"default_worker_concurrency": 6,
		"default_timeout_minutes":    45,
		"wrapup_grace_seconds":       20,
	})
	setReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/settings", bytes.NewReader(settingsBody))
	setReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(setReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT settings failed: %v %v", resp, err)
	}
	var settings engine.SystemSettings
	_ = json.NewDecoder(resp.Body).Decode(&settings)
	_ = resp.Body.Close()
	if settings.DefaultWorkerConcurrency != 6 || settings.DefaultTimeoutMinutes != 45 || settings.WrapupGraceSeconds != 20 {
		t.Fatalf("unexpected settings: %+v", settings)
	}

	// 8. GET /api/v1/broadcasts
	resp, err = http.Get(ts.URL + "/api/v1/broadcasts?limit=30")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET broadcasts failed: %v %v", resp, err)
	}
	var bcResp struct {
		Broadcasts []engine.BroadcastItem `json:"broadcasts"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bcResp)
	_ = resp.Body.Close()

	// 9. GET/PUT /api/v1/agents
	resp, err = http.Get(ts.URL + "/api/v1/agents")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET agents failed: %v %v", resp, err)
	}
	var agentsResp struct {
		Agents []agent.AgentSpec `json:"agents"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&agentsResp)
	_ = resp.Body.Close()
	if len(agentsResp.Agents) != 5 {
		t.Fatalf("expected 5 agents, got %d", len(agentsResp.Agents))
	}

	// 10. GET/PUT /api/v1/tools
	resp, err = http.Get(ts.URL + "/api/v1/tools")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET tools failed: %v %v", resp, err)
	}
	var toolsResp struct {
		Tools []agent.ToolSpec `json:"tools"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&toolsResp)
	_ = resp.Body.Close()
	if len(toolsResp.Tools) != 38 {
		t.Fatalf("expected 38 tools (10 worker + 9 planner + 4 mainagent + 13 shared domain + 2 deferred discovery), got %d", len(toolsResp.Tools))
	}

	toggleToolReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/tools/mail_allocate", strings.NewReader(`{"enabled":false}`))
	toggleToolReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(toggleToolReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT tool failed: %v %v", resp, err)
	}
	_ = resp.Body.Close()

	// 11. GET/POST/PUT/DELETE /api/v1/skills
	resp, err = http.Get(ts.URL + "/api/v1/skills")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET skills failed: %v %v", resp, err)
	}
	var skillsResp struct {
		Skills []agent.SkillSpec `json:"skills"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&skillsResp)
	_ = resp.Body.Close()
	if len(skillsResp.Skills) != 8 {
		t.Fatalf("expected 8 built-in skills, got %d", len(skillsResp.Skills))
	}

	createSkillBody := `{"name":"OAuth 状态参数检测","category":"oauth","description":"检查 state 参数缺失","content":"验证 OAuth 回调是否校验 state 参数。","enabled":true}`
	resp, err = http.Post(ts.URL+"/api/v1/skills", "application/json", strings.NewReader(createSkillBody))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST skill failed: %v %v", resp, err)
	}
	var createdSkill agent.SkillSpec
	_ = json.NewDecoder(resp.Body).Decode(&createdSkill)
	_ = resp.Body.Close()

	delSkillReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/skills/"+createdSkill.ID, nil)
	resp, err = http.DefaultClient.Do(delSkillReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE custom skill failed: %v %v", resp, err)
	}
	_ = resp.Body.Close()

	// 12. 3-tier Asset Graph import with company & filter by ?company= and ?domain=
	impBody, _ := json.Marshal(map[string]any{
		"company": "极光社交",
		"format":  "curl",
		"content": `curl -X POST "https://h5.aurora.example.com/api/v1/register" -H "Content-Type: application/json" -d '{"email":"a@b.com"}'`,
	})
	resp, err = http.Post(ts.URL+"/api/v1/assets/import", "application/json", bytes.NewReader(impBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST import assets failed: %v %v", resp, err)
	}
	_ = resp.Body.Close()

	resp, err = http.Get(ts.URL + "/api/v1/assets/graph?company=%E6%9E%81%E5%85%89%E7%A4%BE%E4%BA%A4")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET filtered asset graph failed: %v %v", resp, err)
	}
	var ag apiAssetGraphResponse
	_ = json.NewDecoder(resp.Body).Decode(&ag)
	_ = resp.Body.Close()
	if len(ag.Nodes) != 3 || len(ag.Edges) != 2 {
		t.Fatalf("expected 3-tier company->domain->url (3 nodes, 2 edges), got nodes=%d edges=%d", len(ag.Nodes), len(ag.Edges))
	}

	// 13. DELETE /api/v1/llm/profiles/{id}
	delProfReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/llm/profiles/"+prof.ID, nil)
	resp, err = http.DefaultClient.Do(delProfReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE profile failed: %v %v", resp, err)
	}
	_ = resp.Body.Close()
}
