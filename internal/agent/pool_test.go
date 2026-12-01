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
)

func TestOpenAIReasoningEffortAndDefaultMaxTokens(t *testing.T) {
	var mu sync.Mutex
	var payloads []map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var p map[string]any
		_ = json.Unmarshal(body, &p)
		mu.Lock()
		payloads = append(payloads, p)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "ok"}}],
			"usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}
		}`))
	}))
	defer srv.Close()

	// 1. Default max_tokens = 0 (omitted on OpenAI), thinking enabled with effort="max" -> mapped to "high"
	c1, err := NewLLMClient(LLMConfig{
		Provider:        ProviderOpenAI,
		BaseURL:         srv.URL,
		APIKey:          "sk-test-1234567890",
		Model:           "o3-mini",
		ThinkingEnabled: true,
		ReasoningEffort: ReasoningEffortMax,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient c1: %v", err)
	}
	if _, err := c1.ChatWithTools(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("c1 ChatWithTools: %v", err)
	}

	// 2. Default mode (do not send) -> reasoning_effort & max_tokens both omitted
	c2, err := NewLLMClient(LLMConfig{
		Provider:        ProviderOpenAI,
		BaseURL:         srv.URL,
		APIKey:          "sk-test-1234567890",
		Model:           "gpt-4o",
		ThinkingEnabled: false,
		ReasoningEffort: ReasoningEffortDefault,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient c2: %v", err)
	}
	if _, err := c2.ChatWithTools(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("c2 ChatWithTools: %v", err)
	}

	// 3. Explicit max_tokens=32768 + off mode -> max_tokens sent, reasoning_effort omitted
	c3, err := NewLLMClient(LLMConfig{
		Provider:        ProviderOpenAI,
		BaseURL:         srv.URL,
		APIKey:          "sk-test-1234567890",
		Model:           "gpt-4o",
		MaxTokens:       32768,
		ThinkingEnabled: false,
		ReasoningEffort: ReasoningEffortOff,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient c3: %v", err)
	}
	if _, err := c3.ChatWithTools(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("c3 ChatWithTools: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(payloads) != 3 {
		t.Fatalf("expected 3 payloads, got %d", len(payloads))
	}
	if _, exists := payloads[0]["max_tokens"]; exists {
		t.Fatalf("expected max_tokens omitted when MaxTokens=0, got %v", payloads[0]["max_tokens"])
	}
	if got := payloads[0]["reasoning_effort"]; got != "high" {
		t.Fatalf("expected reasoning_effort=high for max effort, got %v", got)
	}
	if _, exists := payloads[1]["reasoning_effort"]; exists {
		t.Fatalf("expected reasoning_effort omitted for default mode, got %v", payloads[1]["reasoning_effort"])
	}
	if got := int(payloads[2]["max_tokens"].(float64)); got != 32768 {
		t.Fatalf("expected explicit max_tokens=32768, got %d", got)
	}
	if _, exists := payloads[2]["reasoning_effort"]; exists {
		t.Fatalf("expected reasoning_effort omitted for off mode, got %v", payloads[2]["reasoning_effort"])
	}
}

func TestEinoConnectAndEmptyResponseRetry(t *testing.T) {
	t.Run("connect transient retry recovers on 3rd attempt", func(t *testing.T) {
		var attempts int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts++
			if attempts <= 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"message":"503 service unavailable"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"recovered"}}]}`))
		}))
		defer srv.Close()

		c, err := NewEinoChatClient(LLMConfig{
			Provider: ProviderOpenAI,
			BaseURL:  srv.URL,
			APIKey:   "sk-test-1234567890",
			Model:    "gpt-4o",
		}, srv.Client())
		if err != nil {
			t.Fatalf("NewEinoChatClient: %v", err)
		}
		c.retryBackoff = 1 * time.Millisecond

		resp, err := c.ChatWithTools(context.Background(), ChatRequest{
			Messages: []Message{{Role: "user", Content: "ping"}},
		})
		if err != nil {
			t.Fatalf("expected recovery after transient retries, got err: %v", err)
		}
		if resp.Content != "recovered" || attempts != 3 {
			t.Fatalf("expected content=recovered in 3 attempts, got content=%q attempts=%d", resp.Content, attempts)
		}
	})

	t.Run("auth 401 does not waste connect retries", func(t *testing.T) {
		var attempts int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts++
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid_api_key"}}`))
		}))
		defer srv.Close()

		c, err := NewEinoChatClient(LLMConfig{
			Provider: ProviderOpenAI,
			BaseURL:  srv.URL,
			APIKey:   "sk-bad-key",
			Model:    "gpt-4o",
		}, srv.Client())
		if err != nil {
			t.Fatalf("NewEinoChatClient: %v", err)
		}
		c.retryBackoff = 1 * time.Millisecond

		_, err = c.ChatWithTools(context.Background(), ChatRequest{
			Messages: []Message{{Role: "user", Content: "ping"}},
		})
		if err == nil {
			t.Fatalf("expected 401 error")
		}
		if attempts != 1 {
			t.Fatalf("expected 1 attempt for 401 auth error, got %d", attempts)
		}
	})

	t.Run("empty response retry recovers on 3rd attempt", func(t *testing.T) {
		var attempts int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			attempts++
			w.Header().Set("Content-Type", "application/json")
			if attempts <= 2 {
				_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":""}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"non-empty"}}]}`))
		}))
		defer srv.Close()

		c, err := NewEinoChatClient(LLMConfig{
			Provider: ProviderOpenAI,
			BaseURL:  srv.URL,
			APIKey:   "sk-test-1234567890",
			Model:    "gpt-4o",
		}, srv.Client())
		if err != nil {
			t.Fatalf("NewEinoChatClient: %v", err)
		}
		c.retryBackoff = 1 * time.Millisecond

		resp, err := c.ChatWithTools(context.Background(), ChatRequest{
			Messages: []Message{{Role: "user", Content: "hello"}},
		})
		if err != nil {
			t.Fatalf("expected recovery after empty response retries, got err: %v", err)
		}
		if resp.Content != "non-empty" || attempts != 3 {
			t.Fatalf("expected content=non-empty in 3 attempts, got content=%q attempts=%d", resp.Content, attempts)
		}
	})
}

func TestAnthropicThinkingBudgetClampingAndDefaultMaxTokens(t *testing.T) {
	var mu sync.Mutex
	var payloads []map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var p map[string]any
		_ = json.Unmarshal(body, &p)
		mu.Lock()
		payloads = append(payloads, p)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "msg_1",
			"stop_reason": "end_turn",
			"content": [
				{"type": "thinking", "text": "internal thought"},
				{"type": "text", "text": "final answer"}
			],
			"usage": {"input_tokens": 25, "output_tokens": 12}
		}`))
	}))
	defer srv.Close()

	// 1. Default max_tokens=32768, effort=high -> budget_tokens=12288
	c1, err := NewLLMClient(LLMConfig{
		Provider:        ProviderAnthropic,
		BaseURL:         srv.URL,
		APIKey:          "sk-ant-1234567890",
		Model:           "claude-3-7-sonnet-latest",
		ThinkingEnabled: true,
		ReasoningEffort: ReasoningEffortHigh,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient c1: %v", err)
	}
	resp, err := c1.ChatWithTools(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "analyze"}},
	})
	if err != nil {
		t.Fatalf("c1 ChatWithTools: %v", err)
	}
	if resp.Content != "final answer" {
		t.Fatalf("expected only text content, got %q", resp.Content)
	}

	// 2. effort=max (24576) with explicit max_tokens=16384 -> clamped to 16384 - 1024 = 15360
	c2, err := NewLLMClient(LLMConfig{
		Provider:        ProviderAnthropic,
		BaseURL:         srv.URL,
		APIKey:          "sk-ant-1234567890",
		Model:           "claude-3-7-sonnet-latest",
		MaxTokens:       16384,
		ThinkingEnabled: true,
		ReasoningEffort: ReasoningEffortMax,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient c2: %v", err)
	}
	if _, err := c2.ChatWithTools(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "analyze deeply"}},
	}); err != nil {
		t.Fatalf("c2 ChatWithTools: %v", err)
	}

	// 3. effort=default -> thinking field completely omitted from payload
	c3, err := NewLLMClient(LLMConfig{
		Provider:        ProviderAnthropic,
		BaseURL:         srv.URL,
		APIKey:          "sk-ant-1234567890",
		Model:           "claude-3-7-sonnet-latest",
		ReasoningEffort: ReasoningEffortDefault,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient c3: %v", err)
	}
	if _, err := c3.ChatWithTools(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "default mode"}},
	}); err != nil {
		t.Fatalf("c3 ChatWithTools: %v", err)
	}

	// 4. effort=off -> explicitly sends thinking: {type: "disabled"}
	c4, err := NewLLMClient(LLMConfig{
		Provider:        ProviderAnthropic,
		BaseURL:         srv.URL,
		APIKey:          "sk-ant-1234567890",
		Model:           "claude-3-7-sonnet-latest",
		ReasoningEffort: ReasoningEffortOff,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewLLMClient c4: %v", err)
	}
	if _, err := c4.ChatWithTools(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "off mode"}},
	}); err != nil {
		t.Fatalf("c4 ChatWithTools: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(payloads) != 4 {
		t.Fatalf("expected 4 payloads, got %d", len(payloads))
	}
	if got := int(payloads[0]["max_tokens"].(float64)); got != 32768 {
		t.Fatalf("expected default max_tokens=32768, got %d", got)
	}
	t0 := payloads[0]["thinking"].(map[string]any)
	if t0["type"] != "enabled" || int(t0["budget_tokens"].(float64)) != 12288 {
		t.Fatalf("unexpected thinking block for high: %+v", t0)
	}
	t1 := payloads[1]["thinking"].(map[string]any)
	if int(t1["budget_tokens"].(float64)) != 15360 {
		t.Fatalf("expected clamped budget_tokens=15360 for max with max_tokens=16384, got %+v", t1)
	}
	if _, exists := payloads[2]["thinking"]; exists {
		t.Fatalf("expected thinking field omitted for default mode, got %+v", payloads[2]["thinking"])
	}
	t3, ok := payloads[3]["thinking"].(map[string]any)
	if !ok || t3["type"] != "disabled" {
		t.Fatalf("expected thinking={type:disabled} for off mode, got %+v", payloads[3]["thinking"])
	}
}

func TestLLMPoolRoleOverrideFailoverAndUsage(t *testing.T) {
	// 1. Failing primary planner endpoint (returns 429)
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limit exceeded"}}`))
	}))
	defer failSrv.Close()

	// 2. Healthy OpenAI worker endpoint
	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "worker-ok"}}],
			"usage": {"prompt_tokens": 100, "completion_tokens": 50, "total_tokens": 150}
		}`))
	}))
	defer workerSrv.Close()

	// 3. Healthy Anthropic fallback endpoint
	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "msg_fb",
			"stop_reason": "end_turn",
			"content": [{"type": "text", "text": "fallback-ok"}],
			"usage": {"input_tokens": 200, "output_tokens": 80}
		}`))
	}))
	defer fallbackSrv.Close()

	pool := NewLLMPool()
	pool.SetCooldownDuration(30 * time.Second)

	_, err := pool.UpsertProfile(LLMProfile{
		ID:       "planner-429",
		Name:     "Planner Primary",
		Provider: ProviderOpenAI,
		BaseURL:  failSrv.URL,
		APIKey:   "sk-planner-123456789",
		Model:    "gpt-4o",
		Enabled:  true,
		Priority: 1,
	})
	if err != nil {
		t.Fatalf("upsert planner-429: %v", err)
	}
	_, err = pool.UpsertProfile(LLMProfile{
		ID:       "worker-fast",
		Name:     "Worker Fast",
		Provider: ProviderOpenAI,
		BaseURL:  workerSrv.URL,
		APIKey:   "sk-worker-123456789",
		Model:    "gpt-4o-mini",
		Enabled:  true,
		Priority: 2,
	})
	if err != nil {
		t.Fatalf("upsert worker-fast: %v", err)
	}
	_, err = pool.UpsertProfile(LLMProfile{
		ID:       "fallback-claude",
		Name:     "Fallback Claude",
		Provider: ProviderAnthropic,
		BaseURL:  fallbackSrv.URL,
		APIKey:   "sk-ant-fallback-123456",
		Model:    "claude-3-7-sonnet-latest",
		Enabled:  true,
		Priority: 3,
	})
	if err != nil {
		t.Fatalf("upsert fallback-claude: %v", err)
	}

	pool.SetRouting(LLMRouting{
		DefaultChain:     []string{"fallback-claude", "worker-fast"},
		PlannerProfileID: "planner-429",
		WorkerProfileID:  "worker-fast",
	})

	// Planner call: planner-429 returns 429 -> fails over to fallback-claude!
	var failFrom, failTo string
	resp, used, err := pool.ChatForRole(context.Background(), RolePlanner, nil, "", ChatRequest{
		Messages: []Message{{Role: "user", Content: "plan"}},
	}, func(from, to LLMProfile, _ error) {
		failFrom = from.ID
		failTo = to.ID
	})
	if err != nil {
		t.Fatalf("ChatForRole planner failed: %v", err)
	}
	if resp.Content != "fallback-ok" || used.ID != "fallback-claude" {
		t.Fatalf("expected fallback-claude response, got content=%q used=%q", resp.Content, used.ID)
	}
	if failFrom != "planner-429" || failTo != "fallback-claude" {
		t.Fatalf("expected failover callback planner-429 -> fallback-claude, got %q -> %q", failFrom, failTo)
	}

	// Verify planner-429 is marked unhealthy with cooldown
	p429, ok := pool.GetProfile("planner-429")
	if !ok || p429.Healthy || p429.CooldownUntil == nil || !strings.Contains(p429.LastError, "429") {
		t.Fatalf("expected planner-429 unhealthy with cooldown, got %+v", p429)
	}

	// Worker call: routes directly to worker-fast
	wResp, wUsed, err := pool.ChatForRole(context.Background(), RoleWorker, nil, "", ChatRequest{
		Messages: []Message{{Role: "user", Content: "work"}},
	}, nil)
	if err != nil {
		t.Fatalf("ChatForRole worker failed: %v", err)
	}
	if wResp.Content != "worker-ok" || wUsed.ID != "worker-fast" {
		t.Fatalf("expected worker-fast response, got content=%q used=%q", wResp.Content, wUsed.ID)
	}

	// Verify usage stats across OpenAI + Anthropic + failed call
	usage := pool.GetUsage()
	if usage.Total.Requests != 3 || usage.Total.FailedRequests != 1 {
		t.Fatalf("expected 3 total requests & 1 failed, got %+v", usage.Total)
	}
	if usage.Total.PromptTokens != 300 || usage.Total.CompletionTokens != 130 || usage.Total.TotalTokens != 430 {
		t.Fatalf("unexpected total tokens: %+v", usage.Total)
	}
	if len(usage.ByModel) != 3 || len(usage.ByRole) != 2 {
		t.Fatalf("unexpected breakdown lengths: by_model=%d by_role=%d", len(usage.ByModel), len(usage.ByRole))
	}
}

func TestAgentToolAndSkillRegistries(t *testing.T) {
	agents := NewAgentRegistry()
	if len(agents.ListAgents()) != 5 {
		t.Fatalf("expected 5 built-in agents, got %d", len(agents.ListAgents()))
	}

	tools := NewToolRegistry()
	if len(tools.ListTools()) != 38 {
		t.Fatalf("expected 38 built-in tools (10 worker + 9 planner + 4 mainagent + 13 shared domain + 2 deferred discovery), got %d", len(tools.ListTools()))
	}
	tools.SetToolEnabled("mail_allocate", false)
	tb := NewToolBox(ToolBoxConfig{ToolRegistry: tools})
	if _, err := tb.Execute(context.Background(), "int_1", "mail_allocate", `{}`); err == nil {
		t.Fatal("expected error executing disabled tool")
	}

	skills := NewSkillRegistry()
	if len(skills.ListSkills()) != 8 {
		t.Fatalf("expected 8 built-in skills, got %d", len(skills.ListSkills()))
	}
	if err := skills.DeleteSkill("multi_entry_recon"); err == nil {
		t.Fatal("expected deleting builtin skill to fail")
	}
	custom, err := skills.CreateSkill(SkillSpec{
		Name:    "自定义短信轰炸检测",
		Content: "检测同一手机号 60 秒内发送频率限制。",
		Enabled: true,
	})
	if err != nil || custom.Builtin {
		t.Fatalf("CreateSkill failed: %+v err=%v", custom, err)
	}
	if !strings.Contains(skills.BuildPromptAppendix(), "自定义短信轰炸检测") {
		t.Fatal("expected enabled custom skill in BuildPromptAppendix")
	}
	if err := skills.DeleteSkill(custom.ID); err != nil {
		t.Fatalf("DeleteSkill custom failed: %v", err)
	}
}

func TestLLMProfilePerProfileProxyRouting(t *testing.T) {
	var proxyHits int
	var mu sync.Mutex
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		proxyHits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "via-profile-proxy"}}],
			"usage": {"prompt_tokens": 12, "completion_tokens": 6, "total_tokens": 18}
		}`))
	}))
	defer proxySrv.Close()

	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{"finish_reason": "stop", "message": {"role": "assistant", "content": "via-direct"}}],
			"usage": {"prompt_tokens": 8, "completion_tokens": 4, "total_tokens": 12}
		}`))
	}))
	defer directSrv.Close()

	pool := NewLLMPool()
	pool.SetNoProxy("localhost")

	_, err := pool.UpsertProfile(LLMProfile{
		ID:       "proxied-llm",
		Name:     "Proxied LLM",
		Provider: ProviderOpenAI,
		BaseURL:  "http://remote-llm.example.test/v1",
		APIKey:   "sk-proxied-1234567890",
		ProxyURL: proxySrv.URL,
		Model:    "gpt-4o",
		Enabled:  true,
		Priority: 1,
	})
	if err != nil {
		t.Fatalf("upsert proxied-llm: %v", err)
	}
	_, err = pool.UpsertProfile(LLMProfile{
		ID:       "direct-llm",
		Name:     "Direct LLM",
		Provider: ProviderOpenAI,
		BaseURL:  directSrv.URL,
		APIKey:   "sk-direct-1234567890",
		Model:    "gpt-4o-mini",
		Enabled:  true,
		Priority: 2,
	})
	if err != nil {
		t.Fatalf("upsert direct-llm: %v", err)
	}

	// TestProfile uses the profile's own ProxyURL
	if err := pool.TestProfile(context.Background(), "proxied-llm"); err != nil {
		t.Fatalf("TestProfile proxied-llm failed: %v", err)
	}
	// ChatForRole targeting proxied-llm also routes through its own ProxyURL
	resp, used, err := pool.ChatForRole(context.Background(), RolePlanner, nil, "proxied-llm", ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatalf("ChatForRole proxied-llm failed: %v", err)
	}
	if resp.Content != "via-profile-proxy" || used.ID != "proxied-llm" {
		t.Fatalf("unexpected proxied response: content=%q used=%q", resp.Content, used.ID)
	}
	mu.Lock()
	hits := proxyHits
	mu.Unlock()
	if hits != 2 {
		t.Fatalf("expected 2 proxy hits (TestProfile + ChatForRole), got %d", hits)
	}

	// ChatForRole targeting direct-llm connects directly without using proxied-llm's proxy
	resp2, used2, err := pool.ChatForRole(context.Background(), RoleWorker, nil, "direct-llm", ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatalf("ChatForRole direct-llm failed: %v", err)
	}
	if resp2.Content != "via-direct" || used2.ID != "direct-llm" {
		t.Fatalf("unexpected direct response: content=%q used=%q", resp2.Content, used2.ID)
	}
}
