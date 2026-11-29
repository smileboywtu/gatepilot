package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
)

type toolIntentIDKey struct{}

// WithToolIntentID attaches an intentID to ctx for ToolBoxEinoTool.InvokableRun.
func WithToolIntentID(ctx context.Context, intentID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, toolIntentIDKey{}, strings.TrimSpace(intentID))
}

// ToolIntentIDFromContext retrieves the intentID previously attached with WithToolIntentID.
func ToolIntentIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(toolIntentIDKey{}).(string); ok {
		return v
	}
	return ""
}

// ToolDefinitionToEino converts a GatePilot ToolDefinition (JSON Schema) into an Eino *schema.ToolInfo.
func ToolDefinitionToEino(def ToolDefinition) (*schema.ToolInfo, error) {
	name := strings.TrimSpace(def.Name)
	if name == "" {
		return nil, fmt.Errorf("tool definition missing name")
	}

	params := def.Parameters
	if len(params) == 0 {
		params = map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
	}

	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("marshal parameters for tool %q: %w", name, err)
	}
	var js jsonschema.Schema
	if err := json.Unmarshal(raw, &js); err != nil {
		return nil, fmt.Errorf("unmarshal jsonschema for tool %q: %w", name, err)
	}
	if js.Type == "" && len(js.TypeEnhanced) == 0 {
		js.Type = "object"
	}

	return &schema.ToolInfo{
		Name:        name,
		Desc:        def.Description,
		ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&js),
	}, nil
}

// ToolDefinitionsToEino converts a slice of GatePilot ToolDefinitions into Eino []*schema.ToolInfo.
func ToolDefinitionsToEino(defs []ToolDefinition) ([]*schema.ToolInfo, error) {
	if len(defs) == 0 {
		return nil, nil
	}
	out := make([]*schema.ToolInfo, 0, len(defs))
	for _, def := range defs {
		info, err := ToolDefinitionToEino(def)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

// ToolBoxEinoTool adapts a single tool in GatePilot's ToolBox (built-in or remote mcp_*)
// to CloudWeGo Eino's tool.InvokableTool interface, preserving PreExecuteHook (Intercept/Custody),
// ToolRegistry enabled checks, and call_count metrics.
type ToolBoxEinoTool struct {
	tb       *ToolBox
	def      ToolDefinition
	info     *schema.ToolInfo
	intentID string
}

// Compile-time interface assertion.
var _ tool.InvokableTool = (*ToolBoxEinoTool)(nil)

// NewToolBoxEinoTool wraps a single ToolDefinition backed by tb into an Eino tool.InvokableTool.
func NewToolBoxEinoTool(tb *ToolBox, def ToolDefinition, defaultIntentID string) (*ToolBoxEinoTool, error) {
	if tb == nil {
		return nil, fmt.Errorf("toolbox is nil")
	}
	info, err := ToolDefinitionToEino(def)
	if err != nil {
		return nil, err
	}
	return &ToolBoxEinoTool{
		tb:       tb,
		def:      def,
		info:     info,
		intentID: strings.TrimSpace(defaultIntentID),
	}, nil
}

// Info implements tool.BaseTool.
func (t *ToolBoxEinoTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

// InvokableRun implements tool.InvokableTool, delegating execution to ToolBox.Execute
// so PreExecuteHook (Intercept/Custody), guardrails, recorder, and call_count are preserved.
func (t *ToolBoxEinoTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	intentID := ToolIntentIDFromContext(ctx)
	if intentID == "" {
		intentID = t.intentID
	}
	args := strings.TrimSpace(argumentsInJSON)
	if args == "" {
		args = "{}"
	}
	return t.tb.Execute(ctx, intentID, t.def.Name, args)
}

// NewEinoToolsFromToolBox converts all enabled tools in tb (built-in tools + remote mcp_* tools)
// into Eino tool.InvokableTool instances and matching *schema.ToolInfo descriptors.
func NewEinoToolsFromToolBox(tb *ToolBox, defaultIntentID string) ([]tool.InvokableTool, []*schema.ToolInfo, error) {
	if tb == nil {
		return nil, nil, fmt.Errorf("toolbox is nil")
	}
	defs := tb.Definitions()
	tools := make([]tool.InvokableTool, 0, len(defs))
	infos := make([]*schema.ToolInfo, 0, len(defs))
	for _, def := range defs {
		adapter, err := NewToolBoxEinoTool(tb, def, defaultIntentID)
		if err != nil {
			return nil, nil, err
		}
		tools = append(tools, adapter)
		infos = append(infos, adapter.info)
	}
	return tools, infos, nil
}
