package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// newMockStreamableHTTPServer builds a mock MCP Streamable HTTP server that can respond
// with either plain application/json or SSE-framed text/event-stream responses.
func newMockStreamableHTTPServer(t *testing.T, useSSEFraming bool, requiredAuth string) *httptest.Server {
	t.Helper()
	const sessionID = "sess-http-42"

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if requiredAuth != "" && r.Header.Get("Authorization") != requiredAuth {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "application/json") ||
			!strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			http.Error(w, "missing Accept header", http.StatusNotAcceptable)
			return
		}

		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}

		// Notification: no id
		if len(req.ID) == 0 {
			w.Header().Set("Mcp-Session-Id", sessionID)
			w.WriteHeader(http.StatusAccepted)
			return
		}

		writeRPC := func(payload map[string]any) {
			w.Header().Set("Mcp-Session-Id", sessionID)
			data, _ := json.Marshal(payload)
			if useSSEFraming {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		}

		switch req.Method {
		case "initialize":
			writeRPC(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"protocolVersion": "2025-03-26",
					"serverInfo": map[string]any{
						"name":    "mock-http-mcp",
						"version": "2.1.0",
					},
					"capabilities": map[string]any{"tools": map[string]any{}},
				},
			})
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != sessionID {
				http.Error(w, "missing session id", http.StatusBadRequest)
				return
			}
			writeRPC(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "whois_lookup",
							"description": "Lookup WHOIS info for a domain",
							"inputSchema": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"domain": map[string]any{"type": "string"},
								},
								"required": []string{"domain"},
							},
						},
						{
							"name":        "fail_tool",
							"description": "Returns a JSON-RPC error",
							"inputSchema": map[string]any{"type": "object"},
						},
					},
				},
			})
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &params)
			if params.Name == "fail_tool" {
				writeRPC(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(req.ID),
					"error": map[string]any{
						"code":    -32000,
						"message": "simulated tool failure",
					},
				})
				return
			}
			domain, _ := params.Arguments["domain"].(string)
			writeRPC(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "whois:" + domain},
					},
					"isError": false,
				},
			})
		default:
			writeRPC(map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"error": map[string]any{
					"code":    -32601,
					"message": "method not found",
				},
			})
		}
	}))
}

// newMockLegacySSEServer builds a mock legacy MCP SSE server:
// GET /sse emits `event: endpoint` with `/message?session=abc` and streams JSON-RPC responses.
// POST /message accepts JSON-RPC requests with 202 Accepted and pushes responses over the SSE stream.
func newMockLegacySSEServer(t *testing.T, requiredToken string) *httptest.Server {
	t.Helper()

	var mu sync.Mutex
	var streamCh chan string

	mux := http.NewServeMux()
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		if requiredToken != "" && r.Header.Get("X-API-Key") != requiredToken {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}

		ch := make(chan string, 16)
		mu.Lock()
		streamCh = ch
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)

		fmt.Fprintf(w, "event: endpoint\ndata: /message?session=legacy1\n\n")
		flusher.Flush()

		for {
			select {
			case msg := <-ch:
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	})

	mux.HandleFunc("/message", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("session") != "legacy1" {
			http.Error(w, "invalid session", http.StatusBadRequest)
			return
		}
		if requiredToken != "" && r.Header.Get("X-API-Key") != requiredToken {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		var respPayload map[string]any
		switch req.Method {
		case "initialize":
			respPayload = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"serverInfo": map[string]any{
						"name":    "mock-sse-mcp",
						"version": "1.0.3",
					},
				},
			}
		case "tools/list":
			respPayload = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "dns_resolve",
							"description": "Resolve DNS records",
							"inputSchema": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"host": map[string]any{"type": "string"},
								},
							},
						},
					},
				},
			}
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &params)
			host, _ := params.Arguments["host"].(string)
			respPayload = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "resolved:" + host},
					},
				},
			}
		}

		data, _ := json.Marshal(respPayload)
		mu.Lock()
		ch := streamCh
		mu.Unlock()
		if ch != nil {
			ch <- string(data)
		}
		w.WriteHeader(http.StatusAccepted)
	})

	return httptest.NewServer(mux)
}

func TestStreamableHTTPClient_JSONAndSSE(t *testing.T) {
	for _, tc := range []struct {
		name          string
		useSSEFraming bool
	}{
		{name: "plain_json", useSSEFraming: false},
		{name: "sse_framed", useSSEFraming: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newMockStreamableHTTPServer(t, tc.useSSEFraming, "Bearer secret-token-9988")
			defer srv.Close()

			cfg := ServerConfig{
				ID:        "srv-1",
				Name:      "Intel MCP",
				Transport: TransportHTTP,
				URL:       srv.URL,
				Headers: map[string]string{
					"Authorization": "Bearer secret-token-9988",
				},
				Enabled: true,
			}

			client := NewClient(cfg, srv.Client())
			defer client.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			info, err := client.Initialize(ctx)
			if err != nil {
				t.Fatalf("Initialize failed: %v", err)
			}
			if info.Name != "mock-http-mcp" || info.Version != "2.1.0" {
				t.Fatalf("unexpected server info: %+v", info)
			}
			if client.SessionID() != "sess-http-42" {
				t.Fatalf("expected session id sess-http-42, got %q", client.SessionID())
			}

			tools, err := client.ListTools(ctx)
			if err != nil {
				t.Fatalf("ListTools failed: %v", err)
			}
			if len(tools) != 2 {
				t.Fatalf("expected 2 tools, got %d", len(tools))
			}
			if tools[0].QualifiedName != "mcp_intel_mcp_whois_lookup" {
				t.Fatalf("unexpected qualified name: %q", tools[0].QualifiedName)
			}

			res, err := client.CallTool(ctx, "whois_lookup", map[string]any{"domain": "example.com"})
			if err != nil {
				t.Fatalf("CallTool failed: %v", err)
			}
			if res.Text() != "whois:example.com" {
				t.Fatalf("unexpected tool result text: %q", res.Text())
			}

			// JSON-RPC error path
			_, err = client.CallTool(ctx, "fail_tool", nil)
			if err == nil || !strings.Contains(err.Error(), "simulated tool failure") {
				t.Fatalf("expected simulated tool failure error, got: %v", err)
			}
		})
	}
}

func TestLegacySSEClient(t *testing.T) {
	srv := newMockLegacySSEServer(t, "api-key-12345678")
	defer srv.Close()

	cfg := ServerConfig{
		ID:        "sse-1",
		Name:      "DNS Lab",
		Transport: TransportSSE,
		URL:       srv.URL + "/sse",
		Headers: map[string]string{
			"X-API-Key": "api-key-12345678",
		},
		Enabled: true,
	}

	client := NewClient(cfg, srv.Client())
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	info, err := client.Initialize(ctx)
	if err != nil {
		t.Fatalf("SSE Initialize failed: %v", err)
	}
	if info.Name != "mock-sse-mcp" {
		t.Fatalf("unexpected sse server info: %+v", info)
	}

	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("SSE ListTools failed: %v", err)
	}
	if len(tools) != 1 || tools[0].QualifiedName != "mcp_dns_lab_dns_resolve" {
		t.Fatalf("unexpected sse tools: %+v", tools)
	}

	res, err := client.CallTool(ctx, "dns_resolve", map[string]any{"host": "auth.example.com"})
	if err != nil {
		t.Fatalf("SSE CallTool failed: %v", err)
	}
	if res.Text() != "resolved:auth.example.com" {
		t.Fatalf("unexpected sse call result: %q", res.Text())
	}
}

func TestHeaderMaskingAndPreservation(t *testing.T) {
	cfg := ServerConfig{
		ID:        "s1",
		Name:      "Masked Server",
		Transport: TransportHTTP,
		URL:       "https://mcp.example.com/mcp",
		Headers: map[string]string{
			"Authorization": "Bearer sk-live-abcdef1234",
			"X-API-Key":     "key9876543210",
			"X-Tenant-ID":   "tenant-alpha",
		},
		Enabled: true,
	}

	masked := cfg.MaskedHeaders()
	if masked["Authorization"] != "Bearer sk****1234" {
		t.Fatalf("unexpected masked Authorization: %q", masked["Authorization"])
	}
	if masked["X-API-Key"] != "ke****3210" {
		t.Fatalf("unexpected masked X-API-Key: %q", masked["X-API-Key"])
	}
	if masked["X-Tenant-ID"] != "tenant-alpha" {
		t.Fatalf("non-sensitive header should not be masked, got: %q", masked["X-Tenant-ID"])
	}

	mgr := NewManager(nil)
	if _, err := mgr.UpsertServer(cfg); err != nil {
		t.Fatalf("initial UpsertServer failed: %v", err)
	}

	// Simulate UI submitting masked headers back during an edit
	updated := cfg.MaskedCopy()
	updated.Enabled = false
	if _, err := mgr.UpsertServer(updated); err != nil {
		t.Fatalf("update UpsertServer failed: %v", err)
	}

	stored, ok := mgr.GetServer("s1")
	if !ok {
		t.Fatal("expected stored server")
	}
	if stored.Headers["Authorization"] != "Bearer sk-live-abcdef1234" {
		t.Fatalf("expected original Authorization secret to be preserved, got %q", stored.Headers["Authorization"])
	}
	if stored.Enabled {
		t.Fatal("expected Enabled to be updated to false")
	}
}

func TestManagerLifecycleAndDispatch(t *testing.T) {
	httpSrv := newMockStreamableHTTPServer(t, false, "Bearer http-tok-9999")
	defer httpSrv.Close()

	sseSrv := newMockLegacySSEServer(t, "sse-key-9999")
	defer sseSrv.Close()

	mgr := NewManager(httpSrv.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Validation error cases
	if _, err := mgr.UpsertServer(ServerConfig{Name: "", URL: httpSrv.URL}); err == nil {
		t.Fatal("expected error for empty name")
	}
	if _, err := mgr.UpsertServer(ServerConfig{Name: "Bad", Transport: "grpc", URL: httpSrv.URL}); err == nil {
		t.Fatal("expected error for invalid transport")
	}
	if _, err := mgr.UpsertServer(ServerConfig{Name: "BadURL", URL: "ftp://example.com"}); err == nil {
		t.Fatal("expected error for invalid url scheme")
	}

	// Add both servers
	sHTTP, err := mgr.UpsertServer(ServerConfig{
		Name:      "ThreatIntel",
		Transport: TransportHTTP,
		URL:       httpSrv.URL,
		Headers:   map[string]string{"Authorization": "Bearer http-tok-9999"},
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("UpsertServer http failed: %v", err)
	}

	sSSE, err := mgr.UpsertServer(ServerConfig{
		Name:      "DNSResolver",
		Transport: TransportSSE,
		URL:       sseSrv.URL + "/sse",
		Headers:   map[string]string{"X-API-Key": "sse-key-9999"},
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("UpsertServer sse failed: %v", err)
	}

	// TestServer
	testRes, err := mgr.TestServer(ctx, sHTTP.ID)
	if err != nil || !testRes.OK || testRes.ToolCount != 2 {
		t.Fatalf("TestServer http failed: res=%+v err=%v", testRes, err)
	}

	// Sync both
	syncedHTTP, err := mgr.SyncServer(ctx, sHTTP.ID)
	if err != nil || !syncedHTTP.Healthy || syncedHTTP.LastSyncAt == nil || len(syncedHTTP.Tools) != 2 {
		t.Fatalf("SyncServer http failed: srv=%+v err=%v", syncedHTTP, err)
	}
	syncedSSE, err := mgr.SyncServer(ctx, sSSE.ID)
	if err != nil || !syncedSSE.Healthy || len(syncedSSE.Tools) != 1 {
		t.Fatalf("SyncServer sse failed: srv=%+v err=%v", syncedSSE, err)
	}

	// ListEnabledTools should have 3 tools total
	enabledTools := mgr.ListEnabledTools()
	if len(enabledTools) != 3 {
		t.Fatalf("expected 3 enabled tools, got %d", len(enabledTools))
	}

	// CallTool across both transports
	r1, err := mgr.CallTool(ctx, "mcp_threatintel_whois_lookup", map[string]any{"domain": "gatepilot.io"})
	if err != nil || r1.Text() != "whois:gatepilot.io" {
		t.Fatalf("CallTool http failed: res=%+v err=%v", r1, err)
	}
	r2, err := mgr.CallTool(ctx, "mcp_dnsresolver_dns_resolve", map[string]any{"host": "login.gatepilot.io"})
	if err != nil || r2.Text() != "resolved:login.gatepilot.io" {
		t.Fatalf("CallTool sse failed: res=%+v err=%v", r2, err)
	}

	// Disable SSE server -> tools excluded & CallTool blocked
	sSSE.Enabled = false
	if _, err := mgr.UpsertServer(sSSE); err != nil {
		t.Fatalf("disable sse failed: %v", err)
	}
	if got := len(mgr.ListEnabledTools()); got != 2 {
		t.Fatalf("expected 2 enabled tools after disabling sse, got %d", got)
	}
	if _, err := mgr.CallTool(ctx, "mcp_dnsresolver_dns_resolve", nil); !errors.Is(err, ErrServerDisabled) {
		t.Fatalf("expected ErrServerDisabled, got %v", err)
	}

	// Unknown tool & unknown server
	if _, err := mgr.CallTool(ctx, "mcp_nonexistent_tool", nil); !errors.Is(err, ErrToolNotFound) {
		t.Fatalf("expected ErrToolNotFound, got %v", err)
	}
	if _, err := mgr.SyncServer(ctx, "missing-id"); !errors.Is(err, ErrServerNotFound) {
		t.Fatalf("expected ErrServerNotFound, got %v", err)
	}

	// DeleteServer
	if err := mgr.DeleteServer(sHTTP.ID); err != nil {
		t.Fatalf("DeleteServer failed: %v", err)
	}
	if err := mgr.DeleteServer(sHTTP.ID); !errors.Is(err, ErrServerNotFound) {
		t.Fatalf("expected ErrServerNotFound on second delete, got %v", err)
	}
}

func TestManagerSyncAuthFailureRecordsError(t *testing.T) {
	srv := newMockStreamableHTTPServer(t, false, "Bearer expected-secret")
	defer srv.Close()

	mgr := NewManager(srv.Client())
	added, err := mgr.UpsertServer(ServerConfig{
		Name:      "AuthCheck",
		Transport: TransportHTTP,
		URL:       srv.URL,
		Headers:   map[string]string{"Authorization": "Bearer wrong-secret"},
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("UpsertServer failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	updated, err := mgr.SyncServer(ctx, added.ID)
	if err == nil {
		t.Fatal("expected auth failure during sync")
	}
	if updated.Healthy {
		t.Fatal("expected Healthy=false after failed sync")
	}
	if !strings.Contains(updated.LastError, "401") {
		t.Fatalf("expected LastError to mention 401, got %q", updated.LastError)
	}
}
