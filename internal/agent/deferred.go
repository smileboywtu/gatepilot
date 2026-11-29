package agent

import (
	"strings"
	"sync"
)

// DefaultDeferredMCPThreshold is the maximum number of enabled remote mcp_* tools
// attached directly to ToolBox.Definitions() before overflow MCP tools are moved
// into the DeferredToolRegistry and exposed via search_extra_tools / execute_extra_tool.
const DefaultDeferredMCPThreshold = 6

// DeferredToolRegistry stores overflow/deferred tool definitions that are omitted
// from the primary LLM tool schema list to preserve prompt budget, and discovered
// on demand via search_extra_tools and invoked via execute_extra_tool.
type DeferredToolRegistry struct {
	mu    sync.RWMutex
	tools map[string]ToolDefinition
	order []string
}

// NewDeferredToolRegistry creates an empty thread-safe DeferredToolRegistry.
func NewDeferredToolRegistry() *DeferredToolRegistry {
	return &DeferredToolRegistry{
		tools: make(map[string]ToolDefinition),
		order: make([]string, 0),
	}
}

// Replace atomically replaces all deferred tool definitions in stable order.
func (r *DeferredToolRegistry) Replace(defs []ToolDefinition) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.tools = make(map[string]ToolDefinition, len(defs))
	r.order = make([]string, 0, len(defs))
	for _, d := range defs {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		if _, exists := r.tools[name]; exists {
			continue
		}
		d.Name = name
		r.tools[name] = d
		r.order = append(r.order, name)
	}
}

// Register adds or updates a single deferred tool definition.
func (r *DeferredToolRegistry) Register(def ToolDefinition) {
	if r == nil {
		return
	}
	name := strings.TrimSpace(def.Name)
	if name == "" {
		return
	}
	def.Name = name

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[name]; !exists {
		r.order = append(r.order, name)
	}
	r.tools[name] = def
}

// Clear removes all registered deferred tools.
func (r *DeferredToolRegistry) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools = make(map[string]ToolDefinition)
	r.order = r.order[:0]
}

// Get returns a deferred tool definition by exact name.
func (r *DeferredToolRegistry) Get(name string) (ToolDefinition, bool) {
	if r == nil {
		return ToolDefinition{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.tools[strings.TrimSpace(name)]
	return d, ok
}

// Count returns the number of deferred tools currently registered.
func (r *DeferredToolRegistry) Count() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.order)
}

// List returns all deferred tool definitions in stable order.
func (r *DeferredToolRegistry) List() []ToolDefinition {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolDefinition, 0, len(r.order))
	for _, name := range r.order {
		if d, ok := r.tools[name]; ok {
			out = append(out, d)
		}
	}
	return out
}

// Search searches deferred tools by case-insensitive substring match against
// tool name and description. When query is empty, returns up to limit tools in
// registration order.
func (r *DeferredToolRegistry) Search(query string, limit int) []ToolDefinition {
	if r == nil {
		return nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	q := strings.ToLower(strings.TrimSpace(query))

	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]ToolDefinition, 0, min(limit, len(r.order)))
	for _, name := range r.order {
		d, ok := r.tools[name]
		if !ok {
			continue
		}
		if q == "" ||
			strings.Contains(strings.ToLower(d.Name), q) ||
			strings.Contains(strings.ToLower(d.Description), q) {
			out = append(out, d)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

// DeferredDiscoveryToolDefinitions returns the 2 compact discovery/invocation
// tool schemas exposed when remote MCP tools exceed DefaultDeferredMCPThreshold.
func DeferredDiscoveryToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "search_extra_tools",
			Description: "按关键词检索延迟加载的远端扩展工具（如 mcp_*），返回匹配工具的名称、功能描述与参数 JSON Schema。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"q": map[string]any{
						"type":        "string",
						"description": "可选搜索关键词（匹配工具名称或描述，留空返回前 limit 个可用扩展工具）",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "返回条数上限（默认 10，最大 50）",
					},
				},
			},
		},
		{
			Name:        "execute_extra_tool",
			Description: "按名称调用通过 search_extra_tools 发现的延迟加载扩展工具（所有调用均受 GatePilot 高危拦截与托管审批护栏约束）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tool_name": map[string]any{
						"type":        "string",
						"description": "待调用的延迟扩展工具完整名称（例如 mcp_srv_scan）",
					},
					"arguments": map[string]any{
						"type":        "object",
						"description": "传递给目标扩展工具的参数 JSON 对象",
					},
				},
				"required": []string{"tool_name"},
			},
		},
	}
}
