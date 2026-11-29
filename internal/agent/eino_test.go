package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/recorder"
)

func TestEinoOpenAIStreamingToolCallingAndCallbacks(t *testing.T) {
	var seenStream bool
	var seenTools int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		if s, ok := payload["stream"].(bool); ok {
			seenStream = s
		}
		if tools, ok := payload["tools"].([]any); ok {
			seenTools = len(tools)
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		frames := []string{
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"o3-mini","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"先分析目标入口"},"finish_reason":null}]}`,
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"o3-mini","choices":[{"index":0,"delta":{"content":"准备抓取"},"finish_reason":null}]}`,
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"o3-mini","choices":[{"index":0,"delta":{"content":"页面与脚本"},"finish_reason":null}]}`,
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"o3-mini","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_stream_1","type":"function","function":{"name":"fetch_page_and_js","arguments":"{\"url\":"}}]},"finish_reason":null}]}`,
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"o3-mini","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"https://target.local/reg\"}"}}]},"finish_reason":"tool_calls"}]}`,
			`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"o3-mini","choices":[],"usage":{"prompt_tokens":42,"completion_tokens":18,"total_tokens":60}}`,
		}
		for _, f := range frames {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", f)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	client, err := NewEinoChatClient(LLMConfig{
		Provider:        ProviderOpenAI,
		BaseURL:         srv.URL,
		APIKey:          "sk-eino-openai-test",
		Model:           "o3-mini",
		ThinkingEnabled: true,
		ReasoningEffort: ReasoningEffortHigh,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewEinoChatClient: %v", err)
	}

	var deltaMu sync.Mutex
	deltas := map[string]string{}
	resp, err := client.ChatWithTools(context.Background(), ChatRequest{
		SystemPrompt: "你是红队安全探测助手",
		Messages:     []Message{{Role: "user", Content: "请探测 https://target.local/reg"}},
		Tools: []ToolDefinition{
			{
				Name:        "fetch_page_and_js",
				Description: "抓取页面并解析 JS",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"url": map[string]any{"type": "string"},
					},
					"required": []string{"url"},
				},
			},
		},
		OnStreamDelta: func(kind, delta string) {
			deltaMu.Lock()
			deltas[kind] += delta
			deltaMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("ChatWithTools streaming failed: %v", err)
	}

	if !seenStream {
		t.Fatalf("expected Eino OpenAI client to use streaming (stream=true)")
	}
	if seenTools != 1 {
		t.Fatalf("expected 1 bound tool, got %d", seenTools)
	}
	if resp.Content != "准备抓取页面与脚本" {
		t.Fatalf("unexpected aggregated content: %q", resp.Content)
	}
	if resp.ReasoningContent != "先分析目标入口" {
		t.Fatalf("unexpected reasoning content: %q", resp.ReasoningContent)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "call_stream_1" || resp.ToolCalls[0].Name != "fetch_page_and_js" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.ToolCalls[0].Arguments != `{"url":"https://target.local/reg"}` {
		t.Fatalf("unexpected concatenated tool arguments: %q", resp.ToolCalls[0].Arguments)
	}
	if resp.Usage.PromptTokens != 42 || resp.Usage.CompletionTokens != 18 || resp.Usage.TotalTokens != 60 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}

	deltaMu.Lock()
	if deltas["text"] != "准备抓取页面与脚本" || deltas["reasoning"] != "先分析目标入口" || !strings.Contains(deltas["tool_call"], "fetch_page_and_js") {
		t.Fatalf("unexpected stream deltas: %+v", deltas)
	}
	deltaMu.Unlock()

	snap := client.UsageTracker().Snapshot()
	if snap.Requests != 1 || snap.PromptTokens != 42 || snap.CompletionTokens != 18 || snap.TotalTokens != 60 {
		t.Fatalf("unexpected callback usage tracker snapshot: %+v", snap)
	}
}

func TestEinoClaudeStreamingThinkingToolCallingAndCallbacks(t *testing.T) {
	var seenPath string
	var seenStream bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		if s, ok := payload["stream"].(bool); ok {
			seenStream = s
		}

		w.Header().Set("Content-Type", "text/event-stream")
		events := []struct {
			name string
			data string
		}{
			{"message_start", `{"type":"message_start","message":{"id":"msg_eino_1","type":"message","role":"assistant","model":"claude-3-7-sonnet-latest","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":55,"output_tokens":0}}}`},
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"评估注册频率限制"}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":0}`},
			{"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"开始发送探测请求"}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":1}`},
			{"content_block_start", `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_eino_1","name":"http_probe","input":{}}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"method\":\"POST\","}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"url\":\"https://target.local/api/reg\"}"}}`},
			{"content_block_stop", `{"type":"content_block_stop","index":2}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":25}}`},
			{"message_stop", `{"type":"message_stop"}`},
		}
		for _, ev := range events {
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, ev.data)
		}
	}))
	defer srv.Close()

	// Include trailing /v1 in BaseURL to verify we don't double-append /v1/v1/messages.
	client, err := NewEinoChatClient(LLMConfig{
		Provider:        ProviderAnthropic,
		BaseURL:         srv.URL + "/v1",
		APIKey:          "sk-ant-eino-test",
		Model:           "claude-3-7-sonnet-latest",
		ThinkingEnabled: true,
		ReasoningEffort: ReasoningEffortMedium,
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewEinoChatClient claude: %v", err)
	}

	var deltaMu sync.Mutex
	deltas := map[string]string{}
	resp, err := client.ChatWithTools(context.Background(), ChatRequest{
		SystemPrompt: "你是红队测试助手",
		Messages:     []Message{{Role: "user", Content: "探测注册接口"}},
		Tools: []ToolDefinition{
			{
				Name:        "http_probe",
				Description: "发送受控 HTTP 探测请求",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"method": map[string]any{"type": "string"},
						"url":    map[string]any{"type": "string"},
					},
				},
			},
		},
		OnStreamDelta: func(kind, delta string) {
			deltaMu.Lock()
			deltas[kind] += delta
			deltaMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("Claude ChatWithTools streaming failed: %v", err)
	}

	if seenPath != "/v1/messages" {
		t.Fatalf("expected /v1/messages, got %q", seenPath)
	}
	if !seenStream {
		t.Fatalf("expected Eino Claude client to use streaming (stream=true)")
	}
	if resp.Content != "开始发送探测请求" {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
	if resp.ReasoningContent != "评估注册频率限制" {
		t.Fatalf("unexpected reasoning content: %q", resp.ReasoningContent)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "toolu_eino_1" || resp.ToolCalls[0].Name != "http_probe" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.Usage.PromptTokens != 55 || resp.Usage.CompletionTokens != 25 || resp.Usage.TotalTokens != 80 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}

	deltaMu.Lock()
	if deltas["text"] != "开始发送探测请求" || deltas["reasoning"] != "评估注册频率限制" {
		t.Fatalf("unexpected stream deltas: %+v", deltas)
	}
	deltaMu.Unlock()

	snap := client.UsageTracker().Snapshot()
	if snap.Requests != 1 || snap.PromptTokens != 55 || snap.CompletionTokens != 25 || snap.TotalTokens != 80 {
		t.Fatalf("unexpected callback usage tracker snapshot: %+v", snap)
	}
}

func TestEinoPerProfileProxyRouting(t *testing.T) {
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"cmpl-proxy\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"proxied-sse-ok\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\ndata: [DONE]\n\n")
	}))
	defer proxySrv.Close()

	client, err := NewLLMClientWithProxy(LLMConfig{
		Provider: ProviderOpenAI,
		BaseURL:  "http://remote-eino.example.test/v1",
		APIKey:   "sk-proxy-eino-test",
		ProxyURL: proxySrv.URL,
		Model:    "gpt-4o",
	}, "", "localhost")
	if err != nil {
		t.Fatalf("NewLLMClientWithProxy: %v", err)
	}

	resp, err := client.ChatWithTools(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "ping via proxy"}},
	})
	if err != nil {
		t.Fatalf("ChatWithTools via proxy failed: %v", err)
	}
	if resp.Content != "proxied-sse-ok" {
		t.Fatalf("expected proxied-sse-ok, got %q", resp.Content)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected 1 proxy hit, got %d", proxyHits.Load())
	}
}

func TestEinoToolAdapterWrappingToolBox(t *testing.T) {
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer targetSrv.Close()

	reg := NewToolRegistry()
	var hookIntent, hookTool string
	blockTool := false

	guard := guardrails.New(guardrails.Policy{
		Authorized:   true,
		AllowedHosts: []string{strings.TrimPrefix(targetSrv.URL, "http://")},
		MaxRequests:  10,
		MaxQPS:       100,
	})

	tb := NewToolBox(ToolBoxConfig{
		Guard:         guard,
		Store:         db.NewMemStore(),
		BaseTransport: targetSrv.Client().Transport,
		Meta:          recorder.Meta{ProjectID: "p1", RunID: "run_eino_tool"},
		ToolRegistry:  reg,
		PreExecuteHook: func(_ context.Context, intentID, toolName, _ string) error {
			hookIntent = intentID
			hookTool = toolName
			if blockTool {
				return errors.New("custody_blocked: 高危操作需人工审批")
			}
			return nil
		},
	})

	einoTools, infos, err := NewEinoToolsFromToolBox(tb, "intent_default")
	if err != nil {
		t.Fatalf("NewEinoToolsFromToolBox: %v", err)
	}
	if len(einoTools) == 0 || len(einoTools) != len(infos) {
		t.Fatalf("expected matching non-empty eino tools and infos, got %d vs %d", len(einoTools), len(infos))
	}

	var httpProbeTool *ToolBoxEinoTool
	for _, et := range einoTools {
		info, err := et.Info(context.Background())
		if err != nil {
			t.Fatalf("tool.Info failed: %v", err)
		}
		if info.Name == "http_probe" {
			httpProbeTool = et.(*ToolBoxEinoTool)
			break
		}
	}
	if httpProbeTool == nil {
		t.Fatalf("expected http_probe in adapted eino tools")
	}

	// 1. Allowed execution increments call_count and passes dynamic intentID to PreExecuteHook.
	ctx := WithToolIntentID(context.Background(), "intent_dynamic_42")
	out, err := httpProbeTool.InvokableRun(ctx, `{"method":"GET","url":"`+targetSrv.URL+`/health"}`)
	if err != nil {
		t.Fatalf("InvokableRun failed: %v", err)
	}
	if !strings.Contains(out, `"status_code":200`) {
		t.Fatalf("unexpected http_probe output: %s", out)
	}
	if hookIntent != "intent_dynamic_42" || hookTool != "http_probe" {
		t.Fatalf("expected PreExecuteHook(intent_dynamic_42, http_probe), got (%q, %q)", hookIntent, hookTool)
	}

	var probeCallCount int64
	for _, spec := range reg.ListTools() {
		if spec.Name == "http_probe" {
			probeCallCount = spec.CallCount
			break
		}
	}
	if probeCallCount != 1 {
		t.Fatalf("expected http_probe call_count=1, got %d", probeCallCount)
	}

	// 2. Intercept/Custody block in PreExecuteHook is preserved through InvokableRun.
	blockTool = true
	if _, err := httpProbeTool.InvokableRun(ctx, `{"method":"POST","url":"`+targetSrv.URL+`/danger"}`); err == nil || !strings.Contains(err.Error(), "custody_blocked") {
		t.Fatalf("expected custody_blocked error from PreExecuteHook, got %v", err)
	}
}

func TestLLMPoolSmartErrorClassification(t *testing.T) {
	// Unit checks for ClassifyLLMError.
	cases := []struct {
		err  error
		want LLMErrorClass
	}{
		{errors.New("openai stream failed: status code: 429, rate limit exceeded"), ErrClassTransient},
		{errors.New("anthropic stream failed: 500 Internal Server Error"), ErrClassTransient},
		{errors.New("anthropic stream failed: 529 overloaded_error"), ErrClassTransient},
		{io.ErrUnexpectedEOF, ErrClassTransient},
		{errors.New("openai stream failed: status code: 401, invalid_api_key"), ErrClassAuthOrQuota},
		{errors.New("openai stream failed: status code: 403 forbidden"), ErrClassAuthOrQuota},
		{errors.New("openai stream failed: status code: 429, insufficient_quota"), ErrClassAuthOrQuota},
		{errors.New("openai stream failed: status code: 400, invalid_request_error: invalid schema"), ErrClassBadRequest},
	}
	for _, tc := range cases {
		if got := ClassifyLLMError(tc.err); got != tc.want {
			t.Fatalf("ClassifyLLMError(%q) = %q, want %q", tc.err, got, tc.want)
		}
	}

	// 1. 401 Auth error -> immediate cooldown + failover to backup.
	srv401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid_api_key"}}`))
	}))
	defer srv401.Close()

	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"backup-ok"}}],"usage":{"prompt_tokens":5,"completion_tokens":5,"total_tokens":10}}`))
	}))
	defer srvOK.Close()

	poolAuth := NewLLMPool()
	poolAuth.SetTransientBackoff(1 * time.Millisecond)
	_, _ = poolAuth.UpsertProfile(LLMProfile{ID: "bad-key", Provider: ProviderOpenAI, BaseURL: srv401.URL, APIKey: "sk-bad", Model: "gpt-4o", Enabled: true, Priority: 1})
	_, _ = poolAuth.UpsertProfile(LLMProfile{ID: "good-key", Provider: ProviderOpenAI, BaseURL: srvOK.URL, APIKey: "sk-good", Model: "gpt-4o", Enabled: true, Priority: 2})
	poolAuth.SetRouting(LLMRouting{DefaultChain: []string{"bad-key", "good-key"}, ActiveProfileID: "bad-key"})

	resp, used, err := poolAuth.ChatForRole(context.Background(), RoleWorker, nil, "", ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil || used.ID != "good-key" || resp.Content != "backup-ok" {
		t.Fatalf("expected 401 immediate failover to good-key, got used=%s content=%q err=%v", used.ID, resp.Content, err)
	}
	if pBad, _ := poolAuth.GetProfile("bad-key"); pBad.Healthy || pBad.CooldownUntil == nil {
		t.Fatalf("expected 401 profile in cooldown, got %+v", pBad)
	}

	// 2. 400 Bad Request -> fast-fail on same-protocol fallback (do NOT burn through second OpenAI profile).
	var secondOpenAIHits atomic.Int32
	srv400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"invalid schema in tools"}}`))
	}))
	defer srv400.Close()

	srvOpenAI2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secondOpenAIHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"should-not-hit"}}]}`))
	}))
	defer srvOpenAI2.Close()

	pool400 := NewLLMPool()
	_, _ = pool400.UpsertProfile(LLMProfile{ID: "oa-1", Provider: ProviderOpenAI, BaseURL: srv400.URL, APIKey: "sk-1", Model: "gpt-4o", Enabled: true, Priority: 1})
	_, _ = pool400.UpsertProfile(LLMProfile{ID: "oa-2", Provider: ProviderOpenAI, BaseURL: srvOpenAI2.URL, APIKey: "sk-2", Model: "gpt-4o-mini", Enabled: true, Priority: 2})
	pool400.SetRouting(LLMRouting{DefaultChain: []string{"oa-1", "oa-2"}, ActiveProfileID: "oa-1"})

	_, _, err = pool400.ChatForRole(context.Background(), RoleWorker, nil, "", ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "bad request") {
		t.Fatalf("expected fast-fail bad request error, got %v", err)
	}
	if secondOpenAIHits.Load() != 0 {
		t.Fatalf("expected second identical-protocol OpenAI profile NOT to be hit on 400, got %d hits", secondOpenAIHits.Load())
	}
	if p1, _ := pool400.GetProfile("oa-1"); !p1.Healthy || p1.CooldownUntil != nil {
		t.Fatalf("expected 400 bad request NOT to put profile in cooldown, got %+v", p1)
	}

	// 3. 400 Bad Request on OpenAI CAN still fall back to a different provider (Anthropic), skipping oa-2.
	srvClaudeOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_cross","stop_reason":"end_turn","content":[{"type":"text","text":"claude-cross-ok"}],"usage":{"input_tokens":10,"output_tokens":5}}`))
	}))
	defer srvClaudeOK.Close()

	_, _ = pool400.UpsertProfile(LLMProfile{ID: "claude-3", Provider: ProviderAnthropic, BaseURL: srvClaudeOK.URL, APIKey: "sk-ant-3", Model: "claude-3-7-sonnet-latest", Enabled: true, Priority: 3})
	pool400.SetRouting(LLMRouting{DefaultChain: []string{"oa-1", "oa-2", "claude-3"}, ActiveProfileID: "oa-1"})

	crossResp, crossUsed, err := pool400.ChatForRole(context.Background(), RoleWorker, nil, "", ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil || crossUsed.ID != "claude-3" || crossResp.Content != "claude-cross-ok" {
		t.Fatalf("expected cross-provider fallback to claude-3, got used=%s content=%q err=%v", crossUsed.ID, crossResp.Content, err)
	}
	if secondOpenAIHits.Load() != 0 {
		t.Fatalf("expected oa-2 still skipped on cross-provider 400 failover, got %d hits", secondOpenAIHits.Load())
	}
}

func TestCompactMessagesFoldsOversizedTranscript(t *testing.T) {
	// Small transcript is untouched.
	small := []ChatMessage{
		{Role: "system", Content: "系统提示词"},
		{Role: "user", Content: "任务目标：测试注册接口频率限制"},
		{Role: "assistant", Content: "收到"},
	}
	gotSmall, didCompact := CompactMessages(small, 2000)
	if didCompact || len(gotSmall) != len(small) {
		t.Fatalf("expected small transcript not compacted, didCompact=%v len=%d", didCompact, len(gotSmall))
	}

	// Build an oversized multi-turn tool transcript.
	msgs := []ChatMessage{
		{Role: "system", Content: "你是 GatePilot 安全探索代理，严禁越权扫描。"},
		{Role: "user", Content: "任务目标：评估 https://target.local 注册风控；安全约束：仅限授权域名。"},
	}
	bigPayload := strings.Repeat(`{"endpoint":"/api/v1/register","status":200,"detail":"verbose response payload for compaction testing"}`, 12)
	for i := 1; i <= 10; i++ {
		callID := fmt.Sprintf("call_%d", i)
		msgs = append(msgs,
			ChatMessage{
				Role:    "assistant",
				Content: fmt.Sprintf("第 %d 轮探测开始", i),
				ToolCalls: []ToolCall{
					{ID: callID, Name: "http_probe", Arguments: fmt.Sprintf(`{"url":"https://target.local/step/%d"}`, i)},
				},
			},
			ChatMessage{
				Role:       "tool",
				ToolCallID: callID,
				Name:       "http_probe",
				Content:    fmt.Sprintf("step=%d %s", i, bigPayload),
			},
		)
	}

	beforeTokens := EstimateMessagesTokens(msgs)
	compacted, didCompact := CompactMessages(msgs, 1600)
	if !didCompact {
		t.Fatalf("expected oversized transcript (%d tokens) to be compacted", beforeTokens)
	}
	afterTokens := EstimateMessagesTokens(compacted)
	if afterTokens >= beforeTokens {
		t.Fatalf("expected compacted tokens (%d) < original tokens (%d)", afterTokens, beforeTokens)
	}
	if afterTokens > 1600 {
		t.Fatalf("expected compacted tokens (%d) <= budget (1600)", afterTokens)
	}

	// System prompt & initial user task/constraints must be preserved verbatim.
	if compacted[0].Role != "system" || !strings.Contains(compacted[0].Content, "严禁越权扫描") {
		t.Fatalf("system prompt not preserved: %+v", compacted[0])
	}
	if compacted[1].Role != "user" || !strings.Contains(compacted[1].Content, "安全约束：仅限授权域名") {
		t.Fatalf("initial task constraints not preserved: %+v", compacted[1])
	}

	// Structured Chinese digest must be present.
	if compacted[2].Role != "user" || !strings.Contains(compacted[2].Content, "[历史探索上下文摘要]") || !strings.Contains(compacted[2].Content, "已执行工具统计") {
		t.Fatalf("expected structured Chinese digest at index 2, got: %+v", compacted[2])
	}

	// Most recent turn must be preserved and tool messages must never be orphaned.
	last := compacted[len(compacted)-1]
	if last.Role != "tool" || last.ToolCallID != "call_10" {
		t.Fatalf("expected latest tool turn (call_10) preserved, got: %+v", last)
	}
	prev := compacted[len(compacted)-2]
	if prev.Role != "assistant" || len(prev.ToolCalls) != 1 || prev.ToolCalls[0].ID != "call_10" {
		t.Fatalf("expected matching assistant tool_call (call_10) before tool result, got: %+v", prev)
	}
}
