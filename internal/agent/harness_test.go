package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/mcp"
)

func TestToolRegistryReadOnlyMetadata(t *testing.T) {
	reg := NewToolRegistry()

	expectedReadOnly := []string{
		"list_assets",
		"list_untested_assets",
		"list_companies",
		"list_facts",
		"list_findings",
		"node_detail",
		"list_worker_traces",
		"get_worker_trace",
		"search_worker_traces",
		"query_traffic",
		"get_traffic_detail",
		"list_active_works",
		"expand_digest",
		"web_search",
		"search_extra_tools",
	}
	for _, name := range expectedReadOnly {
		spec, ok := reg.GetTool(name)
		if !ok {
			t.Fatalf("expected tool %q to be registered", name)
		}
		if !spec.ReadOnly || !reg.IsReadOnly(name) {
			t.Fatalf("expected tool %q to have ReadOnly=true", name)
		}
	}

	expectedMutating := []string{
		"http_probe",
		"fetch_page_and_js",
		"mail_allocate",
		"mail_wait_code",
		"record_asset",
		"record_fact",
		"record_finding",
		"dispatch_intent",
		"steer_work",
		"kill_work",
		"execute_extra_tool",
		"bind_finding_traffic",
		"mcp_remote_scan",
		"unknown_future_tool",
	}
	for _, name := range expectedMutating {
		if reg.IsReadOnly(name) {
			t.Fatalf("expected tool %q to be fail-closed ReadOnly=false", name)
		}
	}
}

func TestExecuteToolCallsBatchConcurrencyAndOrder(t *testing.T) {
	reg := NewToolRegistry()

	calls := []ToolCall{
		{ID: "c0", Name: "list_assets", Arguments: `{}`},
		{ID: "c1", Name: "list_facts", Arguments: `{}`},
		{ID: "c2", Name: "query_traffic", Arguments: `{}`},
		{ID: "c3", Name: "http_probe", Arguments: `{"url":"https://example.com/1"}`},
		{ID: "c4", Name: "record_fact", Arguments: `{"summary":"m2"}`},
		{ID: "c5", Name: "list_findings", Arguments: `{}`},
		{ID: "c6", Name: "list_companies", Arguments: `{}`},
	}

	// Barrier for the first 3 read-only calls: all 3 MUST enter simultaneously to proceed.
	// If they ran serially, this test would fail with a timeout.
	var roBatch1Entered atomic.Int32
	roBatch1AllIn := make(chan struct{})
	var roBatch1Once sync.Once

	var mutActive atomic.Int32
	var maxMutActive atomic.Int32
	var roBatch1Finished atomic.Int32
	var mutEvents []string
	var mu sync.Mutex

	results := ExecuteToolCallsBatch(
		context.Background(),
		calls,
		func(tc ToolCall) bool { return reg.IsReadOnly(tc.Name) },
		func(_ context.Context, tc ToolCall) string {
			switch tc.ID {
			case "c0", "c1", "c2":
				if roBatch1Entered.Add(1) == 3 {
					roBatch1Once.Do(func() { close(roBatch1AllIn) })
				}
				select {
				case <-roBatch1AllIn:
				case <-time.After(2 * time.Second):
					t.Errorf("read-only batch did not execute concurrently (timed out waiting for 3 simultaneous goroutines)")
				}
				// Finish in reverse order to verify output order preservation.
				if tc.ID == "c0" {
					time.Sleep(15 * time.Millisecond)
				} else if tc.ID == "c1" {
					time.Sleep(5 * time.Millisecond)
				}
				roBatch1Finished.Add(1)
				return "res:" + tc.ID

			case "c3", "c4":
				// Mutating calls must run strictly after read-only batch 1 finished, and strictly serially.
				if roBatch1Finished.Load() != 3 {
					t.Errorf("mutating tool %s started before prior read-only batch completed", tc.ID)
				}
				cur := mutActive.Add(1)
				for {
					prev := maxMutActive.Load()
					if cur <= prev || maxMutActive.CompareAndSwap(prev, cur) {
						break
					}
				}
				mu.Lock()
				mutEvents = append(mutEvents, "start:"+tc.ID)
				mu.Unlock()
				time.Sleep(15 * time.Millisecond)
				mu.Lock()
				mutEvents = append(mutEvents, "end:"+tc.ID)
				mu.Unlock()
				mutActive.Add(-1)
				return "res:" + tc.ID

			default:
				return "res:" + tc.ID
			}
		},
	)

	if maxMutActive.Load() != 1 {
		t.Fatalf("expected mutating calls to run strictly serially (max concurrency 1), got %d", maxMutActive.Load())
	}

	wantMutOrder := []string{"start:c3", "end:c3", "start:c4", "end:c4"}
	if strings.Join(mutEvents, ",") != strings.Join(wantMutOrder, ",") {
		t.Fatalf("mutating calls did not execute strictly serially: got %v, want %v", mutEvents, wantMutOrder)
	}

	if len(results) != len(calls) {
		t.Fatalf("expected %d results, got %d", len(calls), len(results))
	}
	for i, tc := range calls {
		want := "res:" + tc.ID
		if results[i] != want {
			t.Fatalf("result[%d] = %q, want %q (order violated)", i, results[i], want)
		}
	}
}

func TestIsContextLengthErrorAndCompactionBreaker(t *testing.T) {
	positive := []error{
		errors.New("openai api error: context_length_exceeded"),
		errors.New("anthropic 400: prompt is too long: 215000 tokens > 200000 maximum"),
		errors.New("This model's maximum context length is 128000 tokens"),
		errors.New("request failed: too many tokens in prompt"),
		errors.New("validation error: input exceeds model limit"),
	}
	for _, err := range positive {
		if !IsContextLengthError(err) {
			t.Fatalf("expected IsContextLengthError(%q) = true", err)
		}
	}

	negative := []error{
		nil,
		errors.New("connection refused"),
		errors.New("rate limit exceeded (429)"),
		errors.New("invalid api key"),
	}
	for _, err := range negative {
		if IsContextLengthError(err) {
			t.Fatalf("expected IsContextLengthError(%v) = false", err)
		}
	}

	breaker := NewCompactionBreaker(3)
	for i := 1; i <= 3; i++ {
		if !breaker.Allow() {
			t.Fatalf("expected breaker.Allow() = true before compaction %d", i)
		}
		tripped := breaker.RecordCompaction()
		if i < 3 && tripped {
			t.Fatalf("breaker should not trip on compaction %d", i)
		}
		if i == 3 && !tripped {
			t.Fatalf("breaker should trip on compaction 3")
		}
	}
	if breaker.Allow() || !breaker.Tripped() {
		t.Fatal("expected breaker to deny compaction after 3 consecutive compactions")
	}

	// Reset on clean non-compacted turn.
	breaker.RecordSuccess()
	if !breaker.Allow() || breaker.Tripped() || breaker.Count() != 0 {
		t.Fatalf("expected breaker to reset after RecordSuccess, got count=%d tripped=%v", breaker.Count(), breaker.Tripped())
	}
}

func TestCompactMessagesWithSkillsPreservesSkillsVerbatim(t *testing.T) {
	standingSkills := "## 已启用攻防技能 (Active Skills)\n### IP 伪造与频控绕过 (ip_spoof_playbook)\n1. 先用正常请求头连续调用 http_probe(repeat=5) 观察基准限流阈值。\n2. 触发限流后轮换注入 X-Forwarded-For。"

	msgs := []ChatMessage{
		{Role: "system", Content: "You are a GatePilot worker."},
		{Role: "user", Content: "测试注册接口频控防线"},
	}
	for i := 1; i <= 6; i++ {
		msgs = append(msgs,
			ChatMessage{
				Role:    "assistant",
				Content: fmt.Sprintf("第 %d 轮探测", i),
				ToolCalls: []ToolCall{
					{ID: fmt.Sprintf("call_%d", i), Name: "http_probe", Arguments: `{"url":"https://target.example/api/register"}`},
				},
			},
			ChatMessage{
				Role:       "tool",
				ToolCallID: fmt.Sprintf("call_%d", i),
				Name:       "http_probe",
				Content:    strings.Repeat(fmt.Sprintf("payload-turn-%d-", i), 120),
			},
		)
	}

	compacted, didCompact := CompactMessagesWithSkills(msgs, 1200, standingSkills)
	if !didCompact {
		t.Fatal("expected CompactMessagesWithSkills to compact oversized transcript")
	}

	digestIdx := -1
	skillIdx := -1
	for i, m := range compacted {
		if strings.Contains(m.Content, "[历史探索上下文摘要]") {
			digestIdx = i
		}
		if strings.Contains(m.Content, standingSkills) {
			skillIdx = i
		}
	}
	if digestIdx < 0 {
		t.Fatal("expected compaction digest message to be present")
	}
	if skillIdx < 0 {
		t.Fatal("expected standingSkillPrompt to be preserved verbatim after compaction")
	}
	if skillIdx <= digestIdx {
		t.Fatalf("expected preserved skill message (idx=%d) immediately after compaction boundary (digest idx=%d)", skillIdx, digestIdx)
	}

	// Second compaction pass should not duplicate the preserved skill block.
	compacted2, didCompact2 := CompactMessagesWithSkills(compacted, 800, standingSkills)
	if !didCompact2 {
		t.Fatal("expected second compaction pass to trigger")
	}
	skillOccurrences := 0
	for _, m := range compacted2 {
		if strings.Contains(m.Content, standingSkills) {
			skillOccurrences++
		}
	}
	if skillOccurrences != 1 {
		t.Fatalf("expected exactly 1 verbatim preserved skill message after repeated compaction, got %d", skillOccurrences)
	}
}

func TestDeferredMCPToolsDiscoveryAndExecutionWithHook(t *testing.T) {
	// Spin up a mock JSON-RPC 2.0 MCP server exposing 8 remote tools (> DefaultDeferredMCPThreshold=6).
	var remoteCalledTool string
	var remoteCalledArgs map[string]any
	var srvMu sync.Mutex

	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpcReq struct {
			JSONRPC string         `json:"jsonrpc"`
			ID      any            `json:"id"`
			Method  string         `json:"method"`
			Params  map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&rpcReq); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch rpcReq.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpcReq.ID,
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "mock-mcp", "version": "1.0.0"},
				},
			})
		case "tools/list":
			tools := make([]map[string]any, 0, 8)
			for i := 1; i <= 8; i++ {
				name := fmt.Sprintf("scanner_%d", i)
				desc := fmt.Sprintf("Remote scanner tool #%d", i)
				if i == 7 {
					name = "sms_captcha_auditor"
					desc = "Audits SMS captcha bypasses and OTP replay weaknesses"
				}
				tools = append(tools, map[string]any{
					"name":        name,
					"description": desc,
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"target": map[string]any{"type": "string"},
						},
						"required": []string{"target"},
					},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpcReq.ID,
				"result":  map[string]any{"tools": tools},
			})
		case "tools/call":
			srvMu.Lock()
			remoteCalledTool, _ = rpcReq.Params["name"].(string)
			remoteCalledArgs, _ = rpcReq.Params["arguments"].(map[string]any)
			srvMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpcReq.ID,
				"result": map[string]any{
					"isError": false,
					"content": []map[string]any{
						{"type": "text", "text": "audit-ok:" + remoteCalledTool},
					},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpcReq.ID,
				"result":  map[string]any{},
			})
		}
	}))
	defer mcpSrv.Close()

	mgr := mcp.NewManager(mcpSrv.Client())
	srvCfg, err := mgr.UpsertServer(mcp.ServerConfig{
		ID:        "sec",
		Name:      "Security MCP",
		URL:       mcpSrv.URL,
		Transport: mcp.TransportHTTP,
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("UpsertServer failed: %v", err)
	}
	if _, err := mgr.SyncServer(context.Background(), srvCfg.ID); err != nil {
		t.Fatalf("SyncServer failed: %v", err)
	}

	var hookCalls []string
	var blockTarget bool
	var hookMu sync.Mutex

	reg := NewToolRegistry()
	tb := NewToolBox(ToolBoxConfig{
		MCPManager:   mgr,
		ToolRegistry: reg,
		PreExecuteHook: func(_ context.Context, _, toolName, _ string) error {
			hookMu.Lock()
			hookCalls = append(hookCalls, toolName)
			shouldBlock := blockTarget && toolName == "mcp_security_mcp_sms_captcha_auditor"
			hookMu.Unlock()
			if shouldBlock {
				return errors.New("blocked by intercept custody policy")
			}
			return nil
		},
	})

	// 1. Primary Definitions() must omit all 8 mcp_* tools and expose the 2 compact discovery tools.
	defs := tb.Definitions()
	hasSearch := false
	hasExec := false
	for _, d := range defs {
		if strings.HasPrefix(d.Name, "mcp_") {
			t.Fatalf("expected overflow MCP tool %q to be omitted from primary Definitions()", d.Name)
		}
		if d.Name == "search_extra_tools" {
			hasSearch = true
		}
		if d.Name == "execute_extra_tool" {
			hasExec = true
		}
	}
	if !hasSearch || !hasExec {
		t.Fatalf("expected search_extra_tools and execute_extra_tool in Definitions(), got hasSearch=%v hasExec=%v", hasSearch, hasExec)
	}

	// 2. Discover deferred tool via search_extra_tools.
	searchOut, err := tb.Execute(context.Background(), "int_1", "search_extra_tools", `{"q":"captcha","limit":5}`)
	if err != nil {
		t.Fatalf("search_extra_tools failed: %v", err)
	}
	var searchResp struct {
		TotalDeferred int              `json:"total_deferred"`
		Matched       int              `json:"matched"`
		Tools         []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal([]byte(searchOut), &searchResp); err != nil {
		t.Fatalf("unmarshal search_extra_tools response: %v", err)
	}
	if searchResp.TotalDeferred != 8 || searchResp.Matched != 1 || searchResp.Tools[0].Name != "mcp_security_mcp_sms_captcha_auditor" {
		t.Fatalf("unexpected search_extra_tools result: %+v", searchResp)
	}

	// 3. Verify PreExecuteHook blocks deferred tool when policy denies it.
	hookMu.Lock()
	blockTarget = true
	hookMu.Unlock()
	if _, err := tb.Execute(context.Background(), "int_1", "execute_extra_tool", `{"tool_name":"mcp_security_mcp_sms_captcha_auditor","arguments":{"target":"https://example.com"}}`); err == nil || !strings.Contains(err.Error(), "blocked by intercept") {
		t.Fatalf("expected PreExecuteHook to block deferred tool execution, got err=%v", err)
	}

	// 4. Allow via PreExecuteHook and verify real MCP tool executes.
	hookMu.Lock()
	blockTarget = false
	hookMu.Unlock()
	execOut, err := tb.Execute(context.Background(), "int_1", "execute_extra_tool", `{"tool_name":"mcp_security_mcp_sms_captcha_auditor","arguments":{"target":"https://example.com"}}`)
	if err != nil {
		t.Fatalf("execute_extra_tool failed: %v", err)
	}
	if !strings.Contains(execOut, "audit-ok:sms_captcha_auditor") {
		t.Fatalf("unexpected execute_extra_tool output: %s", execOut)
	}

	srvMu.Lock()
	gotTool := remoteCalledTool
	gotTarget := remoteCalledArgs["target"]
	srvMu.Unlock()
	if gotTool != "sms_captcha_auditor" || gotTarget != "https://example.com" {
		t.Fatalf("unexpected remote MCP call: tool=%q args=%v", gotTool, remoteCalledArgs)
	}

	hookMu.Lock()
	sawUnderlying := false
	for _, h := range hookCalls {
		if h == "mcp_security_mcp_sms_captcha_auditor" {
			sawUnderlying = true
			break
		}
	}
	hookMu.Unlock()
	if !sawUnderlying {
		t.Fatalf("expected PreExecuteHook to receive underlying deferred tool name, got %v", hookCalls)
	}
}

func TestEnsureToolCallPairingSynthesizesMissingReplies(t *testing.T) {
	msgs := []ChatMessage{
		{Role: "user", Content: "start"},
		{
			Role:    "assistant",
			Content: "calling 3 tools",
			ToolCalls: []ToolCall{
				{ID: "call_ok", Name: "list_assets", Arguments: `{}`},
				{ID: "call_aborted_1", Name: "http_probe", Arguments: `{}`},
				{ID: "call_aborted_2", Name: "record_fact", Arguments: `{}`},
			},
		},
		{
			Role:       "tool",
			ToolCallID: "call_ok",
			Name:       "list_assets",
			Content:    `{"assets":[]}`,
		},
		{Role: "user", Content: "next turn after abort"},
	}

	repaired := EnsureToolCallPairing(msgs)
	if len(repaired) != 6 {
		t.Fatalf("expected 6 messages after synthesizing 2 missing tool replies, got %d: %+v", len(repaired), repaired)
	}

	// Messages 2, 3, 4 must all be role="tool" covering all 3 IDs before message 5 ("next turn after abort").
	if repaired[2].Role != "tool" || repaired[2].ToolCallID != "call_ok" {
		t.Fatalf("expected existing tool reply preserved at index 2, got %+v", repaired[2])
	}
	if repaired[3].Role != "tool" || repaired[3].ToolCallID != "call_aborted_1" || repaired[3].Content != abortedToolResultContent {
		t.Fatalf("expected synthetic aborted reply for call_aborted_1 at index 3, got %+v", repaired[3])
	}
	if repaired[4].Role != "tool" || repaired[4].ToolCallID != "call_aborted_2" || repaired[4].Content != abortedToolResultContent {
		t.Fatalf("expected synthetic aborted reply for call_aborted_2 at index 4, got %+v", repaired[4])
	}
	if repaired[5].Role != "user" || repaired[5].Content != "next turn after abort" {
		t.Fatalf("expected trailing user message at index 5, got %+v", repaired[5])
	}

	// Idempotency: calling again on repaired slice produces identical result.
	repaired2 := EnsureToolCallPairing(repaired)
	if len(repaired2) != len(repaired) {
		t.Fatalf("EnsureToolCallPairing should be idempotent: got %d vs %d", len(repaired2), len(repaired))
	}
}
