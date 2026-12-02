import type {
  ActivityEventType,
  ApprovalStatus,
  BroadcastCategory,
  BroadcastLevel,
  InterceptMode,
  ReasoningEffort,
  RetestStatus,
  Severity,
  TaskStatus,
  TemplatePreset,
  TerminalReason,
  TestTemplate,
  TodoStatus,
} from './types'

export const DEFAULT_PRIMARY_OBJECTIVE =
  '在授权范围与安全预算内，寻找至少一条可复现的注册防线突破路径并定位全站最薄弱入口（木桶短板）'

export const FALLBACK_TEMPLATES: TestTemplate[] = [
  {
    id: 'multi_entry_discovery',
    name: '注册面测绘与多入口木桶短板对比',
    category: '资产测绘',
    description: '自动发现 Web / H5 / API 等所有注册与发码入口，对比不同入口防护水位差异，定位最薄弱短板。',
    default_checked: true,
  },
  {
    id: 'ip_ratelimit_spoof',
    name: 'IP 频控与代理头伪造绕过',
    category: '频控对抗',
    description: '探测注册及发码接口的单 IP 频率限制，验证 X-Forwarded-For / X-Real-IP 等代理头是否可绕过限流。',
    default_checked: true,
  },
  {
    id: 'device_spoof',
    name: '设备频控与设备伪造对抗',
    category: '频控对抗',
    description: '验证设备指纹字段（如 Device-Id / 客户端标识）缺失、篡改或随机轮换时，是否仍可批量完成注册。',
    default_checked: true,
  },
  {
    id: 'script_automation',
    name: '脚本类自动化注册对抗',
    category: '自动化对抗',
    description: '检验纯 HTTP 脚本在无浏览器环境、固定 UA 或最小参数集下直接调用注册接口的拦截能力。',
    default_checked: true,
  },
  {
    id: 'code_captcha_bypass',
    name: '短信/发码与验证码机制缺陷',
    category: '人机与发码',
    description: '排查验证码字段可空、重放复用、未绑定目标账号，以及发码接口高频刷取等机制缺陷。',
    default_checked: true,
  },
  {
    id: 'email_verification_bypass',
    name: '邮箱二次校验与泛域名/别名绕过',
    category: '邮箱注册',
    description: '验证邮箱注册是否强制闭环激活、是否允许一次性域名或 +alias 别名无限派生注册。',
    default_checked: false,
  },
  {
    id: 'account_enumeration',
    name: '账号枚举探测',
    category: '信息泄露',
    description: '通过响应状态码、错误文案与耗时差异，评估手机号/邮箱/用户名是否可被批量枚举碰撞。',
    default_checked: true,
  },
  {
    id: 'web_passive_fingerprint',
    name: 'L0 被动传输指纹与请求头一致性对抗',
    category: '传输指纹',
    description: '检测目标对 UA、Client Hints、Header 顺序、JA3/JA4（TLS）与 Akamai HTTP/2 指纹的校验水位与跨层一致性。',
    default_checked: true,
  },
  {
    id: 'web_browser_env_automation',
    name: 'L1 浏览器环境伪造、风控 Token 与 L2 自动化对抗',
    category: '环境对抗',
    description: '通过受控 Chromium 测绘前端风控采集面，评估自动化隐藏、反调试、Canvas/WebGL/Audio/算力指纹伪造、Token 操控与 L2 端到端自动化防线。',
    default_checked: true,
  },
]

export const FALLBACK_PRESETS: TemplatePreset[] = [
  {
    id: 'full_checkup',
    name: '上线前全面体检',
    description: '覆盖全部 9 项注册防护评估模板（含 L0 被动指纹与 L1/L2 浏览器环境对抗），适合发版前完整排查木桶短板。',
    template_ids: [
      'multi_entry_discovery',
      'ip_ratelimit_spoof',
      'device_spoof',
      'script_automation',
      'code_captcha_bypass',
      'email_verification_bypass',
      'account_enumeration',
      'web_passive_fingerprint',
      'web_browser_env_automation',
    ],
  },
  {
    id: 'web_deep_audit',
    name: '复杂 Web 全栈深度对抗（L0→L2）',
    description: '专攻接入前端风控 SDK / WAF 的复杂 Web 站点，覆盖多入口测绘、L0 被动传输指纹、L1 浏览器环境与风控 Token 操控及 L2 自动化对抗。',
    template_ids: [
      'multi_entry_discovery',
      'web_passive_fingerprint',
      'web_browser_env_automation',
      'ip_ratelimit_spoof',
      'device_spoof',
      'code_captcha_bypass',
    ],
  },
  {
    id: 'quick_smoke',
    name: '快速冒烟排查',
    description: '聚焦入口发现、IP 频控与验证码绕过，快速验证核心注册防线。',
    template_ids: ['multi_entry_discovery', 'ip_ratelimit_spoof', 'code_captcha_bypass'],
  },
  {
    id: 'email_focus',
    name: '邮箱注册专项',
    description: '针对邮箱注册、激活闭环、别名绕过与账号枚举做深度探测。',
    template_ids: ['multi_entry_discovery', 'email_verification_bypass', 'account_enumeration'],
  },
]

export const TASK_STATUS_META: Record<
  TaskStatus,
  { label: string; badge: 'cyan' | 'amber' | 'emerald' | 'slate' | 'coral' | 'default' }
> = {
  pending: { label: '等待启动', badge: 'slate' },
  running: { label: '运行中', badge: 'cyan' },
  wrapping_up: { label: '收尾中', badge: 'amber' },
  paused: { label: '已暂停', badge: 'amber' },
  completed: { label: '已完成', badge: 'emerald' },
  stopped: { label: '已停止', badge: 'slate' },
  failed: { label: '执行失败', badge: 'coral' },
}

export const TERMINAL_REASON_META: Record<
  TerminalReason,
  { label: string; badge: 'emerald' | 'amber' | 'coral' | 'slate' | 'cyan' }
> = {
  goal_proven: { label: '目标已验证完成', badge: 'emerald' },
  timeout_wrapup: { label: '超时优雅收尾', badge: 'amber' },
  budget_exhausted: { label: '请求预算耗尽', badge: 'amber' },
  manual_stop: { label: '人工手动停止', badge: 'slate' },
  error: { label: '异常终止', badge: 'coral' },
}

export const REASONING_EFFORT_META: Record<
  ReasoningEffort,
  { label: string; shortLabel: string; badge: 'slate' | 'cyan' | 'emerald' | 'amber' | 'purple' }
> = {
  default: { label: '默认（不发送）', shortLabel: '思考默认', badge: 'slate' },
  off: { label: '关闭 (off)', shortLabel: '关闭思考', badge: 'slate' },
  low: { label: '低 (low)', shortLabel: '低思考', badge: 'cyan' },
  medium: { label: '中 (medium)', shortLabel: '中思考', badge: 'emerald' },
  high: { label: '高 (high)', shortLabel: '高思考', badge: 'amber' },
  max: { label: '极高 (max)', shortLabel: '极高思考', badge: 'purple' },
}

export const BROADCAST_LEVEL_META: Record<
  BroadcastLevel,
  { label: string; badge: 'cyan' | 'emerald' | 'amber' | 'coral' | 'slate'; border: string; bg: string; dot: string }
> = {
  critical: {
    label: '关键发现',
    badge: 'coral',
    border: 'border-red-300',
    bg: 'bg-red-50',
    dot: 'bg-red-600',
  },
  success: {
    label: '里程碑',
    badge: 'emerald',
    border: 'border-emerald-300',
    bg: 'bg-emerald-50',
    dot: 'bg-emerald-600',
  },
  warn: {
    label: '预警/降级',
    badge: 'amber',
    border: 'border-amber-300',
    bg: 'bg-amber-50',
    dot: 'bg-amber-500',
  },
  info: {
    label: '进展播报',
    badge: 'slate',
    border: 'border-neutral-200',
    bg: 'bg-neutral-50',
    dot: 'bg-neutral-500',
  },
}

export const BROADCAST_CATEGORY_META: Record<BroadcastCategory, string> = {
  goal: '目标',
  intent: '意图',
  fact: '关键事实',
  asset: '资产发现',
  finding: '短板确认',
  human: '人工提示',
  approval: '高危拦截',
  intercept: '高危拦截',
  lifecycle: '任务状态',
  planner: '意图规划',
  llm_failover: 'LLM 容灾',
  wrapup: '优雅收尾',
}

export const INTERCEPT_MODE_META: Record<
  InterceptMode,
  { label: string; shortLabel: string; description: string; badge: 'slate' | 'amber' | 'purple' }
> = {
  off: {
    label: '关闭（全自动）',
    shortLabel: '关闭',
    description: '关闭高危拦截，全自动执行 — 适合本地靶场与快速回归',
    badge: 'slate',
  },
  manual: {
    label: '人工审批放行',
    shortLabel: '人工审批',
    description: '命中高危规则时挂起 Worker，等待人工确认单次放行/放行同类/拒绝',
    badge: 'amber',
  },
  custody: {
    label: 'Agent 高危托管',
    shortLabel: 'Agent托管',
    description: '由风控审查 Agent 结合红线约束自动研判放行或拦截，存疑自动升级人工',
    badge: 'purple',
  },
}

export const APPROVAL_STATUS_META: Record<
  ApprovalStatus,
  { label: string; badge: 'coral' | 'emerald' | 'amber' | 'purple' | 'slate' }
> = {
  pending: { label: '待审批', badge: 'coral' },
  approved: { label: '人工放行', badge: 'emerald' },
  rejected: { label: '人工拒绝', badge: 'amber' },
  auto_approved: { label: '托管放行', badge: 'purple' },
  auto_rejected: { label: '托管拦截', badge: 'coral' },
  timeout_rejected: { label: '超时自动拒绝', badge: 'coral' },
}

export const SEVERITY_META: Record<
  Severity,
  { label: string; badge: 'coral' | 'amber' | 'blue' | 'cyan' | 'emerald' | 'slate'; color: string }
> = {
  critical: { label: '危急', badge: 'coral', color: '#DC2626' },
  high: { label: '高危', badge: 'amber', color: '#D97706' },
  medium: { label: '中危', badge: 'blue', color: '#2563EB' },
  low: { label: '低危', badge: 'slate', color: '#64748B' },
  info: { label: '提示', badge: 'slate', color: '#94A3B8' },
}

export const RETEST_STATUS_META: Record<
  RetestStatus,
  { label: string; badge: 'slate' | 'cyan' | 'emerald' | 'coral' | 'amber' }
> = {
  none: { label: '未复测', badge: 'slate' },
  pending: { label: '排队复测', badge: 'cyan' },
  running: { label: '复测中', badge: 'cyan' },
  fixed: { label: '已修复', badge: 'emerald' },
  open: { label: '仍存在', badge: 'coral' },
  regressed: { label: '已回归', badge: 'amber' },
  duplicate: { label: '重复', badge: 'slate' },
  false_positive: { label: '误报', badge: 'slate' },
  ignored: { label: '已忽略', badge: 'slate' },
}

export const TODO_STATUS_META: Record<
  TodoStatus,
  { label: string; badge: 'slate' | 'cyan' | 'emerald' | 'coral' | 'amber' }
> = {
  pending: { label: '待执行', badge: 'slate' },
  in_progress: { label: '探索中', badge: 'cyan' },
  done: { label: '已完成', badge: 'emerald' },
  blocked: { label: '受阻', badge: 'amber' },
  skipped: { label: '已跳过', badge: 'slate' },
}

export const EVENT_TYPE_META: Record<
  ActivityEventType | string,
  { label: string; badge: 'cyan' | 'emerald' | 'amber' | 'coral' | 'slate' | 'default' }
> = {
  planner_think: { label: 'Planner 思考', badge: 'cyan' },
  todo_updated: { label: '清单更新', badge: 'default' },
  intent_dispatched: { label: '意图派发', badge: 'cyan' },
  worker_tool_call: { label: '工具调用', badge: 'amber' },
  worker_tool_result: { label: '工具返回', badge: 'emerald' },
  graph_updated: { label: '图谱更新', badge: 'slate' },
  finding_created: { label: '发现短板', badge: 'coral' },
  human_hint: { label: '人工介入', badge: 'amber' },
  task_status: { label: '状态变更', badge: 'slate' },
  broadcast: { label: '战况播报', badge: 'cyan' },
  approval_required: { label: '高危拦截待审', badge: 'coral' },
  approval_decided: { label: '高危审批完成', badge: 'emerald' },
  goal_updated: { label: '目标变更', badge: 'cyan' },
  constraint_updated: { label: '约束变更', badge: 'amber' },
  mainagent_chat: { label: '主控指挥', badge: 'amber' },
}

export function getTemplateName(templateId: string, templates: TestTemplate[] = FALLBACK_TEMPLATES): string {
  const found = templates.find((t) => t.id === templateId)
  return found ? found.name : templateId
}
