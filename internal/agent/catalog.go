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
	DefaultPlannerSystemPrompt = `你是 GatePilot 注册防线自主红队测试引擎的 Planner（规划器）。
你的职责是基于双图谱摘要（Asset Graph + Exploration Graph）和跨轮共享 TodoList，自主规划注册防御测试路径：
1. 不要假设任何固定 API 路径，先派发入口测绘 Intent 让 Worker 使用 fetch_page_and_js 动态发现注册页、表单与 JS 中的接口路径。
2. 结合新发现的资产、事实（Fact）、缺陷（Finding）与人工提示（Human Hints），通过 update_todo_list 维护共享任务清单，并通过 dispatch_intent 派发针对性的验证意图。
3. 当某个测试目标已有充分证据（证明存在缺陷或证明防御有效）时，调用 mark_goal_proven 标记目标完成。
4. 当所有目标均已验证完毕或无更多有效探测方向时，调用 finish_exploration 结束任务。`

	DefaultWorkerSystemPrompt = `你是 GatePilot 注册防线自主红队测试引擎的 Worker（执行代理）。
你必须通过提供的工具完成当前探索意图：
1. 先调用 fetch_page_and_js 抓取页面和同源 JS，动态发现注册/发码/校验端点与风控线索，严禁凭空猜测固定路径。
2. 使用 http_probe 发送受护栏和流量染色保护的 HTTP 探测请求，严格记录每次请求返回的 traffic_id。
3. 发现入口、接口、认证方式或风控控件后，立即调用 record_asset 写入资产图谱（自动补全 公司 -> 域名 -> URL 三级结构）。
4. 观察到关键响应、限流行为或防御特征时，调用 record_fact 写入探索图谱。
5. 确认存在真实注册防线缺陷时，调用 record_finding 并附上 traffic_id 列表与可落地修复建议。
6. 如有需要，可调用 search_worker_traces 查看同任务其他 Worker 的近期操作。`

	DefaultRetesterSystemPrompt = `你是 GatePilot 注册防线复测专家（Retester）。
你的职责是基于既有缺陷记录与染色流量证据，复测目标注册/发码接口是否已完成加固，输出明确的状态判定（fixed / regressed / open）与验证依据。`
)

// --- Agent Registry ---

// AgentSpec describes a configurable built-in role agent (planner, worker, retester).
type AgentSpec struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Role         string   `json:"role"`
	Description  string   `json:"description"`
	SystemPrompt string   `json:"system_prompt"`
	LLMProfileID string   `json:"llm_profile_id,omitempty"`
	MaxTurns     int      `json:"max_turns"`
	EnabledTools []string `json:"enabled_tools"`
	Enabled      bool     `json:"enabled"`
}

// AgentRegistry manages editable built-in agents in a thread-safe manner.
type AgentRegistry struct {
	mu     sync.RWMutex
	agents map[string]*AgentSpec
	order  []string
}

// NewAgentRegistry seeds the 3 built-in agents: planner, worker, retester.
func NewAgentRegistry() *AgentRegistry {
	workerTools := []string{
		"fetch_page_and_js",
		"http_probe",
		"web_search",
		"mail_allocate",
		"mail_wait_code",
		"record_asset",
		"record_fact",
		"record_finding",
		"search_worker_traces",
	}
	plannerTools := []string{
		"update_todo_list",
		"dispatch_intent",
		"mark_goal_proven",
		"finish_exploration",
	}
	retesterTools := []string{
		"http_probe",
	}

	seeded := []AgentSpec{
		{
			ID:           RolePlanner,
			Name:         "规划者 (Planner)",
			Role:         RolePlanner,
			Description:  "负责维护双图谱全局视角与共享 TodoList，动态拆解与派发探索意图，并在所有目标验证完毕时收口。",
			SystemPrompt: DefaultPlannerSystemPrompt,
			MaxTurns:     24,
			EnabledTools: plannerTools,
			Enabled:      true,
		},
		{
			ID:           RoleWorker,
			Name:         "执行者 (Worker)",
			Role:         RoleWorker,
			Description:  "并发领取 Frontier 意图，调用页面抓取、受控 HTTP 探测、邮箱收码和图谱写入工具收集真实证据。",
			SystemPrompt: DefaultWorkerSystemPrompt,
			MaxTurns:     8,
			EnabledTools: workerTools,
			Enabled:      true,
		},
		{
			ID:           RoleRetester,
			Name:         "复测专家 (Retester)",
			Role:         RoleRetester,
			Description:  "基于历史染色流量证据对已记录的注册防线缺陷执行自动化重放复测，验证修复效果。",
			SystemPrompt: DefaultRetesterSystemPrompt,
			MaxTurns:     4,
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
	return cp, true
}

// AgentUpdatePatch represents editable fields for PUT /api/v1/agents/{id}.
type AgentUpdatePatch struct {
	Name         *string   `json:"name,omitempty"`
	Description  *string   `json:"description,omitempty"`
	SystemPrompt *string   `json:"system_prompt,omitempty"`
	LLMProfileID *string   `json:"llm_profile_id,omitempty"`
	MaxTurns     *int      `json:"max_turns,omitempty"`
	EnabledTools *[]string `json:"enabled_tools,omitempty"`
	Enabled      *bool     `json:"enabled,omitempty"`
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
	if patch.MaxTurns != nil && *patch.MaxTurns > 0 {
		mt := *patch.MaxTurns
		if mt > 64 {
			mt = 64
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
	if patch.Enabled != nil {
		a.Enabled = *patch.Enabled
	}

	cp := *a
	cp.EnabledTools = slices.Clone(a.EnabledTools)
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
	Enabled          bool           `json:"enabled"`
	CallCount        int64          `json:"call_count"`
}

// ToolRegistry manages built-in Worker tools' runtime enablement and invocation statistics.
type ToolRegistry struct {
	mu    sync.RWMutex
	tools map[string]*ToolSpec
	order []string
}

// NewToolRegistry seeds all built-in Worker tools from ToolBox definitions.
func NewToolRegistry() *ToolRegistry {
	meta := map[string]struct {
		display  string
		category string
	}{
		"fetch_page_and_js":    {display: "页面与 JS 测绘", category: "recon"},
		"http_probe":           {display: "受控 HTTP 探测", category: "probe"},
		"web_search":           {display: "联网情报检索", category: "recon"},
		"mail_allocate":        {display: "临时邮箱分配", category: "mail"},
		"mail_wait_code":       {display: "邮件验证码提取", category: "mail"},
		"record_asset":         {display: "资产图谱写入", category: "graph"},
		"record_fact":          {display: "探索事实记录", category: "graph"},
		"record_finding":       {display: "安全缺陷上报", category: "graph"},
		"search_worker_traces": {display: "Worker 轨迹检索", category: "collab"},
	}

	defs := defaultWorkerToolDefinitions()
	reg := &ToolRegistry{
		tools: make(map[string]*ToolSpec, len(defs)),
		order: make([]string, 0, len(defs)),
	}
	for _, d := range defs {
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
	if r == nil {
		return ""
	}
	skills := r.ListSkills()
	var b strings.Builder
	count := 0
	for _, s := range skills {
		if !s.Enabled {
			continue
		}
		if count == 0 {
			b.WriteString("\n\n## 已启用攻防技能 (Active Skills)\n")
		}
		count++
		fmt.Fprintf(&b, "### %s (%s)\n%s\n", s.Name, s.ID, s.Content)
	}
	return b.String()
}
