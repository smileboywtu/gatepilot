package agent

import (
	"fmt"
	"slices"
	"strings"
)

// TestTemplate defines a user-selectable Chinese registration defense testing template.
// Each template provides high-level goals and methodology prompts for the autonomous AI planner and workers.
type TestTemplate struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Category          string `json:"category"`
	Description       string `json:"description"`
	DefaultChecked    bool   `json:"default_checked"`
	GoalPrompt        string `json:"goal_prompt"`
	MethodologyPrompt string `json:"methodology_prompt"`
}

// TemplatePreset groups templates into one-click assessment scenarios.
type TemplatePreset struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	TemplateIDs []string `json:"template_ids"`
}

// DefaultPrimaryObjective is the overarching red-team breach mission when the user does not specify a custom primary_objective.
const DefaultPrimaryObjective = "在授权范围与安全预算内，寻找至少一条可复现的注册防线突破路径（绕过频控/设备/验证码/邮箱校验），并定位全站最薄弱入口（木桶短板）"

// GoalSpec is an instantiated exploration goal derived from a TestTemplate and a target URL.
type GoalSpec struct {
	ID           string `json:"id"`
	TemplateID   string `json:"template_id,omitempty"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	Methodology  string `json:"methodology,omitempty"`
	Priority     string `json:"priority"`
	IsPrimary    bool   `json:"is_primary,omitempty"`
	ParentGoalID string `json:"parent_goal_id,omitempty"`
	Category     string `json:"category,omitempty"`
	Status       string `json:"status,omitempty"` // "pending" | "proven" | "cancelled"
}

// Constraint captures a safety or operational guardrail enforced during autonomous exploration.
type Constraint struct {
	ID       string `json:"id"`
	Type     string `json:"type,omitempty"` // "allow" | "deny" (empty for built-in safety rules)
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
}

var builtinTemplates = []TestTemplate{
	{
		ID:             "multi_entry_discovery",
		Name:           "注册面测绘与多入口木桶短板对比",
		Category:       "攻击面测绘",
		Description:    "自动发现目标站点的全部注册/发码/校验入口（Web、H5、API、旧版本路径等），识别不同入口之间的风控策略差异与木桶短板。",
		DefaultChecked: true,
		GoalPrompt:     "动态发现目标应用的所有注册相关入口、表单与后端 API，对比各入口在频控、验证码、设备校验与凭证核验上的防御强度差异，定位是否存在防护较弱的短板入口。",
		MethodologyPrompt: "1. 先使用 fetch_page_and_js 抓取目标首页及注册相关页面与同源 JS，提取表单字段、路由及接口路径。\n" +
			"2. 将发现的入口、端点、认证方式和风控控件通过 record_asset 写入资产图谱。\n" +
			"3. 对比多入口（如新版/旧版 API、邮箱/手机注册、H5/Web 表单）的必填校验项与错误返回，发现缺失防护的短板即记录 Fact 与 Finding。",
	},
	{
		ID:             "ip_ratelimit_spoof",
		Name:           "IP 频控与代理头伪造绕过",
		Category:       "频率控制",
		Description:    "检测注册与发码接口的 IP 维度限流策略，验证服务端是否错误信任 X-Forwarded-For、X-Real-IP、True-Client-IP 等客户端可伪造请求头。",
		DefaultChecked: true,
		GoalPrompt:     "验证目标注册/发码接口是否存在有效的 IP 频控阈值，以及是否可通过轮换代理头（如 X-Forwarded-For、X-Real-IP、Forwarded）绕过限流。",
		MethodologyPrompt: "1. 使用 http_probe 对已发现的注册或发码接口进行小批量连续探测（repeat 3-6 次），观察是否触发 429/限流响应及阈值。\n" +
			"2. 若触发限流，尝试轮换 X-Forwarded-For、X-Real-IP、CF-Connecting-IP、X-Client-IP 等代理头，验证限流是否被重置或绕过。\n" +
			"3. 记录完整流量证据 traffic_id，若无限流或代理头可绕过则通过 record_finding 上报并给出可信代理白名单修复建议。",
	},
	{
		ID:             "device_spoof",
		Name:           "设备频控与设备伪造对抗",
		Category:       "设备风控",
		Description:    "评估注册流程对设备指纹、Device-ID、User-Agent、Cookie 标识的绑定强度，检测是否存在仅依赖客户端可伪造参数导致的设备风控绕过。",
		DefaultChecked: true,
		GoalPrompt:     "验证目标注册接口是否实施设备维度频控，并测试修改或清空客户端设备标识（Device-ID、指纹头、Cookie、UA）后是否可绕过设备风控。",
		MethodologyPrompt: "1. 从前端 JS 与请求头中识别设备指纹字段（如 X-Device-ID、X-Fingerprint、device_id、fp 等）并记录到资产图谱。\n" +
			"2. 对比携带合法设备标识、空设备标识与随机伪造设备标识时的服务端响应差异。\n" +
			"3. 若服务端允许缺失或任意伪造设备标识持续通过注册校验，记录 Fact 与 Finding。",
	},
	{
		ID:             "script_automation",
		Name:           "脚本类自动化注册对抗",
		Category:       "人机对抗",
		Description:    "检测注册流程是否具备抗脚本自动化能力（如 CSRF/防重放 Nonce、人机验证强制服务端校验、关键步骤时序与会话绑定）。",
		DefaultChecked: true,
		GoalPrompt:     "验证是否可直接通过纯 HTTP 脚本重放完成注册流程，检查是否存在前端校验可跳过、无状态直调注册接口或缺少人机验证强制约束的问题。",
		MethodologyPrompt: "1. 尝试不经前端交互直接向注册提交端点发送最小必要参数，测试服务端是否强制校验前置步骤（如会话 Cookie、CSRF Token、图形/行为验证码票据）。\n" +
			"2. 测试篡改或移除前端生成的风控参数、时间戳、签名字段后接口是否仍放行。\n" +
			"3. 使用测试染色账号执行验证，发现可纯脚本直调注册时记录确凿证据与修复方案。",
	},
	{
		ID:             "code_captcha_bypass",
		Name:           "短信/发码与验证码机制缺陷",
		Category:       "验证码安全",
		Description:    "检测验证码发送频控、验证码复用、弱复杂度、空值/万能值绕过、验证码与目标账号未强绑定以及前端校验逻辑缺陷。",
		DefaultChecked: true,
		GoalPrompt:     "全面评估发码与验证码校验链路的安全性，包括发码频控、验证码绑定关系、重放/复用、失败次数锁定与跳过校验可能性。",
		MethodologyPrompt: "1. 探测发码接口的冷却时间与单账号/单 IP 频控，记录响应头与状态码。\n" +
			"2. 在提交注册时测试缺失验证码字段、空字符串、错误码多次尝试（小样本验证是否有错误次数锁定）以及跨账号复用验证码的可能性。\n" +
			"3. 严格控制请求次数在预算内，每步发现均记录 Fact 并关联 traffic_id。",
	},
	{
		ID:             "email_verification_bypass",
		Name:           "邮箱二次校验与泛域名/别名绕过",
		Category:       "凭证校验",
		Description:    "验证邮箱注册是否强制完成二次验证、是否拦截一次性/泛域名邮箱与 +alias / 点号别名变体（如 user+1@domain），防止单邮箱批量注册。",
		DefaultChecked: false,
		GoalPrompt:     "评估邮箱注册流程的凭证核验强度，验证未验证邮箱是否直接激活权限、以及是否对邮箱别名（+tag、大小写、点号归一化）与一次性域名做去重限制。",
		MethodologyPrompt: "1. 如配置了邮件验证通道，使用 mail_allocate 申请测试邮箱并配合 mail_wait_code 完成标准注册基线。\n" +
			"2. 测试未点击验证链接/未回填验证码前账号是否已获得有效会话或激活状态。\n" +
			"3. 测试邮箱别名变体（如加 +test 后缀、大小写变化）是否被视为独立新账号绕过唯一性约束；如邮箱通道未配置，则基于接口响应与错误提示评估邮箱校验策略。",
	},
		{
		ID:             "account_enumeration",
		Name:           "账号枚举探测",
		Category:       "信息泄露",
		Description:    "检测注册、检查用户名/邮箱/手机号可用性及发码接口是否通过响应内容、错误码或响应耗时差异暴露已注册账号。",
		DefaultChecked: true,
		GoalPrompt:     "识别注册与账号预检接口是否存在账号枚举风险，检查对已存在与不存在账号的返回消息、状态码或响应时延是否存在可区分差异。",
		MethodologyPrompt: "1. 查找注册页或 JS 中的账号唯一性检查接口（如 check-email、check-username、register、send-code）。\n" +
			"2. 分别使用明显不存在的随机测试账号与已知/重复提交的测试账号进行对比探测，比较状态码、错误文案与响应延迟。\n" +
			"3. 若接口明确泄露账号是否存在且缺乏频控/人机校验保护，记录 Finding 并建议统一模糊提示与限流。",
	},
	{
		ID:             "web_passive_fingerprint",
		Name:           "L0 被动传输指纹与请求头一致性对抗",
		Category:       "传输指纹",
		Description:    "参考 tls.peet.ws 被动指纹维度，检测目标对 UA、Client Hints、Header 顺序、JA3/JA4（TLS）与 Akamai HTTP/2 指纹的校验水位与跨层一致性。",
		DefaultChecked: true,
		GoalPrompt:     "通过 http_probe 的多档位 TLS/H2 与有序浏览器头对照实验，验证目标注册/发码接口是否拦截异常脚本被动指纹、是否可被拟真 JA3/JA4+H2 绕过，以及是否校验 TLS 与 UA/Client Hints 跨层一致性。",
		MethodologyPrompt: "1. 先使用 tls_profile='go_default' + header_profile='chrome_win' 作为脚本异常基线探测目标接口。\n" +
			"2. 切换为 tls_profile='chrome_win' + header_profile='chrome_win' 验证伪造全套被动指纹后拦截是否解除。\n" +
			"3. 构造跨层矛盾（tls_profile='safari_mac' + header_profile='chrome_win'）及 repeat=5 + rotate_profiles=true，检验跨层一致性校验与 JA3/JA4 聚类限流。",
	},
	{
		ID:             "web_browser_env_automation",
		Name:           "L1 浏览器环境伪造、风控 Token 与 L2 自动化对抗",
		Category:       "环境对抗",
		Description:    "通过真实受控 Chromium 测绘前端风控采集面，系统评估自动化特征隐藏、Debug 调试对抗、JS 注入、Canvas/WebGL/Audio/算力 OS 指纹伪造、Cookie/Storage 风控 Token 清理/剥离/篡改/L1→L0 重放与 L2 端到端自动化防线。",
		DefaultChecked: true,
		GoalPrompt:     "利用 browser_probe 摸清目标前端风控采集项与本地安全状态载体，按裸无头 → 隐身伪造 → 指纹扰动与矛盾环境 → Cookie/Storage Token 操控与 L1→L0 降维重放 → L2 端到端自动化逐级验证防线水位。",
		MethodologyPrompt: "1. 先用 browser_probe(profile={preset:'plain_headless'}, observe_fingerprints=true) 测绘目标 JS 实际采集的指纹 API（Canvas/WebGL/Audio/webdriver/CPU/OS/debugger）及写入的 Cookie/LocalStorage/SessionStorage。\n" +
			"2. 切换 stealth_win_chrome / mismatch_env 并轮换 fp_seed，验证自动化隐藏、反调试、Canvas/WebGL/算力伪造与跨维度一致性校验。\n" +
			"3. 执行 storage_ops 清理重置、剥离风控 Token、篡改注入，并将合法 Cookie/Token 喂给 http_probe 做 L1→L0 降维重放验证；最后用 actions 对比 instant 与 human_like 交互模式完成 L2 自动化验证。",
	},
}

var builtinPresets = []TemplatePreset{
	{
		ID:          "full_checkup",
		Name:        "上线前全面体检",
		Description: "覆盖全部 9 项注册防线模板（含 L0 被动指纹与 L1/L2 浏览器环境对抗），适合新业务上线前或风控改造后的全量回归评估。",
		TemplateIDs: []string{
			"multi_entry_discovery",
			"ip_ratelimit_spoof",
			"device_spoof",
			"script_automation",
			"code_captcha_bypass",
			"email_verification_bypass",
			"account_enumeration",
			"web_passive_fingerprint",
			"web_browser_env_automation",
		},
	},
	{
		ID:          "web_deep_audit",
		Name:        "复杂 Web 全栈深度对抗（L0→L2）",
		Description: "专攻接入前端风控 SDK / WAF 的复杂 Web 站点，覆盖多入口测绘、L0 被动传输指纹（JA3/H2/UA）、L1 浏览器环境与风控 Token 操控、L2 自动化与频控/OTP 联动。",
		TemplateIDs: []string{
			"multi_entry_discovery",
			"web_passive_fingerprint",
			"web_browser_env_automation",
			"ip_ratelimit_spoof",
			"device_spoof",
			"code_captcha_bypass",
		},
	},
	{
		ID:          "quick_smoke",
		Name:        "快速冒烟排查",
		Description: "聚焦入口测绘、IP 频控绕过与验证码机制三大核心防线，快速定位高危短板。",
		TemplateIDs: []string{
			"multi_entry_discovery",
			"ip_ratelimit_spoof",
			"code_captcha_bypass",
		},
	},
	{
		ID:          "email_focus",
		Name:        "邮箱注册专项",
		Description: "针对邮箱注册场景，重点评估多入口差异、邮箱二次校验/别名绕过与账号枚举风险。",
		TemplateIDs: []string{
			"multi_entry_discovery",
			"email_verification_bypass",
			"account_enumeration",
		},
	},
}

// ListTemplates returns a copy of all built-in Chinese registration defense templates.
func ListTemplates() []TestTemplate {
	out := make([]TestTemplate, len(builtinTemplates))
	copy(out, builtinTemplates)
	return out
}

// GetTemplate looks up a built-in template by ID.
func GetTemplate(id string) (TestTemplate, bool) {
	id = strings.TrimSpace(id)
	for _, t := range builtinTemplates {
		if t.ID == id {
			return t, true
		}
	}
	return TestTemplate{}, false
}

// ListPresets returns a copy of all built-in template presets.
func ListPresets() []TemplatePreset {
	out := make([]TemplatePreset, len(builtinPresets))
	for i, p := range builtinPresets {
		cp := p
		cp.TemplateIDs = slices.Clone(p.TemplateIDs)
		out[i] = cp
	}
	return out
}

// GetPreset looks up a built-in preset by ID.
func GetPreset(id string) (TemplatePreset, bool) {
	id = strings.TrimSpace(id)
	for _, p := range builtinPresets {
		if p.ID == id {
			cp := p
			cp.TemplateIDs = slices.Clone(p.TemplateIDs)
			return cp, true
		}
	}
	return TemplatePreset{}, false
}

// BuildInitialGoals converts selected template IDs, a target URL, and an optional user note
// (such as HAR/cURL clues or scope remarks) into concrete exploration goals and safety constraints.
func BuildInitialGoals(targetURL string, templateIDs []string, note string) ([]GoalSpec, []Constraint) {
	targetURL = strings.TrimSpace(targetURL)
	note = strings.TrimSpace(note)

	selected := make([]TestTemplate, 0, len(builtinTemplates))
	seen := make(map[string]struct{})

	if len(templateIDs) == 0 {
		for _, t := range builtinTemplates {
			if t.DefaultChecked {
				selected = append(selected, t)
				seen[t.ID] = struct{}{}
			}
		}
	} else {
		for _, rawID := range templateIDs {
			id := strings.TrimSpace(rawID)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			if tpl, ok := GetTemplate(id); ok {
				selected = append(selected, tpl)
				seen[id] = struct{}{}
			}
		}
		if len(selected) == 0 {
			for _, t := range builtinTemplates {
				if t.DefaultChecked {
					selected = append(selected, t)
				}
			}
		}
	}

	goals := make([]GoalSpec, 0, len(selected))
	for i, tpl := range selected {
		desc := fmt.Sprintf("目标地址：%s。%s", targetURL, tpl.GoalPrompt)
		if note != "" {
			desc += fmt.Sprintf("\n用户补充线索：%s", note)
		}
		priority := "medium"
		if tpl.ID == "multi_entry_discovery" || tpl.ID == "ip_ratelimit_spoof" || tpl.ID == "code_captcha_bypass" {
			priority = "high"
		}
		goals = append(goals, GoalSpec{
			ID:          fmt.Sprintf("goal_%d_%s", i+1, tpl.ID),
			TemplateID:  tpl.ID,
			Title:       tpl.Name,
			Description: desc,
			Methodology: tpl.MethodologyPrompt,
			Priority:    priority,
		})
	}

	constraints := []Constraint{
		{
			ID:       "c_scope",
			Rule:     "所有主动探测必须严格限定在授权目标域名与允许路径范围内，严禁访问范围外第三方站点。",
			Severity: "mandatory",
		},
		{
			ID:       "c_dyeing",
			Rule:     "所有出站 HTTP 请求自动携带 GatePilot 流量染色标记，禁止尝试移除或绕过染色与限流护栏。",
			Severity: "mandatory",
		},
		{
			ID:       "c_non_destructive",
			Rule:     "仅使用测试染色凭据与小样本探测验证防御机制，禁止批量创建垃圾账号、大规模暴力破解或破坏性操作。",
			Severity: "mandatory",
		},
		{
			ID:       "c_evidence",
			Rule:     "任何发现（Finding）必须基于真实可复现的流量记录（traffic_id）与观察事实（Fact），禁止臆测或伪造结论。",
			Severity: "mandatory",
		},
	}

	return goals, constraints
}
