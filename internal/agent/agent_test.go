package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/mail"
	"github.com/smileboywtu/gatepilot/internal/recorder"
)

func TestTemplatesAndPresets(t *testing.T) {
	templates := ListTemplates()
	if len(templates) != 9 {
		t.Fatalf("expected 9 built-in templates, got %d", len(templates))
	}
	expectedIDs := []string{
		"multi_entry_discovery",
		"ip_ratelimit_spoof",
		"device_spoof",
		"script_automation",
		"code_captcha_bypass",
		"email_verification_bypass",
		"account_enumeration",
		"web_passive_fingerprint",
		"web_browser_env_automation",
	}
	for _, id := range expectedIDs {
		tpl, ok := GetTemplate(id)
		if !ok {
			t.Fatalf("missing template %q", id)
		}
		if tpl.Name == "" || tpl.GoalPrompt == "" || tpl.MethodologyPrompt == "" {
			t.Fatalf("template %q has empty fields", id)
		}
	}

	presets := ListPresets()
	if len(presets) != 4 {
		t.Fatalf("expected 3 built-in presets, got %d", len(presets))
	}
	for _, pid := range []string{"full_checkup", "quick_smoke", "email_focus"} {
		p, ok := GetPreset(pid)
		if !ok {
			t.Fatalf("missing preset %q", pid)
		}
		if len(p.TemplateIDs) == 0 {
			t.Fatalf("preset %q has no templates", pid)
		}
	}

	// BuildInitialGoals with explicit IDs + duplicates + note.
	goals, constraints := BuildInitialGoals("https://demo.example.com", []string{"ip_ratelimit_spoof", "ip_ratelimit_spoof", "account_enumeration"}, "HAR 包含 /custom/reg")
	if len(goals) != 2 {
		t.Fatalf("expected 2 deduplicated goals, got %d", len(goals))
	}
	if !strings.Contains(goals[0].Description, "https://demo.example.com") || !strings.Contains(goals[0].Description, "HAR 包含 /custom/reg") {
		t.Fatalf("goal description missing target URL or note: %s", goals[0].Description)
	}
	if len(constraints) < 3 {
		t.Fatalf("expected safety constraints, got %d", len(constraints))
	}

	// Empty templateIDs falls back to DefaultChecked templates.
	defaultGoals, _ := BuildInitialGoals("https://demo.example.com", nil, "")
	if len(defaultGoals) == 0 {
		t.Fatalf("expected default checked goals when templateIDs is empty")
	}
}

func TestLLMConfigMaskingAndJSON(t *testing.T) {
	cfg := LLMConfig{
		Provider: "openai",
		APIKey:   "sk-secret-1234567890abcd",
		Model:    "gpt-4o-mini",
	}.Normalize()

	if !cfg.Configured {
		t.Fatalf("expected Configured=true")
	}
	if masked := cfg.MaskedKey(); masked != "sk-s...abcd" {
		t.Fatalf("unexpected masked key: %q", masked)
	}

	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if strings.Contains(string(raw), "sk-secret") {
		t.Fatalf("raw APIKey leaked in JSON output: %s", string(raw))
	}

	shortCfg := LLMConfig{APIKey: "short"}
	if shortCfg.MaskedKey() != "****" {
		t.Fatalf("expected **** for short key, got %q", shortCfg.MaskedKey())
	}
	emptyCfg := LLMConfig{}
	if emptyCfg.MaskedKey() != "" {
		t.Fatalf("expected empty mask for empty key, got %q", emptyCfg.MaskedKey())
	}
}

func TestOpenAIClientToolCalling(t *testing.T) {
	var seenAuth string
	var seenPayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		seenAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &seenPayload)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{
				"finish_reason": "tool_calls",
				"message": {
					"role": "assistant",
					"content": "开始抓取页面",
					"tool_calls": [{
						"id": "call_1",
						"type": "function",
						"function": {
							"name": "fetch_page_and_js",
							"arguments": "{\"url\":\"https://target.local\"}"
						}
					}]
				}
			}],
			"usage": {"prompt_tokens": 12, "completion_tokens": 8, "total_tokens": 20}
		}`))
	}))
	defer srv.Close()

	client, err := NewLLMClient(LLMConfig{
		Provider: ProviderOpenAI,
		BaseURL:  srv.URL,
		APIKey:   "sk-test-openai-key",
		Model:    "gpt-4o-mini",
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient failed: %v", err)
	}

	resp, err := client.ChatWithTools(context.Background(), ChatRequest{
		SystemPrompt: "你是测试助手",
		Messages: []Message{
			{Role: "user", Content: "请探测目标"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "call_0", Name: "noop", Arguments: "{}"}}},
			{Role: "tool", ToolCallID: "call_0", Name: "noop", Content: `{"ok":true}`},
		},
		Tools: []ToolDefinition{
			{Name: "fetch_page_and_js", Description: "抓取页面", Parameters: map[string]any{"type": "object"}},
		},
	})
	if err != nil {
		t.Fatalf("ChatWithTools failed: %v", err)
	}
	if seenAuth != "Bearer sk-test-openai-key" {
		t.Fatalf("unexpected Authorization header: %q", seenAuth)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "fetch_page_and_js" || resp.ToolCalls[0].ID != "call_1" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.Usage.TotalTokens != 20 {
		t.Fatalf("unexpected token usage: %+v", resp.Usage)
	}
	if err := client.TestConnection(context.Background()); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}
}

func TestAnthropicClientToolCalling(t *testing.T) {
	var seenKey, seenVer string
	var seenPayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		seenKey = r.Header.Get("x-api-key")
		seenVer = r.Header.Get("anthropic-version")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &seenPayload)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "msg_123",
			"stop_reason": "tool_use",
			"content": [
				{"type": "text", "text": "准备探测接口"},
				{"type": "tool_use", "id": "toolu_01", "name": "http_probe", "input": {"method": "POST", "url": "https://target.local/reg"}}
			],
			"usage": {"input_tokens": 30, "output_tokens": 15}
		}`))
	}))
	defer srv.Close()

	client, err := NewLLMClient(LLMConfig{
		Provider: ProviderAnthropic,
		BaseURL:  srv.URL,
		APIKey:   "sk-ant-test-key",
		Model:    "claude-3-5-sonnet-latest",
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient failed: %v", err)
	}

	resp, err := client.ChatWithTools(context.Background(), ChatRequest{
		SystemPrompt: "你是测试助手",
		Messages: []Message{
			{Role: "user", Content: "开始"},
			{Role: "assistant", Content: "调用中", ToolCalls: []ToolCall{{ID: "toolu_0", Name: "fetch_page_and_js", Arguments: `{"url":"https://target.local"}`}}},
			{Role: "tool", ToolCallID: "toolu_0", Content: `{"status":200}`},
		},
		Tools: []ToolDefinition{
			{Name: "http_probe", Description: "发送 HTTP 请求", Parameters: map[string]any{"type": "object"}},
		},
	})
	if err != nil {
		t.Fatalf("ChatWithTools failed: %v", err)
	}
	if seenKey != "sk-ant-test-key" || seenVer != DefaultAnthropicVersion {
		t.Fatalf("unexpected anthropic headers: key=%q ver=%q", seenKey, seenVer)
	}
	sysOK := seenPayload["system"] == "你是测试助手"
	if blocks, ok := seenPayload["system"].([]any); ok && len(blocks) > 0 {
		if b0, ok := blocks[0].(map[string]any); ok && b0["text"] == "你是测试助手" {
			sysOK = true
		}
	}
	if !sysOK {
		t.Fatalf("expected system prompt in anthropic payload, got %v", seenPayload["system"])
	}
	if resp.Content != "准备探测接口" {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "toolu_01" || resp.ToolCalls[0].Name != "http_probe" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.Usage.TotalTokens != 45 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
	if err := client.TestConnection(context.Background()); err != nil {
		t.Fatalf("TestConnection failed: %v", err)
	}
}

func TestToolBoxFetchPageAndJSDynamicDiscovery(t *testing.T) {
	var mu sync.Mutex
	dyedHeaders := make([]string, 0)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		dyedHeaders = append(dyedHeaders, r.Header.Get(guardrails.DefaultDyeHeader))
		mu.Unlock()

		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><body>
				<form action="/custom-signup/v9/form-submit" method="POST">
					<input name="email" type="email" />
					<input name="password" type="password" />
				</form>
				<a href="/auth/signup">Sign Up</a>
				<script src="/static/bundle.js"></script>
			</body></html>`))
		case "/static/bundle.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`
				async function sendOtp() {
					return fetch("/custom-auth/v9/send-otp", {
						method: "POST",
						headers: {"X-Device-ID": "dev1", "X-Forwarded-For": "1.2.3.4"}
					});
				}
				const regApi = "/custom-signup/v9/create";
				const useCaptcha = window.turnstile;
			`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := db.NewMemStore()
	guard := guardrails.New(guardrails.Policy{
		Authorized:   true,
		AllowedHosts: []string{strings.TrimPrefix(srv.URL, "http://")},
		MaxRequests:  20,
		MaxQPS:       100,
		Dye: guardrails.DyeConfig{
			Enabled:     true,
			HeaderName:  guardrails.DefaultDyeHeader,
			HeaderValue: "test-dye",
			RunID:       "run_test_1",
		},
	})

	tb := NewToolBox(ToolBoxConfig{
		Guard:         guard,
		Store:         store,
		BaseTransport: srv.Client().Transport,
		Meta:          recorder.Meta{ProjectID: "p1", RunID: "run_test_1"},
	})

	rawOut, err := tb.Execute(context.Background(), "intent_1", "fetch_page_and_js", `{"url":"`+srv.URL+`"}`)
	if err != nil {
		t.Fatalf("fetch_page_and_js failed: %v", err)
	}

	var res fetchPageResult
	if err := json.Unmarshal([]byte(rawOut), &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.StatusCode != 200 || res.TrafficID == "" {
		t.Fatalf("expected status 200 and non-empty traffic_id, got %+v", res)
	}
	if len(res.Forms) != 1 || !strings.HasSuffix(res.Forms[0].Action, "/custom-signup/v9/form-submit") {
		t.Fatalf("expected discovered form, got %+v", res.Forms)
	}
	if len(res.ScriptsScanned) != 1 {
		t.Fatalf("expected 1 scanned script, got %+v", res.ScriptsScanned)
	}

	joinedEndpoints := strings.Join(res.DiscoveredEndpoints, ",")
	for _, want := range []string{"/custom-auth/v9/send-otp", "/custom-signup/v9/create"} {
		if !strings.Contains(joinedEndpoints, want) {
			t.Fatalf("expected endpoint %q in %v", want, res.DiscoveredEndpoints)
		}
	}
	joinedClues := strings.Join(res.DefenseClues, ",")
	for _, want := range []string{"x-device-id", "turnstile"} {
		if !strings.Contains(joinedClues, want) {
			t.Fatalf("expected defense clue %q in %v", want, res.DefenseClues)
		}
	}

	// Verify all outbound requests were dyed and recorded.
	if len(dyedHeaders) != 2 {
		t.Fatalf("expected 2 requests to target server, got %d", len(dyedHeaders))
	}
	for i, h := range dyedHeaders {
		if h != "test-dye" {
			t.Fatalf("request %d missing dye header, got %q", i, h)
		}
	}
	recs, _ := store.ListTraffic(context.Background(), "run_test_1", 10)
	if len(recs) != 2 {
		t.Fatalf("expected 2 recorded traffic entries, got %d", len(recs))
	}
}

func TestToolBoxHTTPProbeGuardrailsAndMail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	store := db.NewMemStore()
	guard := guardrails.New(guardrails.Policy{
		Authorized:   true,
		AllowedHosts: []string{strings.TrimPrefix(srv.URL, "http://")},
		MaxRequests:  10,
		MaxQPS:       100,
		Dye:          guardrails.DyeConfig{Enabled: true, RunID: "run_probe"},
	})

	tb := NewToolBox(ToolBoxConfig{
		Guard:         guard,
		Store:         store,
		BaseTransport: srv.Client().Transport,
		Meta:          recorder.Meta{ProjectID: "p1", RunID: "run_probe"},
	})

	// Repeat=3 probe.
	raw, err := tb.Execute(context.Background(), "int_1", "http_probe", `{"method":"POST","url":"`+srv.URL+`/reg","body":"{\"email\":\"a@b.com\"}","repeat":3}`)
	if err != nil {
		t.Fatalf("http_probe failed: %v", err)
	}
	var probeRes httpProbeResult
	if err := json.Unmarshal([]byte(raw), &probeRes); err != nil {
		t.Fatalf("unmarshal probeRes: %v", err)
	}
	if len(probeRes.Attempts) != 3 {
		t.Fatalf("expected 3 attempts, got %d", len(probeRes.Attempts))
	}
	for _, a := range probeRes.Attempts {
		if a.StatusCode != 201 || a.TrafficID == "" {
			t.Fatalf("unexpected attempt: %+v", a)
		}
	}

	// Out-of-scope host is blocked by Guard.
	outOfScopeRaw, err := tb.Execute(context.Background(), "int_1", "http_probe", `{"method":"GET","url":"http://evil.invalid/steal"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(outOfScopeRaw, "outside allowed_hosts") {
		t.Fatalf("expected guardrails scope error, got %s", outOfScopeRaw)
	}

	// Mail tools when unconfigured return clear message.
	mailOut, err := tb.Execute(context.Background(), "int_1", "mail_allocate", `{}`)
	if err != nil || !strings.Contains(mailOut, `"configured":false`) {
		t.Fatalf("expected unconfigured mail message, got %q err=%v", mailOut, err)
	}

	// Mail tools when configured.
	tbWithMail := NewToolBox(ToolBoxConfig{
		Guard:       guard,
		Store:       store,
		MailChannel: &stubMailChannel{email: "gp_test_1@mail.local", code: "839201"},
	})
	allocOut, err := tbWithMail.Execute(context.Background(), "int_1", "mail_allocate", `{"prefix":"reg"}`)
	if err != nil || !strings.Contains(allocOut, "gp_test_1@mail.local") {
		t.Fatalf("unexpected mail_allocate output: %s err=%v", allocOut, err)
	}
	waitOut, err := tbWithMail.Execute(context.Background(), "int_1", "mail_wait_code", `{"recipient":"gp_test_1@mail.local","timeout_seconds":5}`)
	if err != nil || !strings.Contains(waitOut, "839201") {
		t.Fatalf("unexpected mail_wait_code output: %s err=%v", waitOut, err)
	}
}

type stubMailChannel struct {
	email string
	code  string
}

func (s *stubMailChannel) AllocateIdentity(_ context.Context, _ string) (string, error) {
	return s.email, nil
}

func (s *stubMailChannel) WaitForCode(_ context.Context, recipient string, _ time.Duration) (mail.Message, error) {
	return mail.Message{
		ID:            "m1",
		To:            recipient,
		From:          "noreply@target.local",
		Subject:       "Verify",
		Body:          "Your code is " + s.code,
		ExtractedCode: s.code,
		ReceivedAt:    time.Now().UTC(),
	}, nil
}

func (s *stubMailChannel) Release(_ string) {}
