package mcp

import (
	"maps"
	"strings"
	"time"
)

const (
	// TransportHTTP is the MCP Streamable HTTP transport (POST JSON-RPC with JSON or SSE response).
	TransportHTTP = "http"
	// TransportSSE is the legacy MCP HTTP+SSE transport (GET SSE stream + POST message endpoint).
	TransportSSE = "sse"
)

// ServerConfig describes a configured remote MCP server and its synced metadata.
type ServerConfig struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Transport  string            `json:"transport"`
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers,omitempty"`
	Enabled    bool              `json:"enabled"`
	Tools      []RemoteTool      `json:"tools,omitempty"`
	Healthy    bool              `json:"healthy"`
	LastSyncAt *time.Time        `json:"last_sync_at,omitempty"`
	LastError  string            `json:"last_error,omitempty"`
}

// RemoteTool represents a tool discovered from an MCP server.
type RemoteTool struct {
	Name          string         `json:"name"`
	QualifiedName string         `json:"qualified_name"`
	Description   string         `json:"description,omitempty"`
	InputSchema   map[string]any `json:"input_schema,omitempty"`
	ServerID      string         `json:"server_id,omitempty"`
}

// ServerInfo contains protocol metadata returned by an MCP server during initialize.
type ServerInfo struct {
	Name            string `json:"name,omitempty"`
	Version         string `json:"version,omitempty"`
	ProtocolVersion string `json:"protocol_version,omitempty"`
}

// ContentBlock represents a single content item returned by MCP tools/call.
type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

// ToolCallResult holds the response of an MCP tools/call invocation.
type ToolCallResult struct {
	Content []ContentBlock `json:"content,omitempty"`
	IsError bool           `json:"isError,omitempty"`
}

// Text concatenates all text content blocks separated by newlines.
func (r *ToolCallResult) Text() string {
	if r == nil || len(r.Content) == 0 {
		return ""
	}
	parts := make([]string, 0, len(r.Content))
	for _, block := range r.Content {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// TestResult summarizes a connectivity test against an MCP server.
type TestResult struct {
	OK              bool   `json:"ok"`
	Message         string `json:"message"`
	ServerName      string `json:"server_name,omitempty"`
	ServerVersion   string `json:"server_version,omitempty"`
	ProtocolVersion string `json:"protocol_version,omitempty"`
	ToolCount       int    `json:"tool_count"`
	LatencyMS       int64  `json:"latency_ms"`
}

// MaskedHeaders returns a copy of Headers with sensitive values masked for safe display in GET responses.
func (c ServerConfig) MaskedHeaders() map[string]string {
	if len(c.Headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(c.Headers))
	for k, v := range c.Headers {
		if isSensitiveHeader(k) {
			out[k] = maskSecretValue(v)
		} else {
			out[k] = v
		}
	}
	return out
}

// MaskedCopy returns a deep copy of ServerConfig with sensitive header values masked.
func (c ServerConfig) MaskedCopy() ServerConfig {
	cp := c.clone()
	cp.Headers = c.MaskedHeaders()
	return cp
}

func (c ServerConfig) clone() ServerConfig {
	cp := c
	if len(c.Headers) > 0 {
		cp.Headers = make(map[string]string, len(c.Headers))
		maps.Copy(cp.Headers, c.Headers)
	} else {
		cp.Headers = nil
	}
	if len(c.Tools) > 0 {
		cp.Tools = make([]RemoteTool, len(c.Tools))
		for i, t := range c.Tools {
			cp.Tools[i] = t.clone()
		}
	} else {
		cp.Tools = nil
	}
	if c.LastSyncAt != nil {
		ts := *c.LastSyncAt
		cp.LastSyncAt = &ts
	}
	return cp
}

func (t RemoteTool) clone() RemoteTool {
	cp := t
	if t.InputSchema != nil {
		cp.InputSchema = cloneMap(t.InputSchema)
	}
	return cp
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneValue(v)
	}
	return dst
}

func cloneValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneMap(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = cloneValue(item)
		}
		return out
	default:
		return v
	}
}

func isSensitiveHeader(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	sensitiveTokens := []string{
		"auth",
		"token",
		"key",
		"secret",
		"pass",
		"cookie",
		"credential",
		"signature",
	}
	for _, tok := range sensitiveTokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

func maskSecretValue(val string) string {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return ""
	}
	// Preserve scheme prefix like "Bearer " or "Basic " while masking the credential part.
	if idx := strings.IndexByte(trimmed, ' '); idx > 0 && idx < len(trimmed)-1 {
		scheme := trimmed[:idx]
		secret := strings.TrimSpace(trimmed[idx+1:])
		return scheme + " " + maskToken(secret)
	}
	return maskToken(trimmed)
}

func maskToken(secret string) string {
	n := len(secret)
	if n <= 4 {
		return "****"
	}
	if n <= 8 {
		return "****" + secret[n-2:]
	}
	return secret[:2] + "****" + secret[n-4:]
}

// SanitizeIdentifier converts a free-form server or tool name into a lowercase snake_case identifier.
func SanitizeIdentifier(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return "unknown"
	}
	var b strings.Builder
	b.Grow(len(raw))
	lastUnderscore := false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
			lastUnderscore = false
		} else if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return "unknown"
	}
	return res
}

// MakeQualifiedToolName builds a canonical qualified tool name in the form mcp_<server>_<tool>.
func MakeQualifiedToolName(serverKey, toolName string) string {
	srv := SanitizeIdentifier(serverKey)
	tool := SanitizeIdentifier(toolName)
	return "mcp_" + srv + "_" + tool
}
