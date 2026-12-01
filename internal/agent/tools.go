package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/smileboywtu/gatepilot/internal/browser"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/mail"
	"github.com/smileboywtu/gatepilot/internal/mcp"
	"github.com/smileboywtu/gatepilot/internal/netfp"
	"github.com/smileboywtu/gatepilot/internal/recorder"
)

// AssetInput describes an asset discovered by a worker agent.
type AssetInput struct {
	NodeType string         `json:"node_type"` // entry_point | endpoint | auth_method | defense_control
	Name     string         `json:"name"`
	ParentID string         `json:"parent_id,omitempty"`
	Relation string         `json:"relation,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// FactInput describes an observed fact linked to an intent and optional asset/traffic record.
type FactInput struct {
	IntentID   string `json:"intent_id"`
	Topic      string `json:"topic,omitempty"`
	AssetID    string `json:"asset_id,omitempty"`
	TrafficID  string `json:"traffic_id,omitempty"`
	Summary    string `json:"summary"`
	Detail     string `json:"detail,omitempty"`
	Confidence string `json:"confidence,omitempty"`
}

// FindingInput describes a confirmed vulnerability or defense weakness.
type FindingInput struct {
	IntentID    string   `json:"intent_id"`
	AssetID     string   `json:"asset_id,omitempty"`
	Severity    string   `json:"severity"` // critical | high | medium | low | info
	Title       string   `json:"title"`
	EntryPoint  string   `json:"entry_point"`
	AuthMethod  string   `json:"auth_method"`
	Summary     string   `json:"summary"`
	Remediation string   `json:"remediation"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
}

// TraceEntry is a worker activity step stored with a compact single-line summary
// plus an optional bounded full detail blob (returned only on explicit step_ids drill-down).
type TraceEntry struct {
	StepID    string    `json:"step_id,omitempty"`
	WorkerID  string    `json:"worker_id"`
	IntentID  string    `json:"intent_id"`
	Kind      string    `json:"kind,omitempty"`
	ToolName  string    `json:"tool_name,omitempty"`
	IsError   bool      `json:"is_error,omitempty"`
	Arguments string    `json:"arguments,omitempty"`
	Summary   string    `json:"summary"`
	Detail    string    `json:"detail,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// GraphSink bridges worker tool calls to the engine's dual graph and shared trace log.
type GraphSink interface {
	RecordAsset(ctx context.Context, input AssetInput) (string, error)
	RecordFact(ctx context.Context, input FactInput) (string, error)
	RecordFinding(ctx context.Context, input FindingInput) (string, error)
	SearchTraces(excludeIntentID, keyword string, limit int) []TraceEntry
}

// DomainToolHandler is an optional extension implemented by the engine's TaskRunner
// to execute task-scoped dual-graph query, trace inspection, and traffic evidence tools.
type DomainToolHandler interface {
	ExecuteDomainTool(ctx context.Context, toolName, rawArgs string) (string, error)
}

// ToolBoxConfig configures a worker ToolBox.
type ToolBoxConfig struct {
	Guard                *guardrails.Guard
	Store                db.Store
	BaseTransport        http.RoundTripper
	Meta                 recorder.Meta
	MailChannel          mail.VerificationChannel
	WebSearch            *WebSearcher
	MCPManager           *mcp.Manager
	BrowserManager       *browser.Manager
	Sink                 GraphSink
	HTTPTimeout          time.Duration
	ToolRegistry         *ToolRegistry
	AllowedTools         []string
	AllowedMCPServers    []string
	DeferredMCPThreshold int
	PreExecuteHook       func(ctx context.Context, intentID, toolName, rawArgs string) error
}

// ToolBox provides guarded HTTP, mail, web search, MCP, graph, and trace tools to autonomous worker agents.
// ALL target-probing HTTP traffic is routed strictly through guardrails.Guard + recorder.Transport.
type ToolBox struct {
	httpClient          *http.Client
	guard               *guardrails.Guard
	store               db.Store
	meta                recorder.Meta
	mailChannel         mail.VerificationChannel
	webSearcher         *WebSearcher
	mcpManager          *mcp.Manager
	browserManager      *browser.Manager
	sink                GraphSink
	toolRegistry        *ToolRegistry
	allowedTools        map[string]struct{}
	mcpServerRestricted bool
	allowedMCPServers   map[string]struct{}
	deferred            *DeferredToolRegistry
	deferredThreshold   int
	preExecuteHook      func(ctx context.Context, intentID, toolName, rawArgs string) error
}

type trafficCaptureKey struct{}

type trafficCapture struct {
	mu sync.Mutex
	id string
}

func (c *trafficCapture) set(id string) {
	c.mu.Lock()
	c.id = id
	c.mu.Unlock()
}

func (c *trafficCapture) get() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id
}

// capturingStore wraps db.Store to capture the generated TrafficRecord ID per request context
// without modifying internal/recorder.
type capturingStore struct {
	db.Store
}

func (s *capturingStore) SaveTraffic(ctx context.Context, rec db.TrafficRecord) error {
	if capVal, ok := ctx.Value(trafficCaptureKey{}).(*trafficCapture); ok && capVal != nil {
		capVal.set(rec.ID)
	}
	if s.Store != nil {
		return s.Store.SaveTraffic(ctx, rec)
	}
	return nil
}

// NewToolBox creates a ToolBox where every outbound HTTP call is enforced by Guard and recorded by Transport.
func NewToolBox(cfg ToolBoxConfig) *ToolBox {
	timeout := cfg.HTTPTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	baseRT := cfg.BaseTransport
	if _, alreadyNetFP := baseRT.(*netfp.DispatcherTransport); !alreadyNetFP {
		baseRT = netfp.NewDispatcherTransport(netfp.DispatcherConfig{
			Fallback: baseRT,
			Timeout:  timeout,
		})
	}
	transport := &recorder.Transport{
		Base:  baseRT,
		Guard: cfg.Guard,
		Store: &capturingStore{Store: cfg.Store},
		Meta:  cfg.Meta,
	}
	var allowed map[string]struct{}
	if len(cfg.AllowedTools) > 0 {
		allowed = make(map[string]struct{}, len(cfg.AllowedTools))
		for _, name := range cfg.AllowedTools {
			name = strings.TrimSpace(name)
			if name != "" {
				allowed[name] = struct{}{}
			}
		}
	}
	var allowedMCP map[string]struct{}
	mcpRestricted := false
	if cfg.AllowedMCPServers != nil {
		allowAll := false
		for _, sid := range cfg.AllowedMCPServers {
			if strings.TrimSpace(sid) == "*" {
				allowAll = true
				break
			}
		}
		if !allowAll {
			mcpRestricted = true
			allowedMCP = make(map[string]struct{}, len(cfg.AllowedMCPServers))
			for _, sid := range cfg.AllowedMCPServers {
				sid = strings.TrimSpace(sid)
				if sid != "" {
					allowedMCP[sid] = struct{}{}
				}
			}
		}
	}
	threshold := cfg.DeferredMCPThreshold
	if threshold <= 0 {
		threshold = DefaultDeferredMCPThreshold
	}
	return &ToolBox{
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   timeout,
		},
		guard:               cfg.Guard,
		store:               cfg.Store,
		meta:                cfg.Meta,
		mailChannel:         cfg.MailChannel,
		webSearcher:         cfg.WebSearch,
		mcpManager:          cfg.MCPManager,
		browserManager:      cfg.BrowserManager,
		sink:                cfg.Sink,
		toolRegistry:        cfg.ToolRegistry,
		allowedTools:        allowed,
		mcpServerRestricted: mcpRestricted,
		allowedMCPServers:   allowedMCP,
		deferred:            NewDeferredToolRegistry(),
		deferredThreshold:   threshold,
		preExecuteHook:      cfg.PreExecuteHook,
	}
}

// DeferredRegistry returns the ToolBox's DeferredToolRegistry for inspection or tests.
func (tb *ToolBox) DeferredRegistry() *DeferredToolRegistry {
	if tb == nil {
		return nil
	}
	return tb.deferred
}

func (tb *ToolBox) isMCPServerAllowed(serverID string) bool {
	if tb == nil || !tb.mcpServerRestricted {
		return true
	}
	_, ok := tb.allowedMCPServers[strings.TrimSpace(serverID)]
	return ok
}

func (tb *ToolBox) syncDeferredMCPTools() (directMCP []ToolDefinition, deferredActive bool) {
	if tb == nil || tb.mcpManager == nil {
		return nil, tb != nil && tb.deferred.Count() > 0
	}
	enabled := tb.mcpManager.ListEnabledTools()
	mcpDefs := make([]ToolDefinition, 0, len(enabled))
	for _, rt := range enabled {
		if !tb.isMCPServerAllowed(rt.ServerID) {
			continue
		}
		if !tb.isToolEnabled(rt.QualifiedName) {
			continue
		}
		desc := strings.TrimSpace(rt.Description)
		if desc == "" {
			desc = fmt.Sprintf("MCP 远端工具 %s", rt.Name)
		}
		params := rt.InputSchema
		if len(params) == 0 {
			params = map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			}
		}
		mcpDefs = append(mcpDefs, ToolDefinition{
			Name:        rt.QualifiedName,
			Description: desc,
			Parameters:  params,
		})
	}
	threshold := tb.deferredThreshold
	if threshold <= 0 {
		threshold = DefaultDeferredMCPThreshold
	}
	if len(mcpDefs) > threshold {
		tb.deferred.Replace(mcpDefs)
		return nil, true
	}
	tb.deferred.Clear()
	return mcpDefs, false
}

// Definitions returns the JSON Schema tool definitions exposed to Worker LLMs,
// respecting ToolRegistry enabled flags, optional per-agent AllowedTools, and enabled MCP remote tools.
// When enabled MCP tools exceed DefaultDeferredMCPThreshold, overflow MCP tools are moved to
// DeferredToolRegistry and replaced in the primary schema by search_extra_tools & execute_extra_tool.
func (tb *ToolBox) Definitions() []ToolDefinition {
	all := allWorkerToolDefinitions()
	out := make([]ToolDefinition, 0, len(all))
	for _, d := range all {
		if tb != nil && !tb.isToolEnabled(d.Name) {
			continue
		}
		out = append(out, d)
	}
	if tb != nil {
		directMCP, deferredActive := tb.syncDeferredMCPTools()
		if deferredActive {
			for _, d := range DeferredDiscoveryToolDefinitions() {
				if !tb.isToolEnabled(d.Name) {
					continue
				}
				out = append(out, d)
			}
		} else {
			out = append(out, directMCP...)
		}
	}
	return out
}

func (tb *ToolBox) isToolEnabled(name string) bool {
	if tb.toolRegistry != nil && !tb.toolRegistry.IsEnabled(name) {
		return false
	}
	if len(tb.allowedTools) > 0 {
		if strings.HasPrefix(name, "mcp_") && tb.mcpManager != nil {
			return true
		}
		if (name == "search_extra_tools" || name == "execute_extra_tool") && (tb.mcpManager != nil || tb.deferred.Count() > 0) {
			return true
		}
		_, ok := tb.allowedTools[name]
		return ok
	}
	return true
}

func defaultWorkerToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "fetch_page_and_js",
			Description: "抓取目标 URL 的 HTML 页面及同源 JS 脚本，动态提取表单、输入字段、认证/注册/发码/校验相关链接与 API 路径，以及验证码/设备指纹线索。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "要抓取的目标页面 URL（必须在授权域名范围内）",
					},
					"max_scripts": map[string]any{
						"type":        "integer",
						"description": "最多抓取并分析的外部同源 JS 文件数量（1-10，默认 5）",
					},
				},
				"required": []string{"url"},
			},
		},
		{
			Name:        "http_probe",
			Description: "通过 GatePilot 护栏与流量染色通道发送受控 HTTP 探测请求，支持 repeat（1-10）、L0 被动传输指纹伪造（JA3/JA4 + Akamai HTTP/2 + 有序浏览器头）与跨层矛盾对照，返回状态码、协议、响应头、Set-Cookie 摘要、响应体摘要、耗时与 traffic_id。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"method": map[string]any{
						"type":        "string",
						"description": "HTTP 方法，如 GET、POST、PUT、OPTIONS",
					},
					"url": map[string]any{
						"type":        "string",
						"description": "目标完整 URL",
					},
					"headers": map[string]any{
						"type":        "object",
						"description": "可选请求头键值对（会覆写 header_profile 中的同名默认头，适合注入 X-Forwarded-For、Cookie 或自定义 UA）",
					},
					"body": map[string]any{
						"type":        "string",
						"description": "可选请求体字符串（JSON 或表单）",
					},
					"repeat": map[string]any{
						"type":        "integer",
						"description": "重复发送次数（1-10，默认 1，用于验证频控与重放行为）",
					},
					"tls_profile": map[string]any{
						"type":        "string",
						"enum":        netfp.SupportedTLSProfiles(),
						"description": "可选 TLS (JA3/JA4) + HTTP/2 被动指纹档位（默认 go_default；可选 chrome_win / chrome_mac / safari_mac / firefox_win / safari_ios / okhttp_android / random）",
					},
					"header_profile": map[string]any{
						"type":        "string",
						"enum":        netfp.SupportedHeaderProfiles(),
						"description": "可选有序浏览器请求头档位（默认 raw；可选 chrome_win / chrome_mac / safari_mac / firefox_win / safari_ios / okhttp_android；与 tls_profile 错配可测跨层一致性校验）",
					},
					"rotate_profiles": map[string]any{
						"type":        "boolean",
						"description": "配合 repeat > 1 使用，每次探测自动轮换不同 TLS/浏览器指纹档位，用于检测服务端是否按 JA3/JA4 聚类限流",
					},
				},
				"required": []string{"url"},
			},
		},
		{
			Name:        "browser_probe",
			Description: "通过受控 Chromium (CDP) 执行 L1 真实浏览器环境/指纹伪造、JS 注入、本地安全状态（Cookie/LocalStorage/SessionStorage）操控与 L2 端到端自动化页面交互。全链路自动受 Guardrails 护栏、流量染色与 Recorder 录制管控，并返回风控采集面遥测（fingerprint_telemetry）、完整原始安全状态（security_state，可直接提取风控 Token 喂给 http_probe 做 L1→L0 重放）与 captured_traffic（含 traffic_id）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "要访问的目标页面 URL（必须在授权域名范围内）",
					},
					"session_id": map[string]any{
						"type":        "string",
						"description": "可选会话 ID；传入后保留 Incognito 上下文（如发码后等邮件再回填验证码），留空则单次执行完销毁",
					},
					"profile": map[string]any{
						"type":        "object",
						"description": "L1 环境与指纹配置档：支持 preset（plain_headless / stealth_win_chrome / stealth_mac_chrome / stealth_android_h5 / mismatch_env），及细粒度覆写 hide_automation、anti_debug、canvas_mode（native/seeded_noise/random_noise）、webgl_mode（native/spoof_gpu）、audio_mode（native/seeded_noise）、fp_seed、user_agent、platform、cpu_cores、device_memory、timezone、locale、webgl_vendor、webgl_renderer",
						"properties": map[string]any{
							"preset":          map[string]any{"type": "string", "enum": browser.SupportedPresets()},
							"hide_automation": map[string]any{"type": "boolean"},
							"anti_debug":      map[string]any{"type": "boolean"},
							"canvas_mode":     map[string]any{"type": "string", "enum": []string{"native", "seeded_noise", "random_noise"}},
							"webgl_mode":      map[string]any{"type": "string", "enum": []string{"native", "spoof_gpu"}},
							"audio_mode":      map[string]any{"type": "string", "enum": []string{"native", "seeded_noise"}},
							"fp_seed":         map[string]any{"type": "string"},
							"user_agent":      map[string]any{"type": "string"},
							"platform":        map[string]any{"type": "string"},
							"cpu_cores":       map[string]any{"type": "integer"},
							"device_memory":   map[string]any{"type": "integer"},
							"timezone":        map[string]any{"type": "string"},
							"locale":          map[string]any{"type": "string"},
							"webgl_vendor":    map[string]any{"type": "string"},
							"webgl_renderer":  map[string]any{"type": "string"},
						},
					},
					"observe_fingerprints": map[string]any{
						"type":        "boolean",
						"description": "是否启用只读风控采集探针（默认 true），自动记录目标 JS 访问的指纹 API 与 Storage Key",
					},
					"init_script": map[string]any{
						"type":        "string",
						"description": "可选前置注入 JS（文档加载前执行），用于 Hook 风控 SDK 或自定义环境覆写",
					},
					"eval_script": map[string]any{
						"type":        "string",
						"description": "可选后置求值 JS（页面操作后执行），用于提取页面内存中的签名/Token 或状态",
					},
					"storage_ops": map[string]any{
						"type":        "object",
						"description": "L1 客户端安全状态操控：clear_before（none/all/cookies/storage）、inject_cookies、strip_cookies、inject_local_storage、strip_local_storage、inject_session_storage、strip_session_storage",
					},
					"interaction_mode": map[string]any{
						"type":        "string",
						"enum":        []string{"instant", "human_like"},
						"description": "L2 交互节奏模式：instant（零延迟直填直点）或 human_like（完整焦点与短延迟停顿）",
					},
					"actions": map[string]any{
						"type":        "array",
						"description": "L2 页面交互步骤数组，每项含 type（goto/wait/fill/click/press/eval）及对应 url/selector/value/key/wait_ms/script",
						"items": map[string]any{
							"type": "object",
						},
					},
					"timeout_seconds": map[string]any{
						"type":        "integer",
						"description": "单次执行超时秒数（默认 30，最大 120）",
					},
				},
				"required": []string{"url"},
			},
		},
		{
			Name:        "web_search",
			Description: "通过已配置的联网搜索引擎（DuckDuckGo / Tavily / Serper / Brave / SearXNG）检索目标公开文档、登录/注册接口线索或第三方风控组件信息。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "搜索关键词或查询语句",
					},
					"max_results": map[string]any{
						"type":        "integer",
						"description": "返回结果数量上限（1-20，默认 5）",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "mail_allocate",
			Description: "向已配置的邮件验证通道申请一个临时测试邮箱地址。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prefix": map[string]any{
						"type":        "string",
						"description": "邮箱前缀（可选）",
					},
				},
			},
		},
		{
			Name:        "mail_wait_code",
			Description: "等待指定测试邮箱收到验证邮件并自动提取验证码或激活链接。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"recipient": map[string]any{
						"type":        "string",
						"description": "由 mail_allocate 分配的邮箱地址",
					},
					"timeout_seconds": map[string]any{
						"type":        "integer",
						"description": "等待超时秒数（默认 30，最大 120）",
					},
				},
				"required": []string{"recipient"},
			},
		},
		{
			Name:        "record_asset",
			Description: "将新发现的资产按 公司(company) -> 域名(domain) -> URL(url) -> 防护控件(defense_control) 层次写入任务的资产图谱。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"node_type": map[string]any{
						"type":        "string",
						"enum":        []string{"company", "domain", "url", "endpoint", "entry_point", "auth_method", "defense_control"},
						"description": "资产节点类型（推荐 url 或 defense_control，系统会自动补全 company -> domain -> url 三级拓扑）",
					},
					"name": map[string]any{
						"type":        "string",
						"description": "资产名称（如 POST /api/register、接口路径或风控组件名）",
					},
					"parent_id": map[string]any{
						"type":        "string",
						"description": "可选关联父资产 ID",
					},
					"relation": map[string]any{
						"type":        "string",
						"description": "可选关系名（owns / exposes / protected_by）",
					},
					"metadata": map[string]any{
						"type":        "object",
						"description": "附加元数据（如 company、domain、url、method、entry_type、auth_method）",
					},
				},
				"required": []string{"node_type", "name"},
			},
		},
		{
			Name:        "record_fact",
			Description: "向探索图谱写入一条经工具观测证实的高信噪比阶段性事实（Fact）。请按主题/接口归并多轮观测后再记录，不要每次探测或单次 404 都碎片化调用；若同意图下传入相同 topic、相同 asset_id 或高相似摘要，后端会自动归并到已有事实节点。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"intent_id": map[string]any{
						"type":        "string",
						"description": "所属探索意图 ID（可省略，默认当前意图）",
					},
					"topic": map[string]any{
						"type":        "string",
						"description": "可选归并主题键（如「注册入口测绘」「短信频控机制」「图形验证码校验」）；同意图下相同 topic 的多次观测会自动归并到同一事实节点",
					},
					"asset_id": map[string]any{
						"type":        "string",
						"description": "关联的资产节点 ID（可选，同意图同资产的观测也会自动归并）",
					},
					"traffic_id": map[string]any{
						"type":        "string",
						"description": "佐证该事实的流量记录 ID（可选，归并时自动追加到 traffic_ids）",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "简明事实摘要（概括该主题/接口的综合结论）",
					},
					"detail": map[string]any{
						"type":        "string",
						"description": "详细观察内容（可汇总多步验证结果与关键响应）",
					},
					"confidence": map[string]any{
						"type":        "string",
						"enum":        []string{"high", "medium", "low"},
						"description": "置信度",
					},
				},
				"required": []string{"summary"},
			},
		},
		{
			Name:        "record_finding",
			Description: "记录一条经证据证实的注册防御缺陷或漏洞（Finding）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"intent_id": map[string]any{
						"type":        "string",
						"description": "所属意图 ID（可省略，默认当前意图）",
					},
					"asset_id": map[string]any{
						"type":        "string",
						"description": "关联资产 ID（可选）",
					},
					"severity": map[string]any{
						"type":        "string",
						"enum":        []string{"critical", "high", "medium", "low", "info"},
						"description": "风险等级",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "缺陷标题",
					},
					"entry_point": map[string]any{
						"type":        "string",
						"description": "受影响入口或接口路径",
					},
					"auth_method": map[string]any{
						"type":        "string",
						"description": "涉及的认证方式（如 email / sms / password / api）",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "请严格按以下两段 Markdown 结构编写：\n### 技术成因\n简明说明服务端缺失了哪项校验/防线及根本原因；\n### 复现步骤\n按编号列出可复现的请求与响应验证过程（每步注明对应 traffic_id）。",
					},
					"remediation": map[string]any{
						"type":        "string",
						"description": "可落地的分条修复建议（使用 Markdown 列表）",
					},
					"evidence_ids": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "关联的 traffic_id 列表",
					},
				},
				"required": []string{"severity", "title", "summary", "remediation"},
			},
		},
		{
			Name:        "search_worker_traces",
			Description: "按关键词检索同一任务中其他 Worker 的执行过程（自动排除自身意图，同时检索摘要与完整输出），仅返回单行摘要（≤100字）与 step_id；如需查看某步完整输出，再用 get_worker_trace(intent_id, step_ids=[...]) 下钻。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"keyword": map[string]any{
						"type":        "string",
						"description": "搜索关键词（在摘要、完整输出、参数与工具名中检索；留空返回其他 Worker 最近轨迹）",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "返回条数上限（默认 10，最大 50）",
					},
				},
			},
		},
	}
}

func allWorkerToolDefinitions() []ToolDefinition {
	return append(defaultWorkerToolDefinitions(), SharedDomainToolDefinitions()...)
}

// Execute dispatches a tool call by name and returns a JSON-encoded result string.
func (tb *ToolBox) Execute(ctx context.Context, intentID, toolName, rawArgs string) (string, error) {
	if !tb.isToolEnabled(toolName) {
		return "", fmt.Errorf("tool %s is disabled", toolName)
	}
	if strings.TrimSpace(rawArgs) == "" {
		rawArgs = "{}"
	}
	if tb.preExecuteHook != nil {
		if err := tb.preExecuteHook(ctx, intentID, toolName, rawArgs); err != nil {
			return "", err
		}
	}
	if tb.toolRegistry != nil {
		tb.toolRegistry.IncrementCallCount(toolName)
	}
	switch toolName {
	case "fetch_page_and_js":
		return tb.execFetchPageAndJS(ctx, rawArgs)
	case "http_probe":
		return tb.execHTTPProbe(ctx, rawArgs)
	case "browser_probe":
		return tb.execBrowserProbe(ctx, rawArgs)
	case "web_search":
		return tb.execWebSearch(ctx, rawArgs)
	case "mail_allocate":
		return tb.execMailAllocate(ctx, rawArgs)
	case "mail_wait_code":
		return tb.execMailWaitCode(ctx, rawArgs)
	case "record_asset":
		return tb.execRecordAsset(ctx, rawArgs)
	case "record_fact":
		return tb.execRecordFact(ctx, intentID, rawArgs)
	case "record_finding":
		return tb.execRecordFinding(ctx, intentID, rawArgs)
	case "search_worker_traces":
		return tb.execSearchTraces(intentID, rawArgs)
	case "get_target_context",
		"list_untested_assets",
		"list_assets",
		"list_companies",
		"list_facts",
		"list_findings",
		"node_detail",
		"list_worker_traces",
		"get_worker_trace",
		"get_worker_output",
		"query_traffic",
		"get_traffic_detail",
		"bind_finding_traffic":
		return tb.execDomainTool(ctx, toolName, rawArgs)
	case "search_extra_tools":
		return tb.execSearchExtraTools(rawArgs)
	case "execute_extra_tool":
		return tb.execExecuteExtraTool(ctx, intentID, rawArgs)
	default:
		if strings.HasPrefix(toolName, "mcp_") && tb.mcpManager != nil {
			return tb.execMCPTool(ctx, toolName, rawArgs)
		}
		return "", fmt.Errorf("unknown tool: %s", toolName)
	}
}

func (tb *ToolBox) execSearchExtraTools(rawArgs string) (string, error) {
	if tb.mcpManager != nil {
		tb.syncDeferredMCPTools()
	}
	var args struct {
		Q     string `json:"q"`
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", fmt.Errorf("invalid search_extra_tools args: %w", err)
	}
	q := strings.TrimSpace(args.Q)
	if q == "" {
		q = strings.TrimSpace(args.Query)
	}
	matches := tb.deferred.Search(q, args.Limit)
	if matches == nil {
		matches = []ToolDefinition{}
	}
	return mustJSON(map[string]any{
		"total_deferred": tb.deferred.Count(),
		"matched":        len(matches),
		"tools":          matches,
	}), nil
}

func (tb *ToolBox) execExecuteExtraTool(ctx context.Context, intentID, rawArgs string) (string, error) {
	if tb.mcpManager != nil {
		tb.syncDeferredMCPTools()
	}
	var args struct {
		ToolName  string          `json:"tool_name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", fmt.Errorf("invalid execute_extra_tool args: %w", err)
	}
	targetName := strings.TrimSpace(args.ToolName)
	if targetName == "" {
		return "", errors.New("tool_name is required")
	}
	if targetName == "execute_extra_tool" || targetName == "search_extra_tools" {
		return "", fmt.Errorf("cannot recursively invoke %s via execute_extra_tool", targetName)
	}
	if _, ok := tb.deferred.Get(targetName); !ok {
		return "", fmt.Errorf("deferred tool %q not found; call search_extra_tools to discover available tools", targetName)
	}
	if !tb.isToolEnabled(targetName) {
		return "", fmt.Errorf("tool %s is disabled", targetName)
	}

	targetArgs := "{}"
	trimmedArgs := strings.TrimSpace(string(args.Arguments))
	if trimmedArgs != "" && trimmedArgs != "null" {
		// Support both JSON object arguments and string-encoded JSON arguments.
		if strings.HasPrefix(trimmedArgs, `"`) {
			var asStr string
			if err := json.Unmarshal(args.Arguments, &asStr); err != nil {
				return "", fmt.Errorf("invalid execute_extra_tool arguments string: %w", err)
			}
			asStr = strings.TrimSpace(asStr)
			if asStr != "" {
				targetArgs = asStr
			}
		} else {
			targetArgs = trimmedArgs
		}
	}

	// Enforce Intercept / Custody PreExecuteHook on the underlying deferred tool name!
	if tb.preExecuteHook != nil {
		if err := tb.preExecuteHook(ctx, intentID, targetName, targetArgs); err != nil {
			return "", err
		}
	}
	if tb.toolRegistry != nil {
		tb.toolRegistry.IncrementCallCount(targetName)
	}
	if strings.HasPrefix(targetName, "mcp_") && tb.mcpManager != nil {
		return tb.execMCPTool(ctx, targetName, targetArgs)
	}
	return "", fmt.Errorf("no executor configured for deferred tool %s", targetName)
}

func (tb *ToolBox) execDomainTool(ctx context.Context, toolName, rawArgs string) (string, error) {
	if tb.sink == nil {
		return "", fmt.Errorf("domain tool handler is not configured for %s", toolName)
	}
	handler, ok := tb.sink.(DomainToolHandler)
	if !ok {
		return "", fmt.Errorf("graph sink does not support domain tool %s", toolName)
	}
	return handler.ExecuteDomainTool(ctx, toolName, rawArgs)
}

func (tb *ToolBox) execMCPTool(ctx context.Context, toolName, rawArgs string) (string, error) {
	if tb.mcpServerRestricted {
		allowed := false
		for _, rt := range tb.mcpManager.ListEnabledTools() {
			if rt.QualifiedName == toolName && tb.isMCPServerAllowed(rt.ServerID) {
				allowed = true
				break
			}
		}
		if !allowed {
			return "", fmt.Errorf("mcp tool %s is not bound to this agent", toolName)
		}
	}
	args := make(map[string]any)
	if strings.TrimSpace(rawArgs) != "" && strings.TrimSpace(rawArgs) != "{}" {
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return "", fmt.Errorf("invalid mcp tool %s args: %w", toolName, err)
		}
	}
	res, err := tb.mcpManager.CallTool(ctx, toolName, args)
	if err != nil {
		return "", err
	}
	return mustJSON(map[string]any{
		"tool":     toolName,
		"is_error": res.IsError,
		"text":     res.Text(),
		"content":  res.Content,
	}), nil
}

// --- Tool implementations ---

type fetchPageArgs struct {
	URL        string `json:"url"`
	MaxScripts int    `json:"max_scripts"`
}

type discoveredForm struct {
	Action string   `json:"action"`
	Method string   `json:"method"`
	Inputs []string `json:"inputs"`
}

type fetchPageResult struct {
	URL                 string           `json:"url"`
	StatusCode          int              `json:"status_code"`
	TrafficID           string           `json:"traffic_id"`
	Forms               []discoveredForm `json:"forms"`
	Links               []string         `json:"links"`
	ScriptsScanned      []string         `json:"scripts_scanned"`
	ScriptsSkipped      []string         `json:"scripts_skipped,omitempty"`
	DiscoveredEndpoints []string         `json:"discovered_endpoints"`
	DefenseClues        []string         `json:"defense_clues"`
	BodySnippet         string           `json:"body_snippet"`
}

var (
	reFormTag     = regexp.MustCompile(`(?is)<form\b([^>]*)>(.*?)</form>`)
	reInputTag    = regexp.MustCompile(`(?is)<input\b([^>]*)>`)
	reAnchorHref  = regexp.MustCompile(`(?is)<a\b[^>]*href\s*=\s*["']([^"']+)["']`)
	reScriptTag   = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	reAttrAction  = regexp.MustCompile(`(?i)\baction\s*=\s*["']([^"']*)["']`)
	reAttrMethod  = regexp.MustCompile(`(?i)\bmethod\s*=\s*["']([^"']*)["']`)
	reAttrName    = regexp.MustCompile(`(?i)\bname\s*=\s*["']([^"']+)["']`)
	reAttrType    = regexp.MustCompile(`(?i)\btype\s*=\s*["']([^"']+)["']`)
	reAttrSrc     = regexp.MustCompile(`(?i)\bsrc\s*=\s*["']([^"']+)["']`)
	reAPIPath     = regexp.MustCompile(`["'\x60]((?:/[a-zA-Z0-9._-]+){2,}(?:\?[a-zA-Z0-9_=&%-]+)?)["'\x60]`)
	reFullAPIURL  = regexp.MustCompile(`["'\x60](https?://[a-zA-Z0-9._:-]+(?:/[a-zA-Z0-9._-]+){1,})["'\x60]`)
	reDefenseHint = regexp.MustCompile(`(?i)\b(x-forwarded-for|x-real-ip|x-device-id|x-fingerprint|device[_-]?id|fingerprint|captcha|recaptcha|turnstile|geetest|hcaptcha|slider|csrf|nonce|signature|verify[_-]?code|send[_-]?code|otp|sms[_-]?code|rate[_-]?limit)\b`)
)

func (tb *ToolBox) execFetchPageAndJS(ctx context.Context, rawArgs string) (string, error) {
	var args fetchPageArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", fmt.Errorf("invalid fetch_page_and_js args: %w", err)
	}
	targetURL := strings.TrimSpace(args.URL)
	if targetURL == "" {
		return "", errors.New("url is required")
	}
	baseParsed, err := url.Parse(targetURL)
	if err != nil || baseParsed.Scheme == "" || baseParsed.Host == "" {
		return "", fmt.Errorf("invalid url: %s", targetURL)
	}
	maxScripts := args.MaxScripts
	if maxScripts <= 0 {
		maxScripts = 5
	}
	if maxScripts > 10 {
		maxScripts = 10
	}

	fetchCtx := recorder.WithProbeMeta(ctx, map[string]string{
		"source":         "fetch_page_and_js",
		"tls_profile":    netfp.TLSProfileGoDefault,
		"header_profile": netfp.HeaderProfileRaw,
	})
	status, _, body, trafficID, _, err := tb.doRequest(fetchCtx, http.MethodGet, targetURL, nil, "")
	if err != nil {
		return "", err
	}

	forms := extractForms(body, baseParsed)
	links := extractRelevantLinks(body, baseParsed)
	inlineScripts, scriptURLs := extractScripts(body, baseParsed)

	endpointSet := make(map[string]struct{})
	clueSet := make(map[string]struct{})

	for _, f := range forms {
		if f.Action != "" {
			endpointSet[f.Action] = struct{}{}
		}
	}
	scanTextForClues(body, endpointSet, clueSet)
	for _, inline := range inlineScripts {
		scanTextForClues(inline, endpointSet, clueSet)
	}

	scanned := make([]string, 0, min(len(scriptURLs), maxScripts))
	skipped := make([]string, 0)
	for _, sURL := range scriptURLs {
		if len(scanned) >= maxScripts {
			break
		}
		parsedScript, parseErr := url.Parse(sURL)
		if parseErr != nil || !strings.EqualFold(parsedScript.Host, baseParsed.Host) {
			skipped = append(skipped, sURL)
			continue
		}
		_, _, jsBody, _, _, jsErr := tb.doRequest(fetchCtx, http.MethodGet, sURL, nil, "")
		if jsErr != nil {
			skipped = append(skipped, fmt.Sprintf("%s (%v)", sURL, jsErr))
			continue
		}
		scanned = append(scanned, sURL)
		scanTextForClues(jsBody, endpointSet, clueSet)
	}

	res := fetchPageResult{
		URL:                 targetURL,
		StatusCode:          status,
		TrafficID:           trafficID,
		Forms:               forms,
		Links:               links,
		ScriptsScanned:      scanned,
		ScriptsSkipped:      skipped,
		DiscoveredEndpoints: sortedKeys(endpointSet),
		DefenseClues:        sortedKeys(clueSet),
		BodySnippet:         truncateString(body, 1500),
	}
	return mustJSON(res), nil
}

type httpProbeArgs struct {
	Method         string            `json:"method"`
	URL            string            `json:"url"`
	Headers        map[string]string `json:"headers"`
	Body           string            `json:"body"`
	Repeat         int               `json:"repeat"`
	TLSProfile     string            `json:"tls_profile,omitempty"`
	HeaderProfile  string            `json:"header_profile,omitempty"`
	RotateProfiles bool              `json:"rotate_profiles,omitempty"`
}

type probeCookieInfo struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain,omitempty"`
	Path     string `json:"path,omitempty"`
	HttpOnly bool   `json:"http_only,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
	SameSite string `json:"same_site,omitempty"`
}

type httpProbeAttempt struct {
	Attempt       int               `json:"attempt"`
	TLSProfile    string            `json:"tls_profile,omitempty"`
	HeaderProfile string            `json:"header_profile,omitempty"`
	Protocol      string            `json:"protocol,omitempty"`
	StatusCode    int               `json:"status_code,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	SetCookies    []probeCookieInfo `json:"set_cookies,omitempty"`
	BodySnippet   string            `json:"body_snippet,omitempty"`
	LatencyMs     int64             `json:"latency_ms"`
	TrafficID     string            `json:"traffic_id,omitempty"`
	Error         string            `json:"error,omitempty"`
}

type httpProbeResult struct {
	Method   string             `json:"method"`
	URL      string             `json:"url"`
	Repeat   int                `json:"repeat"`
	Attempts []httpProbeAttempt `json:"attempts"`
}

func (tb *ToolBox) execHTTPProbe(ctx context.Context, rawArgs string) (string, error) {
	var args httpProbeArgs
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", fmt.Errorf("invalid http_probe args: %w", err)
	}
	targetURL := strings.TrimSpace(args.URL)
	if targetURL == "" {
		return "", errors.New("url is required")
	}
	method := strings.ToUpper(strings.TrimSpace(args.Method))
	if method == "" {
		method = http.MethodGet
	}
	repeat := args.Repeat
	if repeat <= 0 {
		repeat = 1
	}
	if repeat > 10 {
		repeat = 10
	}

	res := httpProbeResult{
		Method:   method,
		URL:      targetURL,
		Repeat:   repeat,
		Attempts: make([]httpProbeAttempt, 0, repeat),
	}

	rotation := netfp.RotationProfiles()
	baseTLS := netfp.NormalizeTLSProfile(args.TLSProfile)
	baseHeader := netfp.NormalizeHeaderProfile(args.HeaderProfile)

	for i := 1; i <= repeat; i++ {
		tlsProf := baseTLS
		hdrProf := baseHeader
		if args.RotateProfiles && len(rotation) > 0 {
			rotated := rotation[(i-1)%len(rotation)]
			tlsProf = rotated
			if baseHeader == netfp.HeaderProfileRaw {
				hdrProf = rotated
			}
		} else if tlsProf == netfp.TLSProfileRandom {
			tlsProf = netfp.PickRandomTLSProfile()
		}

		attemptCtx := netfp.WithOptions(ctx, netfp.Options{
			TLSProfile:    tlsProf,
			HeaderProfile: hdrProf,
		})
		probeMeta := map[string]string{
			"source":         "http_probe",
			"tls_profile":    tlsProf,
			"header_profile": hdrProf,
		}
		attemptCtx = recorder.WithProbeMeta(attemptCtx, probeMeta)

		status, proto, hdrs, cookies, body, trafficID, latencyMs, err := tb.doRequestDetailed(attemptCtx, method, targetURL, args.Headers, args.Body)
		att := httpProbeAttempt{
			Attempt:       i,
			TLSProfile:    tlsProf,
			HeaderProfile: hdrProf,
			Protocol:      proto,
			LatencyMs:     latencyMs,
			TrafficID:     trafficID,
		}
		if err != nil {
			att.Error = err.Error()
			res.Attempts = append(res.Attempts, att)
			if errors.Is(err, guardrails.ErrBudgetExceeded) ||
				errors.Is(err, guardrails.ErrStopLossTriggered) ||
				errors.Is(err, guardrails.ErrOutOfScopeHost) ||
				errors.Is(err, guardrails.ErrOutOfScopePath) ||
				errors.Is(err, guardrails.ErrUnauthorizedTarget) {
				break
			}
			continue
		}
		att.StatusCode = status
		att.Headers = flattenHeaders(hdrs)
		att.SetCookies = cookies
		att.BodySnippet = truncateString(body, 1200)
		res.Attempts = append(res.Attempts, att)
	}

	return mustJSON(res), nil
}

func (tb *ToolBox) doRequest(
	ctx context.Context,
	method string,
	targetURL string,
	headers map[string]string,
	body string,
) (status int, respHeaders http.Header, respBody string, trafficID string, latencyMs int64, err error) {
	status, _, respHeaders, _, respBody, trafficID, latencyMs, err = tb.doRequestDetailed(ctx, method, targetURL, headers, body)
	return status, respHeaders, respBody, trafficID, latencyMs, err
}

func (tb *ToolBox) doRequestDetailed(
	ctx context.Context,
	method string,
	targetURL string,
	headers map[string]string,
	body string,
) (status int, proto string, respHeaders http.Header, setCookies []probeCookieInfo, respBody string, trafficID string, latencyMs int64, err error) {
	capHolder := &trafficCapture{}
	reqCtx := context.WithValue(ctx, trafficCaptureKey{}, capHolder)

	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, targetURL, bodyReader)
	if err != nil {
		return 0, "", nil, nil, "", "", 0, fmt.Errorf("build http request: %w", err)
	}
	for k, v := range headers {
		if strings.TrimSpace(k) == "" {
			continue
		}
		req.Header.Set(k, v)
	}
	if body != "" && req.Header.Get("Content-Type") == "" {
		trimmed := strings.TrimSpace(body)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			req.Header.Set("Content-Type", "application/json")
		} else {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	}

	start := time.Now()
	resp, err := tb.httpClient.Do(req)
	latencyMs = time.Since(start).Milliseconds()
	trafficID = capHolder.get()
	if err != nil {
		return 0, "", nil, nil, "", trafficID, latencyMs, err
	}
	defer func() { _ = resp.Body.Close() }()

	if respCookies := resp.Cookies(); len(respCookies) > 0 {
		setCookies = make([]probeCookieInfo, 0, len(respCookies))
		for _, c := range respCookies {
			setCookies = append(setCookies, probeCookieInfo{
				Name:     c.Name,
				Value:    c.Value,
				Domain:   c.Domain,
				Path:     c.Path,
				HttpOnly: c.HttpOnly,
				Secure:   c.Secure,
				SameSite: formatSameSite(c.SameSite),
			})
		}
	}

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if readErr != nil {
		return resp.StatusCode, resp.Proto, resp.Header, setCookies, "", trafficID, latencyMs, readErr
	}
	return resp.StatusCode, resp.Proto, resp.Header, setCookies, string(raw), trafficID, latencyMs, nil
}

func formatSameSite(mode http.SameSite) string {
	switch mode {
	case http.SameSiteLaxMode:
		return "Lax"
	case http.SameSiteStrictMode:
		return "Strict"
	case http.SameSiteNoneMode:
		return "None"
	default:
		return ""
	}
}

func (tb *ToolBox) execBrowserProbe(ctx context.Context, rawArgs string) (string, error) {
	if tb.browserManager == nil {
		return mustJSON(browser.ProbeResult{
			Available: false,
			Message:   "浏览器运行时管理器未初始化（L0 http_probe 不受影响）",
		}), nil
	}
	var req browser.ProbeRequest
	if err := json.Unmarshal([]byte(rawArgs), &req); err != nil {
		return "", fmt.Errorf("invalid browser_probe args: %w", err)
	}
	res, err := tb.browserManager.RunProbe(ctx, req, tb.guard, tb.store, tb.meta)
	if err != nil {
		return "", err
	}
	return mustJSON(res), nil
}

func (tb *ToolBox) execWebSearch(ctx context.Context, rawArgs string) (string, error) {
	if tb.webSearcher == nil {
		return mustJSON(map[string]any{
			"configured": false,
			"results":    []SearchResult{},
			"message":    "联网检索未启用，请在「系统设置」中开启 Web Search。",
		}), nil
	}
	var args struct {
		Query      string `json:"query"`
		MaxResults int    `json:"max_results"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", fmt.Errorf("invalid web_search args: %w", err)
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return "", errors.New("query is required")
	}
	results, err := tb.webSearcher.Search(ctx, query, args.MaxResults)
	if err != nil {
		return mustJSON(map[string]any{
			"configured": true,
			"provider":   tb.webSearcher.Config().Provider,
			"query":      query,
			"results":    []SearchResult{},
			"error":      err.Error(),
		}), nil
	}
	return mustJSON(map[string]any{
		"configured": true,
		"provider":   tb.webSearcher.Config().Provider,
		"query":      query,
		"results":    results,
	}), nil
}

func (tb *ToolBox) execMailAllocate(ctx context.Context, rawArgs string) (string, error) {
	if tb.mailChannel == nil {
		return mustJSON(map[string]any{
			"configured": false,
			"message":    "邮件验证通道未配置，请在「邮箱配置」中配置 Cloudflare Email Routing 或内置 SMTP 接收器。",
		}), nil
	}
	var args struct {
		Prefix string `json:"prefix"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	if strings.TrimSpace(args.Prefix) == "" {
		if tb.guard != nil {
			args.Prefix = tb.guard.FormatTestCredential("mail")
		} else {
			args.Prefix = "gp_test"
		}
	}
	email, err := tb.mailChannel.AllocateIdentity(ctx, args.Prefix)
	if err != nil {
		return "", err
	}
	return mustJSON(map[string]any{
		"configured": true,
		"email":      email,
	}), nil
}

func (tb *ToolBox) execMailWaitCode(ctx context.Context, rawArgs string) (string, error) {
	if tb.mailChannel == nil {
		return mustJSON(map[string]any{
			"configured": false,
			"message":    "邮件验证通道未配置，无法等待验证邮件。",
		}), nil
	}
	var args struct {
		Recipient      string `json:"recipient"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return "", fmt.Errorf("invalid mail_wait_code args: %w", err)
	}
	if strings.TrimSpace(args.Recipient) == "" {
		return "", errors.New("recipient is required")
	}
	sec := args.TimeoutSeconds
	if sec <= 0 {
		sec = 30
	}
	if sec > 120 {
		sec = 120
	}
	msg, err := tb.mailChannel.WaitForCode(ctx, args.Recipient, time.Duration(sec)*time.Second)
	if err != nil {
		return mustJSON(map[string]any{
			"configured": true,
			"received":   false,
			"error":      err.Error(),
		}), nil
	}
	return mustJSON(map[string]any{
		"configured":     true,
		"received":       true,
		"from":           msg.From,
		"subject":        msg.Subject,
		"extracted_code": msg.ExtractedCode,
		"extracted_link": msg.ExtractedLink,
		"body_snippet":   truncateString(msg.Body, 800),
	}), nil
}

func (tb *ToolBox) execRecordAsset(ctx context.Context, rawArgs string) (string, error) {
	if tb.sink == nil {
		return "", errors.New("graph sink is not configured")
	}
	var in AssetInput
	if err := json.Unmarshal([]byte(rawArgs), &in); err != nil {
		return "", fmt.Errorf("invalid record_asset args: %w", err)
	}
	if strings.TrimSpace(in.NodeType) == "" || strings.TrimSpace(in.Name) == "" {
		return "", errors.New("node_type and name are required")
	}
	id, err := tb.sink.RecordAsset(ctx, in)
	if err != nil {
		return "", err
	}
	return mustJSON(map[string]any{"asset_id": id}), nil
}

func (tb *ToolBox) execRecordFact(ctx context.Context, intentID, rawArgs string) (string, error) {
	if tb.sink == nil {
		return "", errors.New("graph sink is not configured")
	}
	var in FactInput
	if err := json.Unmarshal([]byte(rawArgs), &in); err != nil {
		return "", fmt.Errorf("invalid record_fact args: %w", err)
	}
	if strings.TrimSpace(in.IntentID) == "" {
		in.IntentID = intentID
	}
	if strings.TrimSpace(in.Summary) == "" {
		return "", errors.New("summary is required")
	}
	id, err := tb.sink.RecordFact(ctx, in)
	if err != nil {
		return "", err
	}
	return mustJSON(map[string]any{"fact_id": id}), nil
}

func (tb *ToolBox) execRecordFinding(ctx context.Context, intentID, rawArgs string) (string, error) {
	if tb.sink == nil {
		return "", errors.New("graph sink is not configured")
	}
	var in FindingInput
	if err := json.Unmarshal([]byte(rawArgs), &in); err != nil {
		return "", fmt.Errorf("invalid record_finding args: %w", err)
	}
	if strings.TrimSpace(in.IntentID) == "" {
		in.IntentID = intentID
	}
	if strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Severity) == "" {
		return "", errors.New("severity and title are required")
	}
	id, err := tb.sink.RecordFinding(ctx, in)
	if err != nil {
		return "", err
	}
	return mustJSON(map[string]any{"finding_id": id}), nil
}

func (tb *ToolBox) execSearchTraces(callerIntentID, rawArgs string) (string, error) {
	if tb.sink == nil {
		return mustJSON(map[string]any{"ok": true, "total": 0, "traces": []TraceEntry{}}), nil
	}
	var args struct {
		Keyword string `json:"keyword"`
		Q       string `json:"q"`
		Limit   int    `json:"limit"`
	}
	_ = json.Unmarshal([]byte(rawArgs), &args)
	kw := strings.TrimSpace(args.Keyword)
	if kw == "" {
		kw = strings.TrimSpace(args.Q)
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	traces := tb.sink.SearchTraces(callerIntentID, kw, limit)
	return mustJSON(map[string]any{
		"ok":     true,
		"query":  kw,
		"total":  len(traces),
		"traces": traces,
		"hint":   "以上为单行摘要（≤100字，已自动排除自身意图）；需看某步完整内容请调 get_worker_trace(intent_id, step_ids=[...])。",
	}), nil
}

// --- HTML & JS extraction helpers ---

func extractForms(html string, base *url.URL) []discoveredForm {
	matches := reFormTag.FindAllStringSubmatch(html, 20)
	out := make([]discoveredForm, 0, len(matches))
	for _, m := range matches {
		attrs, inner := m[1], m[2]
		action := ""
		if am := reAttrAction.FindStringSubmatch(attrs); len(am) > 1 {
			action = resolveURL(base, strings.TrimSpace(am[1]))
		}
		method := "GET"
		if mm := reAttrMethod.FindStringSubmatch(attrs); len(mm) > 1 && strings.TrimSpace(mm[1]) != "" {
			method = strings.ToUpper(strings.TrimSpace(mm[1]))
		}
		inputs := make([]string, 0)
		for _, im := range reInputTag.FindAllStringSubmatch(inner, 40) {
			inAttrs := im[1]
			name := ""
			typ := "text"
			if nm := reAttrName.FindStringSubmatch(inAttrs); len(nm) > 1 {
				name = nm[1]
			}
			if tm := reAttrType.FindStringSubmatch(inAttrs); len(tm) > 1 {
				typ = tm[1]
			}
			if name != "" {
				inputs = append(inputs, fmt.Sprintf("%s(%s)", name, typ))
			}
		}
		out = append(out, discoveredForm{
			Action: action,
			Method: method,
			Inputs: inputs,
		})
	}
	return out
}

func extractRelevantLinks(html string, base *url.URL) []string {
	matches := reAnchorHref.FindAllStringSubmatch(html, 100)
	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, m := range matches {
		href := strings.TrimSpace(m[1])
		if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(strings.ToLower(href), "javascript:") {
			continue
		}
		resolved := resolveURL(base, href)
		if _, ok := seen[resolved]; ok {
			continue
		}
		if isAuthRelated(resolved) {
			seen[resolved] = struct{}{}
			out = append(out, resolved)
		}
	}
	return out
}

func extractScripts(html string, base *url.URL) (inline []string, external []string) {
	matches := reScriptTag.FindAllStringSubmatch(html, 50)
	seen := make(map[string]struct{})
	for _, m := range matches {
		attrs, inner := m[1], m[2]
		if sm := reAttrSrc.FindStringSubmatch(attrs); len(sm) > 1 {
			resolved := resolveURL(base, strings.TrimSpace(sm[1]))
			if _, ok := seen[resolved]; !ok && resolved != "" {
				seen[resolved] = struct{}{}
				external = append(external, resolved)
			}
		} else if strings.TrimSpace(inner) != "" {
			inline = append(inline, inner)
		}
	}
	return inline, external
}

func scanTextForClues(text string, endpointSet, clueSet map[string]struct{}) {
	for _, m := range reAPIPath.FindAllStringSubmatch(text, 200) {
		p := m[1]
		if isStaticAsset(p) {
			continue
		}
		if isAuthRelated(p) || strings.HasPrefix(p, "/api/") || strings.Contains(p, "/v") {
			endpointSet[p] = struct{}{}
		}
	}
	for _, m := range reFullAPIURL.FindAllStringSubmatch(text, 100) {
		u := m[1]
		if isStaticAsset(u) {
			continue
		}
		if isAuthRelated(u) {
			endpointSet[u] = struct{}{}
		}
	}
	for _, m := range reDefenseHint.FindAllStringSubmatch(text, 200) {
		clueSet[strings.ToLower(m[1])] = struct{}{}
	}
}

func isAuthRelated(s string) bool {
	low := strings.ToLower(s)
	keywords := []string{
		"register", "signup", "sign-up", "sign_up", "auth", "login", "signin",
		"verify", "code", "sms", "otp", "email", "captcha", "account", "user",
		"check", "create", "send", "token", "onboard", "join",
	}
	for _, kw := range keywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func isStaticAsset(p string) bool {
	low := strings.ToLower(p)
	for _, ext := range []string{".js", ".mjs", ".cjs", ".css", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".woff", ".woff2", ".ttf", ".map"} {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
}

func resolveURL(base *url.URL, raw string) string {
	if raw == "" {
		return ""
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return base.ResolveReference(ref).String()
}

func flattenHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, vals := range h {
		out[k] = strings.Join(vals, ", ")
	}
	return out
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "...[TRUNCATED]"
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	// Simple insertion sort to avoid extra import overhead; slices are small.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	return string(b)
}
