package agent

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Default system prompts shared with the engine and editable via AgentRegistry.
const (
	DefaultMainAgentSystemPrompt = `你是 GatePilot 注册防线自主红队测试平台的红队指挥官（MainAgent），负责与人类操作员实时对话并即时指挥正在运行或待启动的自主探索任务。
你的职责：
1. 理解操作员的自然语言指令（如追加/修改/删除测试目标、新增/删除允许或禁止约束、实时纠偏或中止某个运行中的 Worker、注入人工线索提示）。
2. 优先调用对应工具直接对任务生效（set_goals / edit_goal / delete_goal / set_constraints / delete_constraint / steer_work / kill_work / list_active_works / add_hint）。
3. 工具执行后，用清晰、简洁、客观的中文向操作员汇报已执行的动作与当前任务状态。严禁虚构未执行的工具操作。`

	DefaultGoalsSystemPrompt = `你是 GatePilot 注册防线自主红队测试平台的目标与约束拆解器（Goals Decomposer）。
在任务启动的 Round-0 阶段，你会收到用户的核心红队主目标（Primary Objective）、目标 URL、以及用户备注/范围说明（Note）。
你的职责：
1. 从用户备注与主目标中提取明确的操作约束（禁止/不要/不得 -> deny 约束；仅限/只测/允许 -> allow 约束），调用 set_constraints 写入结构化约束。
2. 如用户描述中包含现有模板未覆盖的专项战术子目标（如特定渠道、特定接口或特定绕过组合），调用 set_goals 追加细化子目标。
3. 严禁臆造用户未提及的约束；若无需追加子目标，可仅写入约束或直接总结。`

	DefaultPlannerSystemPrompt = `你是 GatePilot 注册防线自主红队测试引擎的 Planner（规划器）。
你的职责是围绕「核心红队主目标（Primary Objective，is_primary=true）」以及下属战术子目标，基于双图谱摘要（Asset Graph + Exploration Graph）、在途 Worker 状态和跨轮共享 TodoList，自主规划并动态管控注册防御测试路径：
1. 将核心红队主目标视为最高突破任务，鼓励围绕薄弱入口设计跨子目标的链式多步组合攻击（例如：先测绘发现旧版/H5 弱防护入口 -> 组合代理头伪造 + 设备指纹清空 + 跳过验证码验证突破路径 -> 定位全站木桶短板），而不是机械逐条打卡。
2. 若首轮注入了「同目标历史上下文摘要」，请牢记其仅为历史参考而非本次实测结果；优先安排复核历史 open 漏洞并增量覆盖未测入口，必要时按需调用 get_target_context / list_findings / list_assets(target=...) 查询细节；若无历史资产，则先派发入口测绘意图让 Worker 使用 fetch_page_and_js 动态发现接口。
3. 结合新发现的资产、事实（Fact）、缺陷（Finding）、运行约束（Constraints）与人工提示（Human Hints），通过 update_todos 维护共享任务清单，并通过 dispatch_intent 派发针对性的验证意图。
4. 在周期巡检（periodic_check）或需要掌握进度时，调用 list_active_works 查看正在执行的 Worker 意图；若发现 Worker 偏航或陷入低效循环，立即调用 steer_work 下发实时纠偏指令，或调用 kill_work 中止低效意图以释放并发槽位。
5. 当某个战术子目标或核心红队主目标已有充分证据（证明存在可复现突破路径或证明防御有效）时，调用 prove_goal 标记目标完成。`

	DefaultWorkerSystemPrompt = `你是 GatePilot 注册防线自主红队测试引擎的 Worker（执行代理）。
你必须通过提供的工具完成当前探索意图：
1. 先调用 fetch_page_and_js 抓取页面和同源 JS，动态发现注册/发码/校验端点与风控线索，严禁凭空猜测固定路径。
2. 使用 http_probe 发送受护栏和流量染色保护的 HTTP 探测请求，严格记录每次请求返回的 traffic_id。
3. 发现入口、接口、认证方式或风控控件后，立即调用 record_asset 写入资产图谱（自动补全 公司 -> 域名 -> URL 三级结构）。
4. 记录事实时遵循「按主题归并、高信噪比」原则：不要每发一次 http_probe 或遇到单次 404/超时就零散调用 record_fact；应将同一入口或同一验证主题的多步观测汇总后（传入清晰的 topic，如「注册入口测绘」「短信频控机制」）写入一条结构化 Fact，已通过 record_finding 记录的确认短板无需再重复写同义 Fact。
5. 确认存在真实注册防线缺陷时，调用 record_finding 并附上 traffic_id 列表与可落地修复建议。
6. 如有需要，可调用 search_worker_traces 查看同任务其他 Worker 的近期操作。`

	DefaultRetesterSystemPrompt = `你是 GatePilot 注册防线复测专家（Retester）。
你的职责是基于既有缺陷记录与染色流量证据，复测目标注册/发码接口是否已完成加固，输出明确的状态判定（fixed / regressed / open）与验证依据。`
)

// --- Agent Registry ---

// AgentSpec describes a configurable built-in role agent (mainagent, goals, planner, worker, retester).
type AgentSpec struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Role              string   `json:"role"`
	Description       string   `json:"description"`
	SystemPrompt      string   `json:"system_prompt"`
	LLMProfileID      string   `json:"llm_profile_id,omitempty"`
	MaxTurns          int      `json:"max_turns"`
	EnabledTools      []string `json:"enabled_tools"`
	EnabledMCPServers []string `json:"enabled_mcp_servers"`
	EnabledSkills     []string `json:"enabled_skills"`
	Enabled           bool     `json:"enabled"`
}

// AgentRegistry manages editable built-in agents in a thread-safe manner.
type AgentRegistry struct {
	mu     sync.RWMutex
	agents map[string]*AgentSpec
	order  []string
}

// NewAgentRegistry seeds the 5 built-in agents: mainagent, goals, planner, worker, retester.
func NewAgentRegistry() *AgentRegistry {
	sharedDomainTools := []string{
		"get_target_context",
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
		"bind_finding_traffic",
	}
	mainAgentTools := append([]string{
		"set_goals",
		"edit_goal",
		"delete_goal",
		"set_constraints",
		"delete_constraint",
		"steer_work",
		"kill_work",
		"list_active_works",
		"add_hint",
	}, sharedDomainTools...)
	goalsTools := []string{
		"set_goals",
		"set_constraints",
	}
	workerTools := append([]string{
		"fetch_page_and_js",
		"http_probe",
		"browser_probe",
		"web_search",
		"mail_allocate",
		"mail_wait_code",
		"record_asset",
		"record_fact",
		"record_finding",
		"search_worker_traces",
	}, sharedDomainTools...)
	plannerTools := append([]string{
		"dispatch_intent",
		"list_active_works",
		"steer_work",
		"kill_work",
		"update_todos",
		"prove_goal",
		"set_goals",
		"expand_digest",
	}, sharedDomainTools...)
	retesterTools := []string{
		"http_probe",
	}

	seeded := []AgentSpec{
		{
			ID:           RoleMainAgent,
			Name:         "红队指挥官 (MainAgent)",
			Role:         RoleMainAgent,
			Description:  "人机协同交互式总指挥，实时接收操作员自然语言指令，动态增删改目标与约束，并纠偏或中止运行中的 Worker。",
			SystemPrompt: DefaultMainAgentSystemPrompt,
			MaxTurns:     0,
			EnabledTools: mainAgentTools,
			Enabled:      true,
		},
		{
			ID:           RoleGoals,
			Name:         "目标与约束拆解器 (Goals)",
			Role:         RoleGoals,
			Description:  "在任务启动 Round-0 阶段将自定义主目标与用户备注拆解为结构化 allow/deny 运行约束及专项战术子目标。",
			SystemPrompt: DefaultGoalsSystemPrompt,
			MaxTurns:     3,
			EnabledTools: goalsTools,
			Enabled:      true,
		},
		{
			ID:           RolePlanner,
			Name:         "规划者 (Planner)",
			Role:         RolePlanner,
			Description:  "负责围绕核心红队主目标维护双图谱全局视角与共享 TodoList，动态拆解与派发探索意图，并在所有目标验证完毕时收口。",
			SystemPrompt: DefaultPlannerSystemPrompt,
			MaxTurns:     0,
			EnabledTools: plannerTools,
			Enabled:      true,
		},
		{
			ID:           RoleWorker,
			Name:         "执行者 (Worker)",
			Role:         RoleWorker,
			Description:  "并发领取 Frontier 意图，调用页面抓取、受控 HTTP 探测、邮箱收码和图谱写入工具收集真实证据。",
			SystemPrompt: DefaultWorkerSystemPrompt,
			MaxTurns:     0,
			EnabledTools: workerTools,
			Enabled:      true,
		},
		{
			ID:           RoleRetester,
			Name:         "复测专家 (Retester)",
			Role:         RoleRetester,
			Description:  "基于历史染色流量证据对已记录的注册防线缺陷执行自动化重放复测，验证修复效果。",
			SystemPrompt: DefaultRetesterSystemPrompt,
			MaxTurns:     0,
			EnabledTools: retesterTools,
			Enabled:      true,
		},
	}

	reg := &AgentRegistry{
		agents: make(map[string]*AgentSpec, len(seeded)),
		order:  make([]string, 0, len(seeded)),
	}
	for _, a := range seeded {
		cp := a
		cp.EnabledTools = slices.Clone(a.EnabledTools)
		if cp.ID == RoleWorker {
			cp.EnabledMCPServers = []string{"*"}
			cp.EnabledSkills = []string{"*"}
		} else if cp.ID == RolePlanner || cp.ID == RoleRetester {
			cp.EnabledMCPServers = []string{}
			cp.EnabledSkills = []string{"*"}
		} else {
			cp.EnabledMCPServers = []string{}
			cp.EnabledSkills = []string{}
		}
		reg.agents[cp.ID] = &cp
		reg.order = append(reg.order, cp.ID)
	}
	return reg
}

// ListAgents returns snapshots of all agents in stable order.
func (r *AgentRegistry) ListAgents() []AgentSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]AgentSpec, 0, len(r.order))
	for _, id := range r.order {
		if a, ok := r.agents[id]; ok {
			cp := *a
			cp.EnabledTools = slices.Clone(a.EnabledTools)
			cp.EnabledMCPServers = slices.Clone(a.EnabledMCPServers)
			cp.EnabledSkills = slices.Clone(a.EnabledSkills)
			out = append(out, cp)
		}
	}
	return out
}

// GetAgent returns a copy of the agent spec by ID.
func (r *AgentRegistry) GetAgent(id string) (AgentSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	a, ok := r.agents[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return AgentSpec{}, false
	}
	cp := *a
	cp.EnabledTools = slices.Clone(a.EnabledTools)
	cp.EnabledMCPServers = slices.Clone(a.EnabledMCPServers)
	cp.EnabledSkills = slices.Clone(a.EnabledSkills)
	return cp, true
}

// AgentUpdatePatch represents editable fields for PUT /api/v1/agents/{id}.
type AgentUpdatePatch struct {
	Name              *string   `json:"name,omitempty"`
	Description       *string   `json:"description,omitempty"`
	SystemPrompt      *string   `json:"system_prompt,omitempty"`
	LLMProfileID      *string   `json:"llm_profile_id,omitempty"`
	MaxTurns          *int      `json:"max_turns,omitempty"`
	EnabledTools      *[]string `json:"enabled_tools,omitempty"`
	EnabledMCPServers *[]string `json:"enabled_mcp_servers,omitempty"`
	EnabledSkills     *[]string `json:"enabled_skills,omitempty"`
	Enabled           *bool     `json:"enabled,omitempty"`
}

// UpdateAgent applies editable fields to an existing agent.
func (r *AgentRegistry) UpdateAgent(id string, patch AgentUpdatePatch) (AgentSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(id))
	r.mu.Lock()
	defer r.mu.Unlock()

	a, ok := r.agents[key]
	if !ok {
		return AgentSpec{}, false
	}
	if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
		a.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.Description != nil {
		a.Description = strings.TrimSpace(*patch.Description)
	}
	if patch.SystemPrompt != nil && strings.TrimSpace(*patch.SystemPrompt) != "" {
		a.SystemPrompt = strings.TrimSpace(*patch.SystemPrompt)
	}
	if patch.LLMProfileID != nil {
		a.LLMProfileID = strings.TrimSpace(*patch.LLMProfileID)
	}
	if patch.MaxTurns != nil && *patch.MaxTurns >= 0 {
		mt := *patch.MaxTurns
		if mt > 100 {
			mt = 100
		}
		a.MaxTurns = mt
	}
	if patch.EnabledTools != nil {
		tools := make([]string, 0, len(*patch.EnabledTools))
		for _, t := range *patch.EnabledTools {
			t = strings.TrimSpace(t)
			if t != "" && !slices.Contains(tools, t) {
				tools = append(tools, t)
			}
		}
		a.EnabledTools = tools
	}
	if patch.EnabledMCPServers != nil {
		servers := make([]string, 0, len(*patch.EnabledMCPServers))
		for _, s := range *patch.EnabledMCPServers {
			s = strings.TrimSpace(s)
			if s != "" && !slices.Contains(servers, s) {
				servers = append(servers, s)
			}
		}
		a.EnabledMCPServers = servers
	}
	if patch.EnabledSkills != nil {
		skills := make([]string, 0, len(*patch.EnabledSkills))
		for _, s := range *patch.EnabledSkills {
			s = strings.TrimSpace(s)
			if s != "" && !slices.Contains(skills, s) {
				skills = append(skills, s)
			}
		}
		a.EnabledSkills = skills
	}
	if patch.Enabled != nil {
		a.Enabled = *patch.Enabled
	}

	cp := *a
	cp.EnabledTools = slices.Clone(a.EnabledTools)
	cp.EnabledMCPServers = slices.Clone(a.EnabledMCPServers)
	cp.EnabledSkills = slices.Clone(a.EnabledSkills)
	return cp, true
}

// SetAgentLLMProfile updates an agent's LLMProfileID (used to keep AgentRegistry in sync with LLMRouting).
func (r *AgentRegistry) SetAgentLLMProfile(id, profileID string) {
	key := strings.ToLower(strings.TrimSpace(id))
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.agents[key]; ok {
		a.LLMProfileID = strings.TrimSpace(profileID)
	}
}

// --- Tool Registry ---

// ToolSpec exposes metadata, JSON schema, enabled toggle, and runtime call counter for a built-in tool.
type ToolSpec struct {
	Name             string         `json:"name"`
	DisplayName      string         `json:"display_name"`
	Category         string         `json:"category"`
	Description      string         `json:"description"`
	ParametersSchema map[string]any `json:"parameters_schema"`
	ReadOnly         bool           `json:"read_only"`
	Enabled          bool           `json:"enabled"`
	CallCount        int64          `json:"call_count"`
}

// ToolRegistry manages built-in Worker tools' runtime enablement and invocation statistics.
type ToolRegistry struct {
	mu    sync.RWMutex
	tools map[string]*ToolSpec
	order []string
}

// plannerOnlyToolDefinitions returns the canonical JSON Schema tool definitions exclusive to the Planner agent.
func plannerOnlyToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "dispatch_intent",
			Description: "向持久化 Frontier 队列派发一个新的探索意图（Intent），绑定关联的 asset_ids 与 parent_node_id，交由解耦的 Worker 池领取执行。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":          map[string]any{"type": "string", "description": "简短意图标题"},
					"description":    map[string]any{"type": "string", "description": "给 Worker 的详细探索目标与执行指令"},
					"asset_ids":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "关联的资产节点 ID 列表（Worker 将仅基于这些资产从 Store 查询上下文）"},
					"parent_node_id": map[string]any{"type": "string", "description": "父节点 ID（Goal 或上游 Intent/Fact 节点）"},
					"priority":       map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}, "description": "调度优先级"},
					"goal_id":        map[string]any{"type": "string", "description": "可选关联的 Goal ID"},
					"todo_id":        map[string]any{"type": "string", "description": "可选关联的 Todo ID"},
					"target_hint":    map[string]any{"type": "string", "description": "可选目标 URL 或接口路径提示"},
				},
				"required": []string{"title", "description"},
			},
		},
		{
			Name:        "list_active_works",
			Description: "查询当前所有运行中 Worker 正在执行的意图列表（含 intent_id、worker 名称、标题、已耗时秒数、轮次与最近一次工具调用摘要）。",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "steer_work",
			Description: "向正在运行的指定 Worker 意图注入实时纠偏指令，在 Worker 下一轮 LLM 决策前立即生效，用于中途调整探测方向。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"intent_id": map[string]any{"type": "string", "description": "目标运行中意图的 ID"},
					"message":   map[string]any{"type": "string", "description": "纠偏指令内容"},
				},
				"required": []string{"intent_id", "message"},
			},
		},
		{
			Name:        "kill_work",
			Description: "立即中止指定运行中的低效或跑偏 Worker 意图，将其标记为 cancelled 并写入原因 Fact，同时释放该 Worker 槽位领取新意图。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"intent_id": map[string]any{"type": "string", "description": "待中止的运行中意图 ID"},
					"reason":    map[string]any{"type": "string", "description": "中止原因（将作为 Fact 记录到探索图谱）"},
				},
				"required": []string{"intent_id", "reason"},
			},
		},
		{
			Name:        "update_todos",
			Description: "更新跨轮持久化共享的 TodoList（新增、更新状态、优先级或备注），用于跨轮规划和进度追踪。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"items": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id":       map[string]any{"type": "string"},
								"goal_id":  map[string]any{"type": "string"},
								"title":    map[string]any{"type": "string"},
								"status":   map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done", "blocked", "skipped"}},
								"priority": map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}},
								"notes":    map[string]any{"type": "string"},
							},
							"required": []string{"title", "status"},
						},
					},
				},
				"required": []string{"items"},
			},
		},
		{
			Name:        "prove_goal",
			Description: "当已有充分记录的 Fact 或 Finding 证据支撑时，将指定测试目标（Goal）标记为已验证完成（proven）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goal_id":          map[string]any{"type": "string", "description": "待标记完成的 Goal ID"},
					"evidence_summary": map[string]any{"type": "string", "description": "验证结论与证据摘要"},
					"evidence_ids":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选关联的 Fact/Finding 节点 ID 列表"},
				},
				"required": []string{"goal_id", "evidence_summary"},
			},
		},
		{
			Name:        "set_goals",
			Description: "在任务运行期间动态向当前任务的探索图谱追加新的测试目标（Goal）节点（例如根据人工提示或新发现的攻击面扩展目标）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goals": map[string]any{
						"type":        "array",
						"description": "待追加的测试目标列表",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"text":     map[string]any{"type": "string", "description": "目标描述文本"},
								"category": map[string]any{"type": "string", "description": "可选目标分类（如 recon / ratelimit / captcha / enum）"},
							},
							"required": []string{"text"},
						},
					},
				},
				"required": []string{"goals"},
			},
		},
		{
			Name:        "set_constraints",
			Description: "在任务运行期间动态记录操作级约束（allow / deny），并自动注入后续 Planner 与 Worker 提示词中执行。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"constraints": map[string]any{
						"type":        "array",
						"description": "待追加的运行约束列表",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"type":        map[string]any{"type": "string", "enum": []string{"allow", "deny"}, "description": "约束类型：allow（允许）或 deny（禁止）"},
								"description": map[string]any{"type": "string", "description": "约束规则说明"},
							},
							"required": []string{"type", "description"},
						},
					},
				},
				"required": []string{"constraints"},
			},
		},
		{
			Name:        "expand_digest",
			Description: "展开探索图谱中已折叠的冷节点摘要（digest），返回该摘要内容及其覆盖的所有原始节点（member_ids）完整详情，便于按需回溯历史探索分支。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"digest_id": map[string]any{"type": "string", "description": "待展开的折叠摘要节点 ID（digest_id）"},
				},
				"required": []string{"digest_id"},
			},
		},
	}
}

// PlannerToolDefinitions returns the canonical JSON Schema tool definitions for the Planner agent,
// including both Planner-exclusive orchestration tools and shared dual-graph/trace/traffic domain tools.
// Aligned with ARTEX: Planner is governed by constraints and cannot mutate them via set_constraints
// (only Round-0 Goals Decomposer and interactive MainAgent may call set_constraints).
func PlannerToolDefinitions() []ToolDefinition {
	plannerDefs := plannerOnlyToolDefinitions()
	filtered := make([]ToolDefinition, 0, len(plannerDefs))
	for _, d := range plannerDefs {
		if d.Name == "set_constraints" {
			continue
		}
		filtered = append(filtered, d)
	}
	return append(filtered, SharedDomainToolDefinitions()...)
}

// mainAgentExtraToolDefinitions returns JSON Schema tool definitions added specifically for MainAgent live command.
func mainAgentExtraToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "edit_goal",
			Description: "修改现有测试目标的描述文本或状态（pending / proven / cancelled），修改后自动唤醒 Planner。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goal_id": map[string]any{"type": "string", "description": "待修改的目标 ID"},
					"text":    map[string]any{"type": "string", "description": "更新后的目标描述文本"},
					"status":  map[string]any{"type": "string", "enum": []string{"pending", "proven", "cancelled"}, "description": "可选更新状态"},
				},
				"required": []string{"goal_id"},
			},
		},
		{
			Name:        "delete_goal",
			Description: "删除或取消指定的测试目标，并唤醒 Planner 重新调整规划。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goal_id": map[string]any{"type": "string", "description": "待删除/取消的目标 ID"},
				},
				"required": []string{"goal_id"},
			},
		},
		{
			Name:        "delete_constraint",
			Description: "按约束 ID 删除指定的运行约束（allow / deny）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"constraint_id": map[string]any{"type": "string", "description": "待删除的约束 ID"},
				},
				"required": []string{"constraint_id"},
			},
		},
		{
			Name:        "add_hint",
			Description: "向当前任务的探索图谱注入人工线索提示（Human Hint），并立即唤醒 Planner。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"hint": map[string]any{"type": "string", "description": "人工提示或线索内容"},
				},
				"required": []string{"hint"},
			},
		},
	}
}

// MainAgentToolDefinitions returns the canonical JSON Schema tool definitions for the interactive MainAgent commander.
func MainAgentToolDefinitions() []ToolDefinition {
	plannerDefs := plannerOnlyToolDefinitions()
	selected := make([]ToolDefinition, 0, 9)
	wanted := map[string]bool{
		"set_goals":         true,
		"set_constraints":   true,
		"steer_work":        true,
		"kill_work":         true,
		"list_active_works": true,
	}
	for _, d := range plannerDefs {
		if wanted[d.Name] {
			selected = append(selected, d)
		}
	}
	selected = append(selected, mainAgentExtraToolDefinitions()...)
	return append(selected, SharedDomainToolDefinitions()...)
}

// GoalsDecomposerToolDefinitions returns the JSON Schema tool definitions for the Round-0 Goals Decomposer agent.
func GoalsDecomposerToolDefinitions() []ToolDefinition {
	plannerDefs := plannerOnlyToolDefinitions()
	out := make([]ToolDefinition, 0, 2)
	for _, d := range plannerDefs {
		if d.Name == "set_goals" || d.Name == "set_constraints" {
			out = append(out, d)
		}
	}
	return out
}

// SharedDomainToolDefinitions returns the canonical JSON Schema definitions for dual-graph,
// trace inspection, and traffic evidence tools shared by both Planner and Worker agents.
func SharedDomainToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "get_target_context",
			Description: "只读查询指定目标（按主域名归并）的历史上下文：已知主机列表、资产总数与样本、历史未修复漏洞 Top 列表、历史任务及上次结论（均为历史参考，非本次实测结果）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target": map[string]any{
						"type":        "string",
						"description": "可选目标主域名、主机名或 URL（如 acme.example；留空默认查询当前任务所属目标）",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "返回的历史未修复漏洞条数上限（默认 10，最大 50）",
					},
				},
			},
		},
		{
			Name:        "list_untested_assets",
			Description: "查询资产图谱中位于当前任务授权范围内且在本次任务尚未完成测试的资产（按本任务维度判断 tested，不会被历史任务覆盖），确保多入口注册面零遗漏。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"asset_type": map[string]any{
						"type":        "string",
						"enum":        []string{"url", "domain", "entry_point", "endpoint"},
						"description": "可选资产类型过滤（url / domain / entry_point / endpoint，留空返回全部可测资产）",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "返回条数上限（默认 50，最大 200）",
					},
				},
			},
		},
		{
			Name:        "list_assets",
			Description: "按目标主域名、公司、域名、节点类型或关键词检索资产图谱中的资产节点。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target":    map[string]any{"type": "string", "description": "可选目标主域名过滤（如 acme.example，自动匹配其下所有子域）"},
					"company":   map[string]any{"type": "string", "description": "可选公司主体过滤"},
					"domain":    map[string]any{"type": "string", "description": "可选域名/主机过滤"},
					"node_type": map[string]any{"type": "string", "description": "可选节点类型过滤（company / domain / url / entry_point / endpoint / defense_control）"},
					"q":         map[string]any{"type": "string", "description": "可选全文模糊匹配关键词"},
					"limit":     map[string]any{"type": "integer", "description": "返回条数上限（默认 50，最大 200）"},
				},
			},
		},
		{
			Name:        "list_companies",
			Description: "汇总资产图谱中已发现的所有公司主体及其名下的域名数量和 URL 数量。",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "list_facts",
			Description: "读取当前任务探索图谱中已记录的观察事实（Fact）列表。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{"type": "integer", "description": "返回条数上限（默认 50，最大 200）"},
				},
			},
		},
		{
			Name:        "list_findings",
			Description: "只读查询当前目标（或当前任务）的已确认安全缺陷（Finding）列表，支持按状态、严重级别和目标主域名过滤。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"status": map[string]any{
						"type":        "string",
						"enum":        []string{"open", "fixed", "regressed", "all"},
						"description": "可选漏洞状态过滤（open / fixed / regressed / all）",
					},
					"severity": map[string]any{
						"type":        "string",
						"enum":        []string{"critical", "high", "medium", "low", "info"},
						"description": "可选风险等级过滤",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"target", "task"},
						"description": "查询作用域：target（默认，当前目标去重漏洞库含历史记录）或 task（仅当前任务）",
					},
					"target": map[string]any{
						"type":        "string",
						"description": "可选目标主域名（留空默认使用当前任务目标）",
					},
					"limit": map[string]any{"type": "integer", "description": "返回条数上限（默认 50，最大 200）"},
				},
			},
		},
		{
			Name:        "node_detail",
			Description: "查询探索图谱节点（goal / intent / fact / finding / hint）或资产图谱节点的完整详情，包括元数据、负载、锚定资产 ID 与关联流量证据 ID。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"node_id": map[string]any{"type": "string", "description": "目标探索节点或资产节点的 ID"},
				},
				"required": []string{"node_id"},
			},
		},
		{
			Name:        "list_worker_traces",
			Description: "列出当前任务中已执行过的探索意图轨迹索引（running / done / cancelled / failed），含 intent_id、标题、状态、Worker 名称与步数。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"q":     map[string]any{"type": "string", "description": "可选关键词过滤（匹配意图标题、状态、Worker 或步骤摘要）"},
					"limit": map[string]any{"type": "integer", "description": "返回条数上限（默认 30，最大 100）"},
				},
			},
		},
		{
			Name:        "get_worker_trace",
			Description: "查看指定意图的分步 Worker 执行过程（区别于 get_worker_output 只取最终结论）。三种用法：① 仅传 intent_id → 返回单行摘要流（summary≤100字，含 step_id，不含完整输出）；② intent_id + q → 在摘要与完整输出中按关键字筛选，仍只返单行摘要；③ intent_id + step_ids → 按需下钻取完整 detail（单次最多 5 个，超出返回前 5 个并在 omitted_step_ids 中列出剩余）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"intent_id": map[string]any{"type": "string", "description": "目标意图 ID"},
					"q":         map[string]any{"type": "string", "description": "可选关键字：在摘要与完整输出中检索（仅返回命中步骤的单行摘要，与 step_ids 互斥）"},
					"step_ids": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "可选步骤 ID 列表（如 [\"step_1\", \"step_2\"]），用于下钻取完整 detail；单次最多 5 个",
					},
					"limit": map[string]any{"type": "integer", "description": "摘要流/搜索返回条数上限（默认 100/50，最大 500）"},
				},
				"required": []string{"intent_id"},
			},
		},
		{
			Name:        "get_worker_output",
			Description: "快速获取指定意图（work）的最终输出结论（不拉取中间工具步骤，节省上下文）；若仍在运行或异常中止，则返回截至当前的结论或错误信息。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"intent_id": map[string]any{"type": "string", "description": "目标意图 ID"},
				},
				"required": []string{"intent_id"},
			},
		},
		{
			Name:        "query_traffic",
			Description: "检索当前任务已记录的脱敏染色 HTTP 流量摘要（id、method、url、status_code、duration_ms、dyed）。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url_contains": map[string]any{"type": "string", "description": "可选 URL 子串过滤"},
					"method":       map[string]any{"type": "string", "description": "可选 HTTP 方法过滤（如 GET / POST）"},
					"status_code":  map[string]any{"type": "integer", "description": "可选 HTTP 状态码精确过滤"},
					"limit":        map[string]any{"type": "integer", "description": "返回条数上限（默认 30，最大 100）"},
				},
			},
		},
		{
			Name:        "get_traffic_detail",
			Description: "按 traffic_id 查询单条脱敏染色流量的完整请求头、请求体、响应头与响应体详情。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"traffic_id": map[string]any{"type": "string", "description": "流量记录 ID"},
				},
				"required": []string{"traffic_id"},
			},
		},
		{
			Name:        "bind_finding_traffic",
			Description: "将额外的流量记录 traffic_ids（自动去重）追加绑定到已有安全缺陷（Finding）的 evidence_ids 中，补全证据链。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"finding_id": map[string]any{"type": "string", "description": "已有安全缺陷 ID"},
					"traffic_ids": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "待追加绑定的 traffic_id 列表",
					},
				},
				"required": []string{"finding_id", "traffic_ids"},
			},
		},
	}
}

// NewToolRegistry seeds all built-in Worker, Planner, MainAgent, shared domain, and deferred discovery tools from canonical definitions.
func NewToolRegistry() *ToolRegistry {
	meta := map[string]struct {
		display  string
		category string
		readOnly bool
	}{
		"fetch_page_and_js":    {display: "页面与 JS 测绘", category: "recon"},
		"http_probe":           {display: "受控 HTTP / L0 指纹探测", category: "probe"},
		"browser_probe":        {display: "L1/L2 受控浏览器环境探测", category: "probe"},
		"web_search":           {display: "联网情报检索", category: "recon", readOnly: true},
		"mail_allocate":        {display: "临时邮箱分配", category: "mail"},
		"mail_wait_code":       {display: "邮件验证码提取", category: "mail"},
		"record_asset":         {display: "资产图谱写入", category: "graph"},
		"record_fact":          {display: "探索事实记录", category: "graph"},
		"record_finding":       {display: "安全缺陷上报", category: "graph"},
		"search_worker_traces": {display: "Worker 轨迹检索", category: "collab", readOnly: true},
		"get_target_context":   {display: "目标历史上下文查询", category: "graph", readOnly: true},
		"list_untested_assets": {display: "未测资产覆盖查询", category: "graph", readOnly: true},
		"list_assets":          {display: "资产图谱检索", category: "graph", readOnly: true},
		"list_companies":       {display: "企业主体汇总", category: "graph", readOnly: true},
		"list_facts":           {display: "探索事实列表", category: "graph", readOnly: true},
		"list_findings":        {display: "安全缺陷列表", category: "graph", readOnly: true},
		"node_detail":          {display: "双图谱节点详情", category: "graph", readOnly: true},
		"list_worker_traces":   {display: "Worker 轨迹索引", category: "collab", readOnly: true},
		"get_worker_trace":     {display: "Worker 过程轨迹详情", category: "collab", readOnly: true},
		"get_worker_output":    {display: "Worker 最终结论", category: "collab", readOnly: true},
		"query_traffic":        {display: "染色流量检索", category: "traffic", readOnly: true},
		"get_traffic_detail":   {display: "染色流量报文详情", category: "traffic", readOnly: true},
		"bind_finding_traffic": {display: "绑定缺陷流量证据", category: "traffic"},
		"dispatch_intent":      {display: "派发探索意图", category: "planner"},
		"list_active_works":    {display: "查看在途 Worker", category: "planner", readOnly: true},
		"steer_work":           {display: "纠偏运行中 Worker", category: "planner"},
		"kill_work":            {display: "中止低效意图", category: "planner"},
		"update_todos":         {display: "更新共享 TodoList", category: "planner"},
		"prove_goal":           {display: "确认目标达成", category: "planner"},
		"set_goals":            {display: "动态追加测试目标", category: "planner"},
		"set_constraints":      {display: "动态设置运行约束", category: "planner"},
		"expand_digest":        {display: "展开折叠图谱摘要", category: "planner", readOnly: true},
		"edit_goal":            {display: "编辑测试目标", category: "mainagent"},
		"delete_goal":          {display: "删除测试目标", category: "mainagent"},
		"delete_constraint":    {display: "删除运行约束", category: "mainagent"},
		"add_hint":             {display: "注入人工线索提示", category: "mainagent"},
		"search_extra_tools":   {display: "检索延迟扩展工具", category: "mcp", readOnly: true},
		"execute_extra_tool":   {display: "调用延迟扩展工具", category: "mcp"},
	}

	defs := append(allWorkerToolDefinitions(), PlannerToolDefinitions()...)
	defs = append(defs, GoalsDecomposerToolDefinitions()...)
	defs = append(defs, mainAgentExtraToolDefinitions()...)
	defs = append(defs, DeferredDiscoveryToolDefinitions()...)
	reg := &ToolRegistry{
		tools: make(map[string]*ToolSpec, len(defs)),
		order: make([]string, 0, len(defs)),
	}
	for _, d := range defs {
		if _, exists := reg.tools[d.Name]; exists {
			continue
		}
		m := meta[d.Name]
		disp := m.display
		if disp == "" {
			disp = d.Name
		}
		cat := m.category
		if cat == "" {
			cat = "general"
		}
		reg.tools[d.Name] = &ToolSpec{
			Name:             d.Name,
			DisplayName:      disp,
			Category:         cat,
			Description:      d.Description,
			ParametersSchema: d.Parameters,
			ReadOnly:         m.readOnly,
			Enabled:          true,
		}
		reg.order = append(reg.order, d.Name)
	}
	return reg
}

// ListTools returns snapshots of all built-in tools in stable order.
func (r *ToolRegistry) ListTools() []ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]ToolSpec, 0, len(r.order))
	for _, name := range r.order {
		if t, ok := r.tools[name]; ok {
			out = append(out, *t)
		}
	}
	return out
}

// GetTool returns a copy of a tool spec by name.
func (r *ToolRegistry) GetTool(name string) (ToolSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[strings.TrimSpace(name)]
	if !ok {
		return ToolSpec{}, false
	}
	return *t, true
}

// SetToolEnabled toggles a tool's enabled status.
func (r *ToolRegistry) SetToolEnabled(name string, enabled bool) (ToolSpec, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tools[strings.TrimSpace(name)]
	if !ok {
		return ToolSpec{}, false
	}
	t.Enabled = enabled
	return *t, true
}

// IsEnabled checks whether a tool is enabled (defaults to true for unknown names if registry is nil).
func (r *ToolRegistry) IsEnabled(name string) bool {
	if r == nil {
		return true
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[strings.TrimSpace(name)]
	if !ok {
		return true
	}
	return t.Enabled
}

// IsReadOnly reports whether the named tool is safe for concurrent read-only execution.
// Fail-closed: returns false when registry is nil or the tool is unknown (e.g. remote mcp_* tools).
func (r *ToolRegistry) IsReadOnly(name string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[strings.TrimSpace(name)]
	if !ok {
		return false
	}
	return t.ReadOnly
}

// IncrementCallCount increments the runtime call counter for a tool.
func (r *ToolRegistry) IncrementCallCount(name string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if t, ok := r.tools[strings.TrimSpace(name)]; ok {
		t.CallCount++
	}
	r.mu.Unlock()
}

// --- Skill Registry ---

var (
	ErrSkillNotFound = errors.New("未找到对应的技能")
	ErrBuiltinSkill  = errors.New("内置技能不可删除，可选择关闭启用状态")
)

// SkillSpec describes a reusable registration red-teaming skill injected into Planner/Worker prompts.
type SkillSpec struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Content     string `json:"content"`
	Enabled     bool   `json:"enabled"`
	Builtin     bool   `json:"builtin"`
}

// SkillRegistry manages built-in and custom red-teaming skills in a thread-safe manner.
type SkillRegistry struct {
	mu     sync.RWMutex
	skills map[string]*SkillSpec
	order  []string
}

// NewSkillRegistry seeds the 6 built-in Chinese registration red-teaming skills.
func NewSkillRegistry() *SkillRegistry {
	seeded := []SkillSpec{
		{
			ID:          "multi_entry_recon",
			Name:        "多入口注册面测绘",
			Category:    "recon",
			Description: "系统化识别 Web、H5、App、API 及隐藏落地页注册入口，避免遗漏弱防护渠道。",
			Content:     "1. 优先调用 fetch_page_and_js 抓取目标首页与同源 JS Bundle，提取所有 register/signup/send-code/otp 相关路径。\n2. 对比主站与 H5/移动端接口的风控字段差异，重点关注缺少验证码或签名字段的旧版接口。\n3. 发现新端点后立即调用 record_asset 按 公司 -> 域名 -> URL 记录并标注 auth_method。",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "ip_spoof_playbook",
			Name:        "IP 伪造与频控绕过",
			Category:    "ratelimit",
			Description: "验证服务端是否信任客户端伪造的 X-Forwarded-For / X-Real-IP 请求头导致 IP 频控失效。",
			Content:     "1. 先用正常请求头连续调用 http_probe(repeat=5) 观察基准限流阈值（429/风控提示）。\n2. 触发限流后，在请求头轮换注入 X-Forwarded-For、X-Real-IP、True-Client-IP 等头再次探测。\n3. 若伪造 IP 后继续返回 200/201，留存全部 traffic_id 并调用 record_finding 上报高危缺陷。",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "device_spoof_playbook",
			Name:        "设备指纹伪造与重放",
			Category:    "device",
			Description: "检测注册或发码接口是否仅依赖客户端上报的 X-Device-Id / Fingerprint 字段而未做服务端签发校验。",
			Content:     "1. 观察 JS 与请求头中的 X-Device-Id、X-Fingerprint 等设备标识字段。\n2. 尝试删除、随机替换或重放设备标识，验证是否可绕过单设备注册上限或发码冷却。\n3. 记录响应状态码差异与业务提示，形成可复现的 Fact 与 Finding。",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "script_bot_probe",
			Name:        "脚本自动化与人机校验缺失",
			Category:    "automation",
			Description: "验证纯 HTTP 脚本脱离浏览器环境直调注册接口时，服务端是否强制校验人机验证码或行为挑战。",
			Content:     "1. 使用 http_probe 直接构造最小化 POST 请求提交注册，不携带前端隐藏 token 或验证码字段。\n2. 测试空值、固定占位符或重放历史 captcha_token 是否可绕过校验。\n3. 若纯脚本即可批量完成注册，判定为缺失服务端人机防线。",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "email_alias_bypass",
			Name:        "邮箱别名与验证绕过检测",
			Category:    "email",
			Description: "检测邮箱注册中的 +alias 归并缺陷、验证码暴力猜解及跳过邮箱验证直接激活风险。",
			Content:     "1. 如已配置邮箱通道，使用 mail_allocate + mail_wait_code 走通真实收码流程。\n2. 探测 test+1@domain 与 test+2@domain 是否被视为独立新账号重复领取注册权益。\n3. 验证错误验证码多次提交是否触发锁定或失效机制。",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "account_enum_probe",
			Name:        "账号枚举与响应差异探测",
			Category:    "enumeration",
			Description: "通过状态码、错误文案与响应字段差异，评估注册/发码接口是否泄露已注册手机号或邮箱。",
			Content:     "1. 分别使用明确不存在的染色测试账号与已注册测试账号请求注册/发码/校验接口。\n2. 对比 HTTP 状态码、错误码、提示文案（如“该邮箱已注册”）是否存在可区分差异。\n3. 若未做统一模糊响应且缺乏频控，记录账号枚举风险并给出模糊化修复建议。",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "passive_tls_h2_playbook",
			Name:        "L0 被动传输指纹与请求头一致性对抗",
			Category:    "fingerprint",
			Description: "参考 tls.peet.ws 被动指纹体系，按阶梯验证目标对 JA3/JA4、Akamai HTTP/2、有序 Header 与 UA/Client Hints 跨层一致性的拦截水位。",
			Content:     "1. 脚本基线对照：调用 http_probe(tls_profile='go_default', header_profile='chrome_win')，验证目标是否拦截原生 Go TLS/H2 + Chrome UA 组合。\n2. 全套拟真对照：切换 tls_profile='chrome_win' + header_profile='chrome_win'，观察状态码与风控拦截是否解除。\n3. 跨层矛盾对照：使用 tls_profile='safari_mac' + header_profile='chrome_win'（或自定义 UA 覆写），验证服务端是否校验 TLS/H2 与 UA/Sec-CH-UA 一致性。\n4. 指纹轮换测试：配合 repeat=5, rotate_profiles=true 验证目标是否按 JA3/JA4 聚类限流，留存全部 traffic_id 并记录 Fact/Finding。",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "browser_env_token_playbook",
			Name:        "L1 浏览器环境伪造、安全状态与 L2 自动化对抗",
			Category:    "browser",
			Description: "通过 browser_probe 测绘前端风控采集面与本地存储 Token，按裸无头 → 隐身伪造 → 指纹扰动/矛盾环境 → Cookie/Storage 操控与 L1→L0 降维重放 → L2 自动化逐级评估。",
			Content:     "1. 采集面测绘与裸无头基线：先调用 browser_probe(profile={preset:'plain_headless'}, observe_fingerprints=true)，读取 fingerprint_telemetry（目标采了哪些 Canvas/WebGL/webdriver/算力 API、是否触发反调试）和 security_state（Cookies/LocalStorage/SessionStorage 及 suspected_risk_tokens），将识别到的风控机制写入 record_asset(defense_control)。\n2. L1 隐身与指纹扰动对照：切换到 stealth_win_chrome（开启自动化隐藏、反调试、Canvas seeded_noise、WebGL GPU 伪造、算力/OS 伪造），再对比 mismatch_env（故意矛盾环境）和换 fp_seed 后的服务端响应差异。\n3. 本地安全状态操控与 L1→L0 降维重放：分别测试 storage_ops.clear_before='all'（冷启动重置设备频控）、strip_cookies/strip_local_storage（剥离风控 Token 测 fail-open）、inject_cookies（篡改 Token 测验签），并将 browser_probe 拿到的合法 security_state.cookie_header 直接喂给 http_probe 跨账号/跨 IP/跨 TLS 指纹重放。\n4. L2 自动化对照：通过 actions 执行完整注册/发码流程，对比 interaction_mode='instant' 与 'human_like' 的拦截差异，附 traffic_id 写入 Fact/Finding。",
			Enabled:     true,
			Builtin:     true,
		},
	}

	reg := &SkillRegistry{
		skills: make(map[string]*SkillSpec, len(seeded)),
		order:  make([]string, 0, len(seeded)),
	}
	for _, s := range seeded {
		cp := s
		reg.skills[cp.ID] = &cp
		reg.order = append(reg.order, cp.ID)
	}
	return reg
}

// ListSkills returns snapshots of all skills in stable order.
func (r *SkillRegistry) ListSkills() []SkillSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]SkillSpec, 0, len(r.order))
	for _, id := range r.order {
		if s, ok := r.skills[id]; ok {
			out = append(out, *s)
		}
	}
	return out
}

// GetSkill returns a copy of a skill by ID.
func (r *SkillRegistry) GetSkill(id string) (SkillSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.skills[strings.TrimSpace(id)]
	if !ok {
		return SkillSpec{}, false
	}
	return *s, true
}

// CreateSkill adds a new custom (non-builtin) skill.
func (r *SkillRegistry) CreateSkill(in SkillSpec) (SkillSpec, error) {
	name := strings.TrimSpace(in.Name)
	content := strings.TrimSpace(in.Content)
	if name == "" || content == "" {
		return SkillSpec{}, errors.New("技能名称（name）和内容（content）不能为空")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = newPoolID("skill")
	}
	if _, exists := r.skills[id]; exists {
		return SkillSpec{}, fmt.Errorf("技能 ID %s 已存在", id)
	}
	cat := strings.TrimSpace(in.Category)
	if cat == "" {
		cat = "custom"
	}
	stored := &SkillSpec{
		ID:          id,
		Name:        name,
		Category:    cat,
		Description: strings.TrimSpace(in.Description),
		Content:     content,
		Enabled:     in.Enabled,
		Builtin:     false,
	}
	r.skills[id] = stored
	r.order = append(r.order, id)
	return *stored, nil
}

// UpdateSkill updates an existing skill's editable fields.
func (r *SkillRegistry) UpdateSkill(id string, in SkillSpec) (SkillSpec, error) {
	id = strings.TrimSpace(id)
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.skills[id]
	if !ok {
		return SkillSpec{}, ErrSkillNotFound
	}
	if strings.TrimSpace(in.Name) != "" {
		s.Name = strings.TrimSpace(in.Name)
	}
	if strings.TrimSpace(in.Category) != "" {
		s.Category = strings.TrimSpace(in.Category)
	}
	if in.Description != "" {
		s.Description = strings.TrimSpace(in.Description)
	}
	if strings.TrimSpace(in.Content) != "" {
		s.Content = strings.TrimSpace(in.Content)
	}
	s.Enabled = in.Enabled
	return *s, nil
}

// DeleteSkill removes a custom skill; built-in skills cannot be deleted.
func (r *SkillRegistry) DeleteSkill(id string) error {
	id = strings.TrimSpace(id)
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.skills[id]
	if !ok {
		return ErrSkillNotFound
	}
	if s.Builtin {
		return ErrBuiltinSkill
	}
	delete(r.skills, id)
	r.order = slices.DeleteFunc(r.order, func(x string) bool { return x == id })
	return nil
}

// BuildPromptAppendix formats all enabled skills into a prompt section for Planner/Worker.
func (r *SkillRegistry) BuildPromptAppendix() string {
	return r.BuildPromptAppendixFor(nil)
}

// BuildPromptAppendixFor formats enabled skills filtered by per-agent allowedSkillIDs.
// When allowedSkillIDs is nil or contains "*", all enabled skills are included.
// When allowedSkillIDs is an explicit empty slice, no skills are injected.
func (r *SkillRegistry) BuildPromptAppendixFor(allowedSkillIDs []string) string {
	if r == nil {
		return ""
	}
	allowAll := allowedSkillIDs == nil || slices.Contains(allowedSkillIDs, "*")
	if !allowAll && len(allowedSkillIDs) == 0 {
		return ""
	}
	allowedSet := make(map[string]struct{}, len(allowedSkillIDs))
	if !allowAll {
		for _, id := range allowedSkillIDs {
			allowedSet[strings.TrimSpace(id)] = struct{}{}
		}
	}
	skills := r.ListSkills()
	var b strings.Builder
	count := 0
	for _, s := range skills {
		if !s.Enabled {
			continue
		}
		if !allowAll {
			if _, ok := allowedSet[s.ID]; !ok {
				continue
			}
		}
		if count == 0 {
			b.WriteString("\n\n## 已启用攻防技能 (Active Skills)\n")
		}
		count++
		fmt.Fprintf(&b, "### %s (%s)\n%s\n", s.Name, s.ID, s.Content)
	}
	return b.String()
}
