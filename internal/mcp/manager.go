package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/smileboywtu/gatepilot/internal/netproxy"
)

var (
	// ErrServerNotFound is returned when an MCP server ID cannot be found.
	ErrServerNotFound = errors.New("mcp server not found")
	// ErrToolNotFound is returned when a qualified MCP tool name cannot be resolved.
	ErrToolNotFound = errors.New("mcp tool not found")
	// ErrServerDisabled is returned when invoking a tool on a disabled MCP server.
	ErrServerDisabled = errors.New("mcp server is disabled")
)

type toolBinding struct {
	serverID   string
	remoteName string
}

// Manager is a thread-safe registry and runtime dispatcher for remote MCP servers.
type Manager struct {
	mu         sync.RWMutex
	servers    map[string]ServerConfig
	toolIndex  map[string]toolBinding
	httpClient *http.Client
}

// NewManager creates an empty Manager. If httpClient is nil, a default 30s client is used.
func NewManager(httpClient *http.Client) *Manager {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Manager{
		servers:    make(map[string]ServerConfig),
		toolIndex:  make(map[string]toolBinding),
		httpClient: httpClient,
	}
}

// SetHTTPClient replaces the outbound HTTP client used for remote MCP calls.
func (m *Manager) SetHTTPClient(hc *http.Client) {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	m.mu.Lock()
	m.httpClient = hc
	m.mu.Unlock()
}

// SetProxy configures the outbound HTTP proxy and NO_PROXY rules for remote MCP calls.
func (m *Manager) SetProxy(proxyURL, noProxy string) error {
	tr, err := netproxy.NewHTTPTransport(proxyURL, noProxy)
	if err != nil {
		return err
	}
	m.SetHTTPClient(&http.Client{
		Transport: tr,
		Timeout:   30 * time.Second,
	})
	return nil
}

func (m *Manager) getHTTPClient() *http.Client {
	m.mu.RLock()
	hc := m.httpClient
	m.mu.RUnlock()
	if hc == nil {
		return &http.Client{Timeout: 30 * time.Second}
	}
	return hc
}

// ListServers returns deep copies of all configured MCP servers sorted by Name then ID.
func (m *Manager) ListServers() []ServerConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]ServerConfig, 0, len(m.servers))
	for _, srv := range m.servers {
		out = append(out, srv.clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ListServersMasked returns all configured MCP servers with sensitive headers masked.
func (m *Manager) ListServersMasked() []ServerConfig {
	list := m.ListServers()
	for i := range list {
		list[i].Headers = list[i].MaskedHeaders()
	}
	return list
}

// GetServer returns a deep copy of the server config for id.
func (m *Manager) GetServer(id string) (ServerConfig, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	srv, ok := m.servers[id]
	if !ok {
		return ServerConfig{}, false
	}
	return srv.clone(), true
}

// UpsertServer creates or updates an MCP server configuration.
// When updating an existing server, sensitive headers submitted back in masked form
// retain their previously stored secret values.
func (m *Manager) UpsertServer(cfg ServerConfig) (ServerConfig, error) {
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.URL = strings.TrimSpace(cfg.URL)
	cfg.Transport = strings.ToLower(strings.TrimSpace(cfg.Transport))
	if cfg.Transport == "" {
		cfg.Transport = TransportHTTP
	}

	if cfg.Name == "" {
		return ServerConfig{}, errors.New("mcp server name is required")
	}
	if cfg.Transport != TransportHTTP && cfg.Transport != TransportSSE {
		return ServerConfig{}, fmt.Errorf("unsupported mcp transport %q (expected %q or %q)", cfg.Transport, TransportHTTP, TransportSSE)
	}
	parsedURL, err := url.Parse(cfg.URL)
	if err != nil || parsedURL.Host == "" || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return ServerConfig{}, fmt.Errorf("invalid mcp server url %q", cfg.URL)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	cfg.ID = strings.TrimSpace(cfg.ID)
	if cfg.ID == "" {
		cfg.ID = m.generateServerIDLocked(cfg.Name)
	}

	existing, exists := m.servers[cfg.ID]
	cleanedHeaders := make(map[string]string, len(cfg.Headers))
	var existingMasked map[string]string
	if exists {
		existingMasked = existing.MaskedHeaders()
	}
	for k, v := range cfg.Headers {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		// Preserve stored secret when UI echoes back a masked header value.
		if exists && isSensitiveHeader(k) {
			if origVal, ok := existing.Headers[k]; ok && existingMasked[k] == v {
				cleanedHeaders[k] = origVal
				continue
			}
		}
		cleanedHeaders[k] = v
	}
	if len(cleanedHeaders) > 0 {
		cfg.Headers = cleanedHeaders
	} else {
		cfg.Headers = nil
	}

	if exists {
		// Preserve previously synced state when updating config metadata unless caller provided tools.
		if len(cfg.Tools) == 0 && len(existing.Tools) > 0 && cfg.URL == existing.URL && cfg.Transport == existing.Transport {
			cfg.Tools = existing.clone().Tools
			cfg.Healthy = existing.Healthy
			cfg.LastSyncAt = existing.clone().LastSyncAt
			cfg.LastError = existing.LastError
		}
	}

	m.servers[cfg.ID] = cfg.clone()
	m.rebuildToolIndexLocked()
	return cfg.clone(), nil
}

// DeleteServer removes an MCP server and its indexed tools.
func (m *Manager) DeleteServer(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.servers[id]; !ok {
		return ErrServerNotFound
	}
	delete(m.servers, id)
	m.rebuildToolIndexLocked()
	return nil
}

// SyncServer connects to the MCP server, initializes the session, fetches tools/list,
// and updates the server's synced tools, health status, and timestamps.
func (m *Manager) SyncServer(ctx context.Context, id string) (ServerConfig, error) {
	srv, ok := m.GetServer(id)
	if !ok {
		return ServerConfig{}, ErrServerNotFound
	}

	client := NewClient(srv, m.getHTTPClient())
	defer client.Close()

	now := time.Now().UTC()
	if _, err := client.Initialize(ctx); err != nil {
		return m.recordSyncFailure(id, now, err), err
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		return m.recordSyncFailure(id, now, err), err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	current, ok := m.servers[id]
	if !ok {
		return ServerConfig{}, ErrServerNotFound
	}

	// Ensure every tool carries the server ID and canonical qualified name.
	serverKey := current.Name
	if serverKey == "" {
		serverKey = current.ID
	}
	for i := range tools {
		tools[i].ServerID = current.ID
		tools[i].QualifiedName = MakeQualifiedToolName(serverKey, tools[i].Name)
	}

	current.Tools = tools
	current.Healthy = true
	current.LastSyncAt = &now
	current.LastError = ""
	m.servers[id] = current
	m.rebuildToolIndexLocked()

	return current.clone(), nil
}

// TestServer tests connectivity to an MCP server via initialize + tools/list and returns latency and metadata.
func (m *Manager) TestServer(ctx context.Context, id string) (TestResult, error) {
	srv, ok := m.GetServer(id)
	if !ok {
		return TestResult{}, ErrServerNotFound
	}

	start := time.Now()
	client := NewClient(srv, m.getHTTPClient())
	defer client.Close()

	info, err := client.Initialize(ctx)
	if err != nil {
		latency := time.Since(start).Milliseconds()
		m.recordHealth(id, false, err.Error())
		return TestResult{
			OK:        false,
			Message:   err.Error(),
			LatencyMS: latency,
		}, err
	}

	tools, err := client.ListTools(ctx)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		m.recordHealth(id, false, err.Error())
		return TestResult{
			OK:              false,
			Message:         err.Error(),
			ServerName:      info.Name,
			ServerVersion:   info.Version,
			ProtocolVersion: info.ProtocolVersion,
			LatencyMS:       latency,
		}, err
	}

	m.recordHealth(id, true, "")
	return TestResult{
		OK:              true,
		Message:         fmt.Sprintf("连接成功，发现 %d 个可用工具", len(tools)),
		ServerName:      info.Name,
		ServerVersion:   info.Version,
		ProtocolVersion: info.ProtocolVersion,
		ToolCount:       len(tools),
		LatencyMS:       latency,
	}, nil
}

// ListEnabledTools returns all synced tools belonging to enabled MCP servers.
func (m *Manager) ListEnabledTools() []RemoteTool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out []RemoteTool
	for _, srv := range m.servers {
		if !srv.Enabled {
			continue
		}
		for _, t := range srv.Tools {
			out = append(out, t.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].QualifiedName < out[j].QualifiedName
	})
	return out
}

// CallTool dispatches a tool invocation by its qualified name (e.g. mcp_<server>_<tool>)
// to the owning enabled MCP server.
func (m *Manager) CallTool(ctx context.Context, qualifiedName string, args map[string]any) (*ToolCallResult, error) {
	m.mu.RLock()
	binding, ok := m.toolIndex[qualifiedName]
	var srv ServerConfig
	var srvExists bool
	if ok {
		srv, srvExists = m.servers[binding.serverID]
		if srvExists {
			srv = srv.clone()
		}
	}
	m.mu.RUnlock()

	if !ok || !srvExists {
		return nil, fmt.Errorf("%w: %s", ErrToolNotFound, qualifiedName)
	}
	if !srv.Enabled {
		return nil, fmt.Errorf("%w: %s", ErrServerDisabled, srv.Name)
	}

	client := NewClient(srv, m.getHTTPClient())
	defer client.Close()

	if _, err := client.Initialize(ctx); err != nil {
		return nil, err
	}
	return client.CallTool(ctx, binding.remoteName, args)
}

func (m *Manager) recordSyncFailure(id string, at time.Time, err error) ServerConfig {
	m.mu.Lock()
	defer m.mu.Unlock()

	srv, ok := m.servers[id]
	if !ok {
		return ServerConfig{}
	}
	srv.Healthy = false
	srv.LastSyncAt = &at
	srv.LastError = err.Error()
	m.servers[id] = srv
	return srv.clone()
}

func (m *Manager) recordHealth(id string, healthy bool, lastErr string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	srv, ok := m.servers[id]
	if !ok {
		return
	}
	srv.Healthy = healthy
	srv.LastError = lastErr
	m.servers[id] = srv
}

func (m *Manager) rebuildToolIndexLocked() {
	idx := make(map[string]toolBinding)
	// Sort server IDs so index construction is deterministic.
	ids := make([]string, 0, len(m.servers))
	for id := range m.servers {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		srv := m.servers[id]
		for _, tool := range srv.Tools {
			qname := tool.QualifiedName
			if qname == "" {
				qname = MakeQualifiedToolName(srv.Name, tool.Name)
			}
			idx[qname] = toolBinding{
				serverID:   id,
				remoteName: tool.Name,
			}
		}
	}
	m.toolIndex = idx
}

func (m *Manager) generateServerIDLocked(name string) string {
	base := "mcp_" + SanitizeIdentifier(name)
	if _, exists := m.servers[base]; !exists {
		return base
	}
	buf := make([]byte, 3)
	_, _ = rand.Read(buf)
	return base + "_" + hex.EncodeToString(buf)
}
