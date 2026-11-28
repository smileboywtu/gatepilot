package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultClientName    = "gatepilot"
	defaultClientVersion = "1.0.0"
	httpProtocolVersion  = "2025-03-26"
	sseProtocolVersion   = "2024-11-05"
	maxResponseBodyBytes = 8 << 20 // 8 MiB
)

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *jsonRPCError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("mcp json-rpc error %d: %s", e.Code, e.Message)
}

// Client is a clean-room Go stdlib JSON-RPC 2.0 MCP client supporting both
// Streamable HTTP ("http") and Legacy SSE ("sse") transports.
type Client struct {
	cfg        ServerConfig
	httpClient *http.Client
	sseClient  *http.Client

	nextID atomic.Int64

	mu         sync.Mutex
	sessionID  string
	serverInfo ServerInfo

	// Legacy SSE state
	sseStarted    bool
	sseCancel     context.CancelFunc
	sseDone       chan struct{}
	sseEndpoint   string
	sseReady      chan struct{}
	sseErr        error
	ssePending    map[int64]chan jsonRPCResponse
	sseCloseOnce  sync.Once
	sseBodyCloser io.Closer
}

// NewClient constructs a new MCP Client for the given ServerConfig.
func NewClient(cfg ServerConfig, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	// Clone HTTP client without hard Timeout for long-lived SSE GET stream;
	// lifecycle is managed via context cancellation and Close().
	sseCopy := *httpClient
	sseCopy.Timeout = 0

	if cfg.Transport == "" {
		cfg.Transport = TransportHTTP
	}

	return &Client{
		cfg:        cfg.clone(),
		httpClient: httpClient,
		sseClient:  &sseCopy,
		ssePending: make(map[int64]chan jsonRPCResponse),
	}
}

// Close releases any open SSE stream resources held by the client.
func (c *Client) Close() error {
	c.sseCloseOnce.Do(func() {
		c.mu.Lock()
		cancel := c.sseCancel
		closer := c.sseBodyCloser
		done := c.sseDone
		c.mu.Unlock()

		if cancel != nil {
			cancel()
		}
		if closer != nil {
			_ = closer.Close()
		}
		if done != nil {
			<-done
		}
	})
	return nil
}

// SessionID returns the active Mcp-Session-Id negotiated with a Streamable HTTP server.
func (c *Client) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionID
}

// ServerInfo returns the server metadata obtained during Initialize.
func (c *Client) ServerInfo() ServerInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.serverInfo
}

// Initialize performs the MCP initialize handshake and sends notifications/initialized.
func (c *Client) Initialize(ctx context.Context) (ServerInfo, error) {
	protoVersion := httpProtocolVersion
	if c.cfg.Transport == TransportSSE {
		protoVersion = sseProtocolVersion
	}

	params := map[string]any{
		"protocolVersion": protoVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    defaultClientName,
			"version": defaultClientVersion,
		},
	}

	rawResult, err := c.call(ctx, "initialize", params)
	if err != nil {
		return ServerInfo{}, fmt.Errorf("mcp initialize: %w", err)
	}

	var initResp struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if len(rawResult) > 0 {
		if err := json.Unmarshal(rawResult, &initResp); err != nil {
			return ServerInfo{}, fmt.Errorf("mcp initialize decode: %w", err)
		}
	}

	info := ServerInfo{
		Name:            initResp.ServerInfo.Name,
		Version:         initResp.ServerInfo.Version,
		ProtocolVersion: initResp.ProtocolVersion,
	}
	c.mu.Lock()
	c.serverInfo = info
	c.mu.Unlock()

	// Send initialized notification (best-effort; servers return 200/202/204).
	_ = c.notify(ctx, "notifications/initialized", nil)

	return info, nil
}

// ListTools queries tools/list (handling cursor pagination) and returns the discovered tools.
func (c *Client) ListTools(ctx context.Context) ([]RemoteTool, error) {
	var all []RemoteTool
	var cursor string

	for page := 0; page < 32; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}

		rawResult, err := c.call(ctx, "tools/list", params)
		if err != nil {
			return nil, fmt.Errorf("mcp tools/list: %w", err)
		}

		var resp struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(rawResult, &resp); err != nil {
			return nil, fmt.Errorf("mcp tools/list decode: %w", err)
		}

		serverKey := c.cfg.Name
		if strings.TrimSpace(serverKey) == "" {
			serverKey = c.cfg.ID
		}

		for _, t := range resp.Tools {
			if strings.TrimSpace(t.Name) == "" {
				continue
			}
			all = append(all, RemoteTool{
				Name:          t.Name,
				QualifiedName: MakeQualifiedToolName(serverKey, t.Name),
				Description:   t.Description,
				InputSchema:   cloneMap(t.InputSchema),
				ServerID:      c.cfg.ID,
			})
		}

		if resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}

	return all, nil
}

// CallTool invokes a remote tool via tools/call with the provided arguments.
func (c *Client) CallTool(ctx context.Context, toolName string, args map[string]any) (*ToolCallResult, error) {
	if strings.TrimSpace(toolName) == "" {
		return nil, errors.New("mcp tools/call: tool name is required")
	}
	if args == nil {
		args = map[string]any{}
	}

	rawResult, err := c.call(ctx, "tools/call", map[string]any{
		"name":      toolName,
		"arguments": args,
	})
	if err != nil {
		return nil, fmt.Errorf("mcp tools/call %q: %w", toolName, err)
	}

	var result ToolCallResult
	if len(rawResult) > 0 {
		if err := json.Unmarshal(rawResult, &result); err != nil {
			return nil, fmt.Errorf("mcp tools/call %q decode: %w", toolName, err)
		}
	}
	return &result, nil
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}

	switch c.cfg.Transport {
	case TransportHTTP, "":
		return c.callStreamableHTTP(ctx, req)
	case TransportSSE:
		return c.callLegacySSE(ctx, req)
	default:
		return nil, fmt.Errorf("unsupported mcp transport %q", c.cfg.Transport)
	}
}

func (c *Client) notify(ctx context.Context, method string, params any) error {
	req := jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}

	targetURL := c.cfg.URL
	if c.cfg.Transport == TransportSSE {
		endpoint, err := c.ensureSSEEndpoint(ctx)
		if err != nil {
			return err
		}
		targetURL = endpoint
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	c.applyHeaders(httpReq, true)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		c.mu.Lock()
		c.sessionID = sid
		c.mu.Unlock()
	}
	return nil
}

func (c *Client) callStreamableHTTP(ctx context.Context, rpcReq jsonRPCRequest) (json.RawMessage, error) {
	payload, err := json.Marshal(rpcReq)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	c.applyHeaders(httpReq, true)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		c.mu.Lock()
		c.sessionID = sid
		c.mu.Unlock()
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 300 {
			snippet = snippet[:300] + "..."
		}
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, snippet)
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	var rpcResp jsonRPCResponse
	if strings.Contains(contentType, "text/event-stream") {
		rpcResp, err = parseSSEJSONRPCResponse(body, rpcReq.ID)
		if err != nil {
			return nil, err
		}
	} else {
		if len(bytes.TrimSpace(body)) == 0 {
			return nil, errors.New("empty json-rpc response body")
		}
		if err := json.Unmarshal(body, &rpcResp); err != nil {
			return nil, fmt.Errorf("decode json-rpc response: %w", err)
		}
	}

	if rpcResp.Error != nil {
		return nil, rpcResp.Error
	}
	return rpcResp.Result, nil
}

func (c *Client) callLegacySSE(ctx context.Context, rpcReq jsonRPCRequest) (json.RawMessage, error) {
	endpoint, err := c.ensureSSEEndpoint(ctx)
	if err != nil {
		return nil, err
	}

	ch := make(chan jsonRPCResponse, 1)
	c.mu.Lock()
	c.ssePending[rpcReq.ID] = ch
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.ssePending, rpcReq.ID)
		c.mu.Unlock()
	}()

	payload, err := json.Marshal(rpcReq)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	c.applyHeaders(httpReq, true)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read sse post response: %w", readErr)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 300 {
			snippet = snippet[:300] + "..."
		}
		return nil, fmt.Errorf("http %d from sse endpoint: %s", resp.StatusCode, snippet)
	}

	// Some hybrid SSE servers return the JSON-RPC response synchronously in the POST body.
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		var direct jsonRPCResponse
		if err := json.Unmarshal(trimmed, &direct); err == nil && (direct.Result != nil || direct.Error != nil) {
			if direct.Error != nil {
				return nil, direct.Error
			}
			return direct.Result, nil
		}
	}

	select {
	case rpcResp := <-ch:
		if rpcResp.Error != nil {
			return nil, rpcResp.Error
		}
		return rpcResp.Result, nil
	case <-c.sseDone:
		c.mu.Lock()
		sseErr := c.sseErr
		c.mu.Unlock()
		if sseErr != nil {
			return nil, fmt.Errorf("sse stream closed: %w", sseErr)
		}
		return nil, errors.New("sse stream closed before receiving response")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) ensureSSEEndpoint(ctx context.Context) (string, error) {
	c.mu.Lock()
	if !c.sseStarted {
		c.sseStarted = true
		c.sseReady = make(chan struct{})
		c.sseDone = make(chan struct{})
		streamCtx, cancel := context.WithCancel(context.Background())
		c.sseCancel = cancel
		go c.runSSELoop(streamCtx)
	}
	ready := c.sseReady
	done := c.sseDone
	c.mu.Unlock()

	select {
	case <-ready:
		c.mu.Lock()
		ep := c.sseEndpoint
		err := c.sseErr
		c.mu.Unlock()
		if err != nil {
			return "", err
		}
		if ep == "" {
			return "", errors.New("sse server did not provide an endpoint event")
		}
		return ep, nil
	case <-done:
		c.mu.Lock()
		err := c.sseErr
		c.mu.Unlock()
		if err != nil {
			return "", err
		}
		return "", errors.New("sse stream closed before endpoint discovery")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (c *Client) runSSELoop(streamCtx context.Context) {
	defer close(c.sseDone)

	signalReady := func(endpoint string, err error) {
		c.mu.Lock()
		if endpoint != "" && c.sseEndpoint == "" {
			c.sseEndpoint = endpoint
			close(c.sseReady)
		} else if err != nil && c.sseEndpoint == "" {
			c.sseErr = err
			select {
			case <-c.sseReady:
			default:
				close(c.sseReady)
			}
		} else if err != nil {
			c.sseErr = err
		}
		c.mu.Unlock()
	}

	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, c.cfg.URL, nil)
	if err != nil {
		signalReady("", err)
		return
	}
	c.applyHeaders(req, false)
	req.Header.Set("Accept", "text/event-stream")

	resp, err := c.sseClient.Do(req)
	if err != nil {
		signalReady("", err)
		return
	}

	c.mu.Lock()
	c.sseBodyCloser = resp.Body
	c.mu.Unlock()
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		signalReady("", fmt.Errorf("sse connect http %d: %s", resp.StatusCode, strings.TrimSpace(string(body))))
		return
	}

	baseURL, err := url.Parse(c.cfg.URL)
	if err != nil {
		signalReady("", err)
		return
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), maxResponseBodyBytes)

	var eventName string
	var dataLines []string

	dispatch := func() {
		if len(dataLines) == 0 {
			eventName = ""
			return
		}
		data := strings.Join(dataLines, "\n")
		ev := strings.TrimSpace(eventName)
		eventName = ""
		dataLines = nil

		if ev == "endpoint" {
			epStr := strings.TrimSpace(data)
			// Some servers wrap the endpoint in JSON {"uri": "..."} or send a plain path/URL.
			if strings.HasPrefix(epStr, "{") {
				var obj struct {
					URI      string `json:"uri"`
					Endpoint string `json:"endpoint"`
				}
				if json.Unmarshal([]byte(epStr), &obj) == nil {
					if obj.URI != "" {
						epStr = obj.URI
					} else if obj.Endpoint != "" {
						epStr = obj.Endpoint
					}
				}
			}
			parsed, parseErr := baseURL.Parse(epStr)
			if parseErr != nil {
				signalReady("", fmt.Errorf("invalid sse endpoint %q: %w", epStr, parseErr))
				return
			}
			signalReady(parsed.String(), nil)
			return
		}

		// Default or "message" event carries JSON-RPC payloads.
		if ev == "" || ev == "message" {
			var rpcResp jsonRPCResponse
			if err := json.Unmarshal([]byte(data), &rpcResp); err != nil {
				return
			}
			id, ok := parseJSONRPCID(rpcResp.ID)
			if !ok {
				return
			}
			c.mu.Lock()
			ch := c.ssePending[id]
			c.mu.Unlock()
			if ch != nil {
				select {
				case ch <- rpcResp:
				default:
				}
			}
		}
	}

	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			dispatch()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			val := strings.TrimPrefix(line, "data:")
			val = strings.TrimPrefix(val, " ")
			dataLines = append(dataLines, val)
		}
	}
	if len(dataLines) > 0 {
		dispatch()
	}

	if err := scanner.Err(); err != nil && !errors.Is(err, context.Canceled) {
		signalReady("", err)
	}
}

func (c *Client) applyHeaders(req *http.Request, isPOST bool) {
	for k, v := range c.cfg.Headers {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		req.Header.Set(k, v)
	}
	if isPOST {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	c.mu.Lock()
	sid := c.sessionID
	c.mu.Unlock()
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
}

func parseSSEJSONRPCResponse(body []byte, expectedID int64) (jsonRPCResponse, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), maxResponseBodyBytes)

	var dataLines []string
	var fallback *jsonRPCResponse

	flush := func() (*jsonRPCResponse, bool) {
		if len(dataLines) == 0 {
			return nil, false
		}
		raw := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = nil
		if raw == "" || raw == "[DONE]" {
			return nil, false
		}
		var resp jsonRPCResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			return nil, false
		}
		if id, ok := parseJSONRPCID(resp.ID); ok && id == expectedID {
			return &resp, true
		}
		if resp.Result != nil || resp.Error != nil {
			cp := resp
			fallback = &cp
		}
		return nil, false
	}

	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			if match, ok := flush(); ok {
				return *match, nil
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			val := strings.TrimPrefix(line, "data:")
			val = strings.TrimPrefix(val, " ")
			dataLines = append(dataLines, val)
		}
	}
	if match, ok := flush(); ok {
		return *match, nil
	}
	if fallback != nil {
		return *fallback, nil
	}
	return jsonRPCResponse{}, errors.New("no json-rpc response found in sse payload")
}

func parseJSONRPCID(raw json.RawMessage) (int64, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, false
	}
	if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return id, true
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		if id, err := strconv.ParseInt(strings.TrimSpace(str), 10, 64); err == nil {
			return id, true
		}
	}
	return 0, false
}
