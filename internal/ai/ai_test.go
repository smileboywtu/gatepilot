package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestLoadConfig(t *testing.T) {
	t.Setenv("GATEPILOT_LLM_BASE_URL", "https://llm.local/v1/")
	t.Setenv("GATEPILOT_LLM_API_KEY", "sk-test-123")
	t.Setenv("GATEPILOT_LLM_MODEL", "gpt-4o-mini-test")

	cfg := LoadConfig()
	if cfg.BaseURL != "https://llm.local/v1" {
		t.Fatalf("unexpected BaseURL: %q", cfg.BaseURL)
	}
	if !cfg.Enabled() || cfg.Model != "gpt-4o-mini-test" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestPlannerDeterministicFallback(t *testing.T) {
	planner := NewPlanner(Config{APIKey: ""}, nil)
	ag := graph.AssetGraph{
		ProjectID: "proj_1",
		Nodes: []graph.AssetNode{
			{ID: "e_app", NodeType: graph.NodeTypeEntryPoint, Name: "APP", Metadata: map[string]any{"entry_type": "app"}},
			{ID: "e_h5", NodeType: graph.NodeTypeEntryPoint, Name: "H5", Metadata: map[string]any{"entry_type": "h5"}},
			{
				ID:       "ep_h5_sms",
				NodeType: graph.NodeTypeEndpoint,
				Name:     "POST /h5/send-code",
				Metadata: map[string]any{
					"entry_type":    "h5",
					"auth_method":   "sms",
					"captcha_field": "",
					"device_header": "",
				},
			},
		},
	}

	plan, err := planner.RunPlan(context.Background(), ag)
	if err != nil {
		t.Fatalf("RunPlan failed: %v", err)
	}
	if plan.Source != "deterministic" {
		t.Fatalf("expected deterministic source, got %q", plan.Source)
	}
	if len(plan.Tasks) != 7 {
		t.Fatalf("expected all 7 OSS playbooks planned, got %d", len(plan.Tasks))
	}
	if plan.Tasks[0].PlaybookID != "PB-03" {
		t.Fatalf("expected missing CAPTCHA endpoint to prioritize PB-03 first, got %s", plan.Tasks[0].PlaybookID)
	}
}

func TestPlannerOpenAICompatibleAndFallbackOnError(t *testing.T) {
	var seenAuth string
	var seenPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": "```json\n{\"tasks\":[{\"playbook_id\":\"PB-06\",\"priority\":1,\"entry_point\":\"h5\",\"auth_method\":\"sms\",\"rationale\":\"Check H5 parity gap first\"}],\"notes\":\"LLM prioritized\"}\n```",
					},
				},
			},
		})
	}))
	defer srv.Close()

	cfg := Config{BaseURL: srv.URL + "/v1", APIKey: "sk-mock", Model: "test-model"}
	planner := NewPlanner(cfg, srv.Client())
	plan, err := planner.RunPlan(context.Background(), graph.AssetGraph{ProjectID: "proj_llm"})
	if err != nil {
		t.Fatalf("RunPlan LLM failed: %v", err)
	}
	if seenAuth != "Bearer sk-mock" || seenPath != "/v1/chat/completions" {
		t.Fatalf("unexpected request auth=%q path=%q", seenAuth, seenPath)
	}
	if plan.Source != "llm" || len(plan.Tasks) != 1 || plan.Tasks[0].PlaybookID != "PB-06" {
		t.Fatalf("unexpected LLM plan: %+v", plan)
	}

	// Simulate upstream 500 -> graceful fallback to deterministic
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream overloaded", http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	fallbackPlanner := NewPlanner(Config{BaseURL: failSrv.URL, APIKey: "sk-mock", Model: "test-model"}, failSrv.Client())
	fbPlan, err := fallbackPlanner.RunPlan(context.Background(), graph.AssetGraph{ProjectID: "proj_fb"})
	if err != nil {
		t.Fatalf("expected nil error on graceful fallback, got %v", err)
	}
	if fbPlan.Source != "deterministic" || len(fbPlan.Tasks) != 7 {
		t.Fatalf("expected deterministic fallback plan, got %+v", fbPlan)
	}
}

func TestSynthesizerDeterministicAndMockLLM(t *testing.T) {
	input := SynthesisInput{
		ProjectName: "Demo App",
		Score:       48,
		WeakestLink: "h5 / sms",
		Findings: []graph.Finding{
			{
				ID:         "f_1",
				PlaybookID: "PB-03",
				EntryPoint: "h5",
				AuthMethod: "sms",
				Severity:   graph.SeverityCritical,
				Title:      "No CAPTCHA on H5 send-code",
			},
			{
				ID:          "f_2",
				PlaybookID:  "PB-01",
				EntryPoint:  "web",
				AuthMethod:  "email",
				Severity:    graph.SeverityMedium,
				Title:       "Loose IP rate limit",
				Remediation: "Tighten gateway IP rate limit to 5 req/min.",
			},
		},
	}

	// 1. Deterministic mode (no API key)
	detSynth := NewSynthesizer(Config{APIKey: ""}, nil)
	detRes, err := detSynth.SynthesizeReport(context.Background(), input)
	if err != nil {
		t.Fatalf("deterministic SynthesizeReport: %v", err)
	}
	if detRes.Source != "deterministic" {
		t.Fatalf("expected deterministic source, got %q", detRes.Source)
	}
	if !strings.Contains(detRes.ExecutiveSummary, "48/100") || !strings.Contains(detRes.ExecutiveSummary, "h5 / sms") {
		t.Fatalf("unexpected executive summary: %s", detRes.ExecutiveSummary)
	}
	if len(detRes.PriorityActions) < 2 || detRes.RemediationByPlaybook["PB-03"] == "" {
		t.Fatalf("expected populated actions and PB-03 remediation: %+v", detRes)
	}

	// 2. Mock OpenAI-compatible mode
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"executive_summary":"H5 SMS entry is the critical weak link; enforce server-side CAPTCHA immediately.","priority_actions":["Enable Turnstile on H5 send-code"],"remediation_by_playbook":{"PB-03":"Validate Turnstile token server-side"}}`,
					},
				},
			},
		})
	}))
	defer srv.Close()

	llmSynth := NewSynthesizer(Config{BaseURL: srv.URL, APIKey: "sk-live-mock", Model: "gpt-4o-mini"}, srv.Client())
	llmRes, err := llmSynth.SynthesizeReport(context.Background(), input)
	if err != nil {
		t.Fatalf("LLM SynthesizeReport: %v", err)
	}
	if llmRes.Source != "llm" || !strings.Contains(llmRes.ExecutiveSummary, "H5 SMS entry") {
		t.Fatalf("unexpected LLM synthesis: %+v", llmRes)
	}
}
