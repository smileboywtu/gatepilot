<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  Bot,
  Check,
  CheckCheck,
  ChevronDown,
  ChevronUp,
  Clock,
  ExternalLink,
  Filter,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Settings2,
  ShieldAlert,
  ShieldCheck,
  ShieldOff,
  Sliders,
  Trash2,
  UserCheck,
  X,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import {
  decideApproval,
  getInterceptConfig,
  listGlobalApprovals,
  listLLMProfiles,
  listTasks,
  updateInterceptConfig,
} from '@/api/client'
import { APPROVAL_STATUS_META, INTERCEPT_MODE_META } from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import type {
  ApprovalDecision,
  ApprovalRecord,
  BuiltinInterceptRule,
  CustodyFallback,
  CustomInterceptRule,
  InterceptConfig,
  InterceptMode,
  LLMProfile,
  Task,
} from '@/api/types'

const emit = defineEmits<{
  openTask: [taskId: string]
  pendingCountChange: [count: number]
}>()

type MainTab = 'queue' | 'config'
type StatusFilter = 'all' | 'pending' | 'approved' | 'rejected' | 'custody'

const DEFAULT_CUSTODY_PROMPT =
  '你是 GatePilot 高危操作自动托管审查官（Custody Reviewer）。你的职责是审查触发高危规则的 Worker 工具调用：在满足授权范围与非破坏性原则的前提下可放行；若违反任何 deny 约束、可能触发真实资金/短信轰炸/破坏性删除，或信息不足无法确认安全，必须拒绝或交由人工审查。严格仅返回 JSON：{"decision":"approve"或"reject"或"uncertain","reason":"简短中文审计理由"}。'

const activeTab = ref<MainTab>('queue')

const loading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')

const approvals = ref<ApprovalRecord[]>([])
const taskMap = ref<Record<string, Task>>({})

const statusFilter = ref<StatusFilter>('all')
const searchQuery = ref('')
const expandedIds = ref<Record<string, boolean>>({})
const decisionNotes = ref<Record<string, string>>({})
const decidingId = ref<string | null>(null)

// Tab 2: 拦截规则与 LLM 托管配置
const configLoading = ref(false)
const configSaving = ref(false)
const configError = ref('')
const configSuccess = ref('')
const savedConfigSnapshot = ref('')
const llmProfiles = ref<LLMProfile[]>([])
const activeProfileId = ref('')

const DEFAULT_BUILTIN_RULES: BuiltinInterceptRule[] = [
  {
    id: 'builtin_destructive_http',
    name: '敏感写操作（破坏性 HTTP）',
    category: '敏感写操作',
    severity: 'high',
    description: '拦截 http_probe 发起的 DELETE 破坏性 HTTP 请求，防止误删目标业务数据或状态',
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin_dangerous_shell',
    name: '危险命令 / Bash 防护',
    category: '危险命令 / Bash 防护',
    severity: 'critical',
    description:
      '跨所有工具（含内置与 MCP 工具）检测高危 Shell / SQL 命令模式：rm -rf、mkfs、dd if=、shutdown、reboot、curl/wget ... | sh、chmod 777、DROP TABLE、TRUNCATE TABLE',
    enabled: true,
    builtin: true,
  },
  {
    id: 'builtin_sensitive_files',
    name: '敏感凭据与本地文件',
    category: '敏感凭据与本地文件',
    severity: 'critical',
    description:
      '跨所有工具（含内置与 MCP 工具）拦截访问本地敏感凭据与系统文件路径：/etc/passwd、/etc/shadow、~/.ssh、.ssh/id_、id_rsa、id_ed25519、.env',
    enabled: true,
    builtin: true,
  },
]

const CUSTODY_TIMEOUT_PRESETS = [15, 30, 60]
const MANUAL_TIMEOUT_PRESETS = [60, 180, 300, 600]

const interceptConfig = ref<InterceptConfig>({
  default_mode: 'off',
  burst_repeat_enabled: true,
  burst_repeat_threshold: 5,
  sensitive_url_enabled: true,
  sensitive_keywords: ['pay', 'order', 'delete', 'admin', 'sms', 'send-sms', 'send_sms'],
  mcp_intercept_enabled: false,
  builtin_rules: DEFAULT_BUILTIN_RULES.map((r) => ({ ...r })),
  custom_rules: [],
  custody_profile_id: '',
  custody_fallback: 'escalate_manual',
  custody_timeout_seconds: 30,
  manual_timeout_seconds: 300,
  custody_system_prompt: DEFAULT_CUSTODY_PROMPT,
})

const newKeyword = ref('')
const showNewRuleForm = ref(false)
const newRule = ref<Omit<CustomInterceptRule, 'id'>>({
  name: '',
  tool_pattern: 'http_probe',
  arg_pattern: '',
  risk_reason: '',
  enabled: true,
})

const DEFAULT_MODE_OPTIONS: Array<{
  value: InterceptMode
  title: string
  subtitle: string
  badge: 'slate' | 'amber' | 'purple'
}> = [
  {
    value: 'off',
    title: '关闭（全自动）',
    subtitle: '新建任务默认不触发高危拦截，适合隔离本地靶场快速验证',
    badge: 'slate',
  },
  {
    value: 'manual',
    title: '人工审批',
    subtitle: '命中高危规则时挂起 Worker，等待操作员确认单次放行/放行同类/拒绝',
    badge: 'amber',
  },
  {
    value: 'custody',
    title: 'Agent 高危托管',
    subtitle: '由风控托管 LLM 结合红线约束自动研判，不确定或失败时按兜底策略处理',
    badge: 'purple',
  },
]

const CUSTODY_FALLBACK_OPTIONS: Array<{
  value: CustodyFallback
  title: string
  desc: string
}> = [
  {
    value: 'escalate_manual',
    title: '转人工审批（推荐）',
    desc: '托管模型调用失败、超时或返回 uncertain 时，自动挂起并推送至人工审批队列，避免静默误拦截。',
  },
  {
    value: 'auto_reject',
    title: '直接拒绝拦截',
    desc: '托管模型调用失败或无法确认安全时，基于 fail-safe 原则立即自动拦截拒绝。',
  },
]

let pollTimer: ReturnType<typeof setInterval> | null = null
let countdownTimer: ReturnType<typeof setInterval> | null = null
const nowMs = ref(Date.now())

const enabledProfiles = computed(() => llmProfiles.value.filter((p) => p.enabled))

const hasUnsavedChanges = computed(
  () => Boolean(savedConfigSnapshot.value) && JSON.stringify(interceptConfig.value) !== savedConfigSnapshot.value,
)

function resetConfigChanges() {
  if (!savedConfigSnapshot.value) return
  try {
    interceptConfig.value = JSON.parse(savedConfigSnapshot.value) as InterceptConfig
    configError.value = ''
    configSuccess.value = ''
  } catch {
    // 忽略快照解析失败
  }
}

const activeProfileLabel = computed(() => {
  const found = llmProfiles.value.find((p) => p.id === activeProfileId.value)
  if (found) return `${found.name} (${found.model})`
  return '当前激活模型'
})

function isCustodyDecision(rec: ApprovalRecord): boolean {
  return (
    rec.decision_by === 'custody_agent' ||
    rec.status === 'auto_approved' ||
    rec.status === 'auto_rejected'
  )
}

function isTimeoutDecision(rec: ApprovalRecord): boolean {
  return rec.status === 'timeout_rejected' || rec.decision_by === 'timeout'
}

function getRemainingSeconds(expiresAt?: string): number | null {
  if (!expiresAt) return null
  const expMs = new Date(expiresAt).getTime()
  if (Number.isNaN(expMs)) return null
  return Math.max(0, Math.ceil((expMs - nowMs.value) / 1000))
}

function formatCountdown(expiresAt?: string): string {
  const rem = getRemainingSeconds(expiresAt)
  if (rem === null) return ''
  if (rem <= 0) return '即将超时自动拒绝'
  if (rem < 60) return `剩余 ${rem}s`
  const mins = Math.floor(rem / 60)
  const secs = rem % 60
  return `剩余 ${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`
}

function builtinSeverityBadge(severity: string): 'coral' | 'amber' | 'cyan' | 'slate' {
  switch (severity) {
    case 'critical':
      return 'coral'
    case 'high':
      return 'amber'
    case 'medium':
      return 'cyan'
    default:
      return 'slate'
  }
}

function builtinSeverityLabel(severity: string): string {
  switch (severity) {
    case 'critical':
      return '极高危'
    case 'high':
      return '高危'
    case 'medium':
      return '中危'
    default:
      return severity
  }
}

// 顶部 KPI 汇总（基于全局记录）
const kpiStats = computed(() => {
  let pending = 0
  let humanApproved = 0
  let custodyApproved = 0
  let humanRejected = 0
  let custodyRejected = 0
  let timeoutRejected = 0

  for (const item of approvals.value) {
    if (item.status === 'pending') pending++
    else if (item.status === 'approved') humanApproved++
    else if (item.status === 'auto_approved') custodyApproved++
    else if (item.status === 'rejected') humanRejected++
    else if (item.status === 'auto_rejected') custodyRejected++
    else if (item.status === 'timeout_rejected') timeoutRejected++
  }

  return {
    total: approvals.value.length,
    pending,
    humanApproved,
    custodyApproved,
    rejectedTotal: humanRejected + custodyRejected + timeoutRejected,
    humanRejected,
    custodyRejected,
    timeoutRejected,
    approvedTotal: humanApproved + custodyApproved,
    custodyTotal: custodyApproved + custodyRejected,
  }
})

const filterOptions = computed<Array<{ id: StatusFilter; label: string; count: number }>>(() => [
  { id: 'all', label: '全部', count: kpiStats.value.total },
  { id: 'pending', label: '待审批', count: kpiStats.value.pending },
  { id: 'approved', label: '已放行', count: kpiStats.value.approvedTotal },
  { id: 'rejected', label: '已拒绝', count: kpiStats.value.rejectedTotal },
  { id: 'custody', label: 'Agent 托管', count: kpiStats.value.custodyTotal },
])

function getTaskDisplayName(taskId: string): string {
  const t = taskMap.value[taskId]
  return t?.name || taskId
}

function matchesSearch(rec: ApprovalRecord): boolean {
  const q = searchQuery.value.trim().toLowerCase()
  if (!q) return true
  const taskName = (taskMap.value[rec.task_id]?.name || '').toLowerCase()
  return (
    rec.tool_name.toLowerCase().includes(q) ||
    rec.risk_reason.toLowerCase().includes(q) ||
    rec.task_id.toLowerCase().includes(q) ||
    taskName.includes(q) ||
    (rec.worker || '').toLowerCase().includes(q) ||
    (rec.rule_key || '').toLowerCase().includes(q) ||
    (rec.decision_note || '').toLowerCase().includes(q)
  )
}

function matchesStatus(rec: ApprovalRecord): boolean {
  switch (statusFilter.value) {
    case 'pending':
      return rec.status === 'pending'
    case 'approved':
      return rec.status === 'approved' || rec.status === 'auto_approved'
    case 'rejected':
      return (
        rec.status === 'rejected' ||
        rec.status === 'auto_rejected' ||
        rec.status === 'timeout_rejected'
      )
    case 'custody':
      return isCustodyDecision(rec)
    default:
      return true
  }
}

const filteredApprovals = computed(() =>
  approvals.value.filter((rec) => matchesStatus(rec) && matchesSearch(rec)),
)

const filteredPendingApprovals = computed(() =>
  filteredApprovals.value
    .filter((rec) => rec.status === 'pending')
    .sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime()),
)

const filteredHistoryApprovals = computed(() =>
  filteredApprovals.value
    .filter((rec) => rec.status !== 'pending')
    .sort(
      (a, b) =>
        new Date(b.decided_at || b.created_at).getTime() -
        new Date(a.decided_at || a.created_at).getTime(),
    ),
)

const showPendingSection = computed(
  () =>
    statusFilter.value === 'all' ||
    statusFilter.value === 'pending' ||
    filteredPendingApprovals.value.length > 0,
)

const showHistorySection = computed(() => statusFilter.value !== 'pending')

function toggleExpand(id: string) {
  expandedIds.value = {
    ...expandedIds.value,
    [id]: !expandedIds.value[id],
  }
}

function formatArgs(args: ApprovalRecord['arguments']): string {
  if (!args) return '{}'
  if (typeof args === 'string') {
    try {
      return JSON.stringify(JSON.parse(args), null, 2)
    } catch {
      return args
    }
  }
  try {
    return JSON.stringify(args, null, 2)
  } catch {
    return String(args)
  }
}

function getModeMeta(mode?: InterceptMode | string) {
  if (!mode) return null
  return INTERCEPT_MODE_META[mode as InterceptMode] ?? null
}

async function loadAll(silent = false) {
  if (!silent) {
    loading.value = true
    errorMsg.value = ''
  }
  try {
    const [approvalsRes, tasksRes] = await Promise.allSettled([
      listGlobalApprovals(),
      listTasks(),
    ])

    if (approvalsRes.status === 'fulfilled') {
      approvals.value = approvalsRes.value
      const pendingCount = approvalsRes.value.filter((a) => a.status === 'pending').length
      emit('pendingCountChange', pendingCount)
    } else if (!silent) {
      errorMsg.value =
        approvalsRes.reason instanceof Error
          ? approvalsRes.reason.message
          : '加载全局高危拦截审批记录失败'
    }

    if (tasksRes.status === 'fulfilled') {
      const nextMap: Record<string, Task> = {}
      for (const t of tasksRes.value) {
        nextMap[t.id] = t
      }
      taskMap.value = nextMap
    }
  } finally {
    if (!silent) {
      loading.value = false
    }
  }
}

async function loadConfigData() {
  configLoading.value = true
  configError.value = ''
  try {
    const [cfgRes, poolRes] = await Promise.allSettled([
      getInterceptConfig(),
      listLLMProfiles(),
    ])
    if (cfgRes.status === 'fulfilled') {
      const builtins = cfgRes.value.builtin_rules?.length
        ? cfgRes.value.builtin_rules.map((r) => ({ ...r }))
        : DEFAULT_BUILTIN_RULES.map((r) => ({ ...r }))
      interceptConfig.value = {
        ...cfgRes.value,
        mcp_intercept_enabled: false,
        builtin_rules: builtins,
        sensitive_keywords: [...(cfgRes.value.sensitive_keywords ?? [])],
        custom_rules: (cfgRes.value.custom_rules ?? []).map((r) => ({ ...r })),
        custody_timeout_seconds: cfgRes.value.custody_timeout_seconds ?? 30,
        manual_timeout_seconds: cfgRes.value.manual_timeout_seconds ?? 300,
      }
      savedConfigSnapshot.value = JSON.stringify(interceptConfig.value)
    } else {
      if (!savedConfigSnapshot.value) {
        savedConfigSnapshot.value = JSON.stringify(interceptConfig.value)
      }
      configError.value =
        cfgRes.reason instanceof Error ? cfgRes.reason.message : '加载拦截规则与托管配置失败'
    }
    if (poolRes.status === 'fulfilled') {
      llmProfiles.value = poolRes.value.profiles
      activeProfileId.value = poolRes.value.active_profile_id || ''
    }
  } finally {
    configLoading.value = false
  }
}

async function handleSaveConfig() {
  configSaving.value = true
  configError.value = ''
  configSuccess.value = ''
  try {
    const payload: InterceptConfig = {
      ...interceptConfig.value,
      mcp_intercept_enabled: false,
      burst_repeat_threshold: Math.max(
        2,
        Math.min(1000, Number(interceptConfig.value.burst_repeat_threshold) || 5),
      ),
      custody_timeout_seconds: Math.max(
        5,
        Math.min(300, Number(interceptConfig.value.custody_timeout_seconds) || 30),
      ),
      manual_timeout_seconds: Math.max(
        10,
        Math.min(3600, Number(interceptConfig.value.manual_timeout_seconds) || 300),
      ),
    }
    const saved = await updateInterceptConfig(payload)
    interceptConfig.value = {
      ...saved,
      mcp_intercept_enabled: false,
      builtin_rules: saved.builtin_rules?.length
        ? saved.builtin_rules.map((r) => ({ ...r }))
        : DEFAULT_BUILTIN_RULES.map((r) => ({ ...r })),
      sensitive_keywords: [...(saved.sensitive_keywords ?? [])],
      custom_rules: (saved.custom_rules ?? []).map((r) => ({ ...r })),
      custody_timeout_seconds: saved.custody_timeout_seconds ?? 30,
      manual_timeout_seconds: saved.manual_timeout_seconds ?? 300,
    }
    savedConfigSnapshot.value = JSON.stringify(interceptConfig.value)
    configSuccess.value = '高危拦截规则与 LLM 托管超时配置已保存并立即生效'
  } catch (err) {
    configError.value = err instanceof Error ? err.message : '保存配置失败'
  } finally {
    configSaving.value = false
  }
}

function addKeyword() {
  const kw = newKeyword.value.trim().toLowerCase()
  if (!kw) return
  if (!interceptConfig.value.sensitive_keywords.includes(kw)) {
    interceptConfig.value.sensitive_keywords = [...interceptConfig.value.sensitive_keywords, kw]
  }
  newKeyword.value = ''
}

function removeKeyword(kw: string) {
  interceptConfig.value.sensitive_keywords = interceptConfig.value.sensitive_keywords.filter(
    (item) => item !== kw,
  )
}

function addCustomRule() {
  const name = newRule.value.name.trim()
  const toolPattern = newRule.value.tool_pattern.trim() || '*'
  const argPattern = newRule.value.arg_pattern.trim()
  const riskReason = newRule.value.risk_reason.trim()
  if (!name) {
    configError.value = '请填写自定义规则名称'
    return
  }
  configError.value = ''
  const rule: CustomInterceptRule = {
    id: `rule_${Date.now().toString(36)}`,
    name,
    tool_pattern: toolPattern,
    arg_pattern: argPattern,
    risk_reason: riskReason || `命中自定义高危拦截规则「${name}」`,
    enabled: newRule.value.enabled,
  }
  interceptConfig.value.custom_rules = [...interceptConfig.value.custom_rules, rule]
  newRule.value = {
    name: '',
    tool_pattern: 'http_probe',
    arg_pattern: '',
    risk_reason: '',
    enabled: true,
  }
  showNewRuleForm.value = false
}

function toggleCustomRule(id: string) {
  interceptConfig.value.custom_rules = interceptConfig.value.custom_rules.map((r) =>
    r.id === id ? { ...r, enabled: !r.enabled } : r,
  )
}

function removeCustomRule(id: string) {
  interceptConfig.value.custom_rules = interceptConfig.value.custom_rules.filter((r) => r.id !== id)
}

function restoreDefaultPrompt() {
  interceptConfig.value.custody_system_prompt = DEFAULT_CUSTODY_PROMPT
}

async function handleDecide(rec: ApprovalRecord, decision: ApprovalDecision) {
  decidingId.value = rec.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const note = (decisionNotes.value[rec.id] || '').trim() || undefined
    await decideApproval(rec.id, decision, note)
    const labelMap: Record<ApprovalDecision, string> = {
      approve: '单次放行',
      approve_similar: '放行同类规则',
      reject: '拒绝执行',
    }
    feedbackMsg.value = `已对任务「${getTaskDisplayName(rec.task_id)}」的工具「${rec.tool_name}」执行：${labelMap[decision]}`
    await loadAll(true)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '提交审批决策失败'
  } finally {
    decidingId.value = null
  }
}

function resetFilters() {
  statusFilter.value = 'all'
  searchQuery.value = ''
}

function switchTab(tab: MainTab) {
  activeTab.value = tab
  if (tab === 'config') {
    configSuccess.value = ''
    loadConfigData()
  }
}

onMounted(() => {
  loadAll()
  loadConfigData()
  pollTimer = setInterval(() => {
    loadAll(true)
  }, 8000)
  countdownTimer = setInterval(() => {
    if (kpiStats.value.pending > 0) {
      nowMs.value = Date.now()
    }
  }, 1000)
})

onBeforeUnmount(() => {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  if (countdownTimer) {
    clearInterval(countdownTimer)
    countdownTimer = null
  }
})

defineExpose({ refresh: loadAll })
</script>

<template>
  <div class="space-y-6">
    <!-- 顶部标题栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <div class="flex items-center gap-2.5">
          <h1 class="text-xl font-semibold text-slate-100">高危拦截审批中心</h1>
          <Badge
            :variant="kpiStats.pending > 0 ? 'coral' : 'emerald'"
            :class="kpiStats.pending > 0 ? 'font-mono-code text-[11px] animate-pulse' : 'font-mono-code text-[11px]'"
          >
            {{ kpiStats.pending > 0 ? `${kpiStats.pending} 项待审批` : '全部已处理' }}
          </Badge>
          <Badge
            :variant="INTERCEPT_MODE_META[interceptConfig.default_mode]?.badge ?? 'slate'"
            class="text-[11px]"
          >
            默认模式：{{ INTERCEPT_MODE_META[interceptConfig.default_mode]?.shortLabel ?? interceptConfig.default_mode }}
          </Badge>
        </div>
        <p class="mt-0.5 text-xs text-slate-400">
          全局汇聚高危工具调用拦截队列、人工放行决策、拦截规则策略以及 Agent 高危托管审查配置
        </p>
      </div>
      <div class="flex items-center gap-2">
        <Button
          v-if="activeTab === 'queue'"
          variant="outline"
          size="sm"
          :disabled="loading"
          @click="loadAll(false)"
        >
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>一键刷新</span>
        </Button>
        <Button
          v-else
          variant="outline"
          size="sm"
          :disabled="configLoading"
          @click="loadConfigData()"
        >
          <RefreshCw class="h-3.5 w-3.5" :class="configLoading && 'animate-spin'" />
          <span>重新加载配置</span>
        </Button>
      </div>
    </div>

    <!-- 顶部双页签切换 -->
    <div class="flex flex-wrap items-center gap-2 border-b border-[#1E293B] pb-3">
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-xl border px-3.5 py-2 text-xs font-semibold transition-all cursor-pointer"
        :class="
          activeTab === 'queue'
            ? 'border-cyan-500/60 bg-cyan-500/15 text-cyan-200 shadow-[0_0_16px_rgba(6,182,212,0.12)]'
            : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:border-slate-600 hover:text-slate-200'
        "
        @click="switchTab('queue')"
      >
        <ShieldAlert class="h-3.5 w-3.5" />
        <span>审批队列与记录</span>
        <span
          v-if="kpiStats.pending > 0"
          class="rounded-full bg-red-500/25 px-1.5 py-0.5 font-mono-code text-[10px] font-bold text-red-300"
        >
          {{ kpiStats.pending }}
        </span>
      </button>

      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-xl border px-3.5 py-2 text-xs font-semibold transition-all cursor-pointer"
        :class="
          activeTab === 'config'
            ? 'border-purple-500/60 bg-purple-500/15 text-purple-200 shadow-[0_0_16px_rgba(168,85,247,0.12)]'
            : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:border-slate-600 hover:text-slate-200'
        "
        @click="switchTab('config')"
      >
        <Settings2 class="h-3.5 w-3.5" />
        <span>拦截规则与 LLM 托管配置</span>
        <Badge
          v-if="interceptConfig.custom_rules.length > 0"
          variant="purple"
          class="font-mono-code text-[10px]"
        >
          {{ interceptConfig.custom_rules.filter((r) => r.enabled).length }} 条自定义
        </Badge>
      </button>
    </div>

    <!-- ==================== TAB 1：审批队列与记录 ==================== -->
    <template v-if="activeTab === 'queue'">
      <div
        v-if="errorMsg"
        class="rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-3 text-xs text-red-300"
      >
        {{ errorMsg }}
      </div>
      <div
        v-if="feedbackMsg"
        class="rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-3 text-xs text-emerald-300"
      >
        {{ feedbackMsg }}
      </div>

      <!-- KPI 摘要指标条 -->
      <div class="grid grid-cols-2 gap-3.5 lg:grid-cols-4">
        <Card
          class="cursor-pointer transition-colors"
          :class="
            kpiStats.pending > 0
              ? 'border-red-500/45 bg-red-500/[0.06] hover:border-red-400/70'
              : 'hover:border-slate-600'
          "
          @click="statusFilter = 'pending'"
        >
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium text-slate-400">待人工审批数</span>
            <ShieldAlert
              class="h-4 w-4"
              :class="kpiStats.pending > 0 ? 'text-red-400 animate-pulse' : 'text-slate-500'"
            />
          </div>
          <div
            class="mt-2 font-mono-code text-2xl font-bold"
            :class="kpiStats.pending > 0 ? 'text-red-300' : 'text-slate-200'"
          >
            {{ kpiStats.pending }}
          </div>
          <div class="mt-1 text-[11px] text-slate-500">
            {{ kpiStats.pending > 0 ? 'Worker 挂起等待确认，点击立即筛出' : '当前无挂起阻塞调用' }}
          </div>
        </Card>

        <Card
          class="cursor-pointer transition-colors hover:border-emerald-500/40"
          @click="statusFilter = 'approved'"
        >
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium text-slate-400">人工已放行</span>
            <UserCheck class="h-4 w-4 text-emerald-400" />
          </div>
          <div class="mt-2 font-mono-code text-2xl font-bold text-emerald-300">
            {{ kpiStats.humanApproved }}
          </div>
          <div class="mt-1 text-[11px] text-slate-500">含单次放行与同类规则自动放行</div>
        </Card>

        <Card
          class="cursor-pointer transition-colors hover:border-purple-500/40"
          @click="statusFilter = 'custody'"
        >
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium text-slate-400">Agent 托管自动放行</span>
            <Bot class="h-4 w-4 text-purple-400" />
          </div>
          <div class="mt-2 font-mono-code text-2xl font-bold text-purple-300">
            {{ kpiStats.custodyApproved }}
          </div>
          <div class="mt-1 text-[11px] text-slate-500">风控托管 Agent 依据红线约束自动研判</div>
        </Card>

        <Card
          class="cursor-pointer transition-colors hover:border-amber-500/40"
          @click="statusFilter = 'rejected'"
        >
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium text-slate-400">已拦截拒绝</span>
            <ShieldOff class="h-4 w-4 text-amber-400" />
          </div>
          <div class="mt-2 font-mono-code text-2xl font-bold text-amber-300">
            {{ kpiStats.rejectedTotal }}
          </div>
          <div class="mt-1 text-[11px] text-slate-500">
            人工拒绝 {{ kpiStats.humanRejected }} · 托管拦截 {{ kpiStats.custodyRejected }} · 超时拒绝 {{ kpiStats.timeoutRejected }}
          </div>
        </Card>
      </div>

      <!-- 筛选与搜索栏 -->
      <Card class="flex flex-col gap-3 py-3.5 lg:flex-row lg:items-center lg:justify-between">
        <div class="flex flex-wrap items-center gap-1.5">
          <span class="mr-1 inline-flex items-center gap-1 text-[11px] text-slate-500">
            <Filter class="h-3.5 w-3.5" />
            <span>状态筛选</span>
          </span>
          <button
            v-for="opt in filterOptions"
            :key="opt.id"
            type="button"
            class="inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer"
            :class="
              statusFilter === opt.id
                ? opt.id === 'pending'
                  ? 'border-red-500/55 bg-red-500/15 text-red-200'
                  : opt.id === 'custody'
                    ? 'border-purple-500/55 bg-purple-500/15 text-purple-200'
                    : 'border-cyan-500/55 bg-cyan-500/15 text-cyan-200'
                : 'border-[#1E293B] bg-[#020617] text-slate-400 hover:border-slate-600 hover:text-slate-200'
            "
            @click="statusFilter = opt.id"
          >
            <span>{{ opt.label }}</span>
            <span class="rounded bg-[#0F172A] px-1.5 py-0.2 font-mono-code text-[10px] opacity-85">
              {{ opt.count }}
            </span>
          </button>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <div class="relative min-w-[240px] flex-1 sm:w-72 sm:flex-none">
            <Search class="pointer-events-none absolute top-1/2 left-3 h-3.5 w-3.5 -translate-y-1/2 text-slate-500" />
            <Input
              v-model="searchQuery"
              placeholder="搜索工具名 / 风险原因 / 任务名 / Worker..."
              class="h-8 pl-8 pr-8 text-xs"
            />
            <button
              v-if="searchQuery"
              type="button"
              class="absolute top-1/2 right-2.5 -translate-y-1/2 text-slate-500 hover:text-slate-200 cursor-pointer"
              @click="searchQuery = ''"
            >
              <X class="h-3.5 w-3.5" />
            </button>
          </div>

          <Button
            v-if="statusFilter !== 'all' || searchQuery"
            variant="ghost"
            size="sm"
            class="h-8 px-2.5 text-xs text-slate-400"
            @click="resetFilters"
          >
            重置筛选
          </Button>

          <Button variant="outline" size="sm" class="h-8" :disabled="loading" @click="loadAll(false)">
            <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
            <span>刷新</span>
          </Button>
        </div>
      </Card>

      <!-- 待审批高亮队列 -->
      <Card v-if="showPendingSection" class="space-y-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <span
              class="h-2 w-2 rounded-full"
              :class="filteredPendingApprovals.length ? 'bg-red-400 animate-pulse' : 'bg-emerald-400'"
            />
            <h2 class="text-sm font-semibold text-slate-100">待人工审批的高危调用</h2>
            <Badge
              :variant="filteredPendingApprovals.length ? 'coral' : 'emerald'"
              class="font-mono-code text-[10px]"
            >
              {{ filteredPendingApprovals.length }} 项待审
            </Badge>
          </div>
          <span class="text-[11px] text-slate-400">
            放行或拒绝后，对应任务中挂起的 Worker 将立即恢复执行
          </span>
        </div>

        <div v-if="!filteredPendingApprovals.length" class="py-10 text-center">
          <ShieldCheck class="mx-auto mb-2.5 h-8 w-8 text-emerald-500/60" />
          <div class="text-xs font-medium text-slate-300">
            {{ searchQuery ? '当前搜索条件下无待审批记录' : '当前全局无挂起待审批的高危工具调用' }}
          </div>
          <p class="mt-1 text-[11px] text-slate-500">
            当任务开启「人工审批」或「Agent 托管」模式并命中内置风险规则库（破坏性写操作、危险命令、敏感凭据、高频压测、敏感路径）或自定义规则时，待审卡片将自动置顶展示。
          </p>
        </div>

        <div v-else class="space-y-3">
          <div
            v-for="item in filteredPendingApprovals"
            :key="item.id"
            class="space-y-3 rounded-xl border border-red-500/45 bg-red-500/[0.07] p-4 shadow-[0_0_24px_rgba(239,68,68,0.08)]"
          >
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2">
                <Badge variant="coral" class="animate-pulse text-[10px]">待人工审批</Badge>
                <Badge
                  v-if="item.expires_at"
                  :variant="(getRemainingSeconds(item.expires_at) ?? 999) <= 30 ? 'coral' : 'amber'"
                  :class="
                    (getRemainingSeconds(item.expires_at) ?? 999) <= 30
                      ? 'font-mono-code text-[10px] animate-pulse'
                      : 'font-mono-code text-[10px]'
                  "
                >
                  <Clock class="h-3 w-3" />
                  <span>{{ formatCountdown(item.expires_at) }}</span>
                </Badge>
                <span
                  class="rounded border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 font-mono-code text-xs font-semibold text-amber-200"
                >
                  {{ item.tool_name }}
                </span>
                <button
                  type="button"
                  class="inline-flex items-center gap-1 rounded-md border border-cyan-500/35 bg-cyan-500/10 px-2 py-0.5 text-[11px] font-medium text-cyan-300 transition-colors hover:bg-cyan-500/20 cursor-pointer"
                  :title="`跳转至任务「${getTaskDisplayName(item.task_id)}」的拦截审批页签`"
                  @click="emit('openTask', item.task_id)"
                >
                  <span class="max-w-[200px] truncate">任务：{{ getTaskDisplayName(item.task_id) }}</span>
                  <ExternalLink class="h-3 w-3 shrink-0" />
                </button>
                <Badge v-if="item.worker" variant="cyan" class="font-mono-code text-[10px]">
                  {{ item.worker }}
                </Badge>
                <Badge v-if="item.rule_key" variant="slate" class="font-mono-code text-[10px]">
                  规则：{{ item.rule_key }}
                </Badge>
              </div>
              <span class="font-mono-code text-[11px] text-slate-400">
                <Clock class="mr-1 inline h-3 w-3" />
                {{ formatTime(item.created_at) }}
              </span>
            </div>

            <div class="rounded-lg border border-red-500/25 bg-[#020617]/85 px-3 py-2 text-xs text-red-200">
              <span class="font-semibold text-red-300">风险触发原因：</span>
              <span>{{ item.risk_reason }}</span>
            </div>

            <!-- 可展开 JSON 参数 -->
            <div>
              <button
                type="button"
                class="inline-flex items-center gap-1 text-[11px] font-medium text-cyan-300 hover:underline cursor-pointer"
                @click="toggleExpand(item.id)"
              >
                <ChevronUp v-if="expandedIds[item.id]" class="h-3.5 w-3.5" />
                <ChevronDown v-else class="h-3.5 w-3.5" />
                <span>{{ expandedIds[item.id] ? '收起调用参数 JSON' : '展开查看调用参数 JSON' }}</span>
              </button>
              <pre
                v-if="expandedIds[item.id]"
                class="mt-2 max-h-60 overflow-auto rounded-lg border border-[#1E293B] bg-[#020617] p-3 font-mono-code text-[11px] leading-relaxed text-slate-200"
              >{{ formatArgs(item.arguments) }}</pre>
            </div>

            <!-- 备注 + 3 个审批操作按钮 -->
            <div
              class="flex flex-col gap-2 border-t border-red-500/20 pt-3 sm:flex-row sm:items-center sm:justify-between"
            >
              <Input
                :model-value="decisionNotes[item.id] || ''"
                placeholder="可选：填写审批备注（如：已确认目标为测试环境）"
                class="sm:max-w-sm"
                @update:model-value="(v) => (decisionNotes = { ...decisionNotes, [item.id]: v })"
              />
              <div class="flex flex-wrap items-center gap-2">
                <Button
                  variant="emerald"
                  size="sm"
                  :disabled="decidingId === item.id"
                  @click="handleDecide(item, 'approve')"
                >
                  <Check class="h-3.5 w-3.5" />
                  <span>单次放行</span>
                </Button>
                <Button
                  variant="cyan"
                  size="sm"
                  :disabled="decidingId === item.id"
                  @click="handleDecide(item, 'approve_similar')"
                >
                  <CheckCheck class="h-3.5 w-3.5" />
                  <span>放行同类</span>
                </Button>
                <Button
                  variant="destructive"
                  size="sm"
                  :disabled="decidingId === item.id"
                  @click="handleDecide(item, 'reject')"
                >
                  <X class="h-3.5 w-3.5" />
                  <span>拒绝</span>
                </Button>
              </div>
            </div>
          </div>
        </div>
      </Card>

      <!-- 全量拦截与托管审计历史 -->
      <Card v-if="showHistorySection" class="space-y-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <h2 class="text-sm font-semibold text-slate-100">全局拦截与托管审计历史</h2>
            <Badge variant="slate" class="font-mono-code text-[10px]">
              共 {{ filteredHistoryApprovals.length }} 条记录
            </Badge>
          </div>
          <div class="flex items-center gap-2 text-[11px] text-slate-400">
            <span class="inline-flex items-center gap-1 text-amber-300">
              <UserCheck class="h-3 w-3" />
              人工审批
            </span>
            <span>·</span>
            <span class="inline-flex items-center gap-1 text-purple-300">
              <Bot class="h-3 w-3" />
              Agent 高危托管
            </span>
          </div>
        </div>

        <div v-if="!filteredHistoryApprovals.length" class="py-10 text-center text-xs text-slate-500">
          {{
            statusFilter !== 'all' || searchQuery
              ? '当前筛选条件下暂无已决定的审计记录。'
              : '暂无已决定的高危拦截审计记录。'
          }}
        </div>

        <div v-else class="space-y-2.5">
          <div
            v-for="item in filteredHistoryApprovals"
            :key="item.id"
            class="space-y-2 rounded-xl border bg-[#020617]/80 p-3.5 transition-colors"
            :class="
              isCustodyDecision(item)
                ? 'border-purple-500/25 hover:border-purple-500/45'
                : 'border-[#1E293B] hover:border-slate-600'
            "
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-1.5">
                <Badge :variant="APPROVAL_STATUS_META[item.status]?.badge ?? 'slate'" class="text-[10px]">
                  {{ APPROVAL_STATUS_META[item.status]?.label ?? item.status }}
                </Badge>
                <Badge
                  :variant="
                    isTimeoutDecision(item) ? 'coral' : isCustodyDecision(item) ? 'purple' : 'amber'
                  "
                  class="text-[10px]"
                >
                  <Clock v-if="isTimeoutDecision(item)" class="h-3 w-3" />
                  <Bot v-else-if="isCustodyDecision(item)" class="h-3 w-3" />
                  <UserCheck v-else class="h-3 w-3" />
                  <span>
                    {{
                      isTimeoutDecision(item)
                        ? '超时自动拒绝'
                        : isCustodyDecision(item)
                          ? 'Agent 高危托管'
                          : '人工审批'
                    }}
                  </span>
                </Badge>
                <span
                  class="rounded border border-[#334155] bg-[#0F172A] px-2 py-0.5 font-mono-code text-[11px] text-cyan-300"
                >
                  {{ item.tool_name }}
                </span>
                <button
                  type="button"
                  class="inline-flex items-center gap-1 rounded border border-[#1E293B] bg-[#0F172A]/80 px-2 py-0.5 text-[11px] text-slate-300 transition-colors hover:border-cyan-500/40 hover:text-cyan-300 cursor-pointer"
                  :title="`跳转至任务「${getTaskDisplayName(item.task_id)}」的拦截审批页签`"
                  @click="emit('openTask', item.task_id)"
                >
                  <span class="max-w-[180px] truncate">{{ getTaskDisplayName(item.task_id) }}</span>
                  <ExternalLink class="h-3 w-3 shrink-0" />
                </button>
                <Badge v-if="item.worker" variant="outline" class="font-mono-code text-[10px]">
                  {{ item.worker }}
                </Badge>
                <Badge
                  v-if="getModeMeta(item.mode)"
                  :variant="getModeMeta(item.mode)?.badge ?? 'slate'"
                  class="text-[10px]"
                >
                  模式：{{ getModeMeta(item.mode)?.shortLabel }}
                </Badge>
              </div>
              <div class="flex items-center gap-2 font-mono-code text-[11px] text-slate-500">
                <span v-if="item.decision_by && !isCustodyDecision(item) && !isTimeoutDecision(item)" class="text-slate-400">
                  决策人：{{ item.decision_by }}
                </span>
                <span>
                  <Clock class="mr-1 inline h-3 w-3" />
                  {{ formatTime(item.decided_at || item.created_at) }}
                </span>
              </div>
            </div>

            <div class="text-xs text-slate-300">
              <span class="text-slate-500">触发原因：</span>{{ item.risk_reason }}
            </div>

            <div
              v-if="item.decision_note"
              class="rounded-lg border px-3 py-2 text-xs"
              :class="
                isTimeoutDecision(item)
                  ? 'border-red-500/25 bg-red-500/[0.06] text-red-100'
                  : isCustodyDecision(item)
                    ? 'border-purple-500/25 bg-purple-500/[0.07] text-purple-100'
                    : 'border-[#1E293B] bg-[#0F172A]/70 text-slate-200'
              "
            >
              <span
                class="font-medium"
                :class="
                  isTimeoutDecision(item)
                    ? 'text-red-300'
                    : isCustodyDecision(item)
                      ? 'text-purple-300'
                      : 'text-slate-400'
                "
              >
                {{
                  isTimeoutDecision(item)
                    ? '超时自动拒绝说明：'
                    : isCustodyDecision(item)
                      ? 'Agent 托管研判理由：'
                      : '人工审批备注：'
                }}
              </span>
              <span>{{ item.decision_note }}</span>
            </div>

            <div>
              <button
                type="button"
                class="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-cyan-300 cursor-pointer"
                @click="toggleExpand(item.id)"
              >
                <ChevronUp v-if="expandedIds[item.id]" class="h-3 w-3" />
                <ChevronDown v-else class="h-3 w-3" />
                <span>{{ expandedIds[item.id] ? '收起参数 JSON' : '查看调用参数 JSON' }}</span>
              </button>
              <pre
                v-if="expandedIds[item.id]"
                class="mt-1.5 max-h-48 overflow-auto rounded-lg border border-[#1E293B] bg-[#020617] p-2.5 font-mono-code text-[11px] text-slate-300"
              >{{ formatArgs(item.arguments) }}</pre>
            </div>
          </div>
        </div>
      </Card>
    </template>

    <!-- ==================== TAB 2：拦截规则与 LLM 托管配置 ==================== -->
    <template v-else>
      <div
        v-if="configError"
        class="rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-3 text-xs text-red-300"
      >
        {{ configError }}
      </div>
      <div
        v-if="configSuccess"
        class="rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-3 text-xs text-emerald-300"
      >
        {{ configSuccess }}
      </div>

      <!-- 1. 默认拦截模式 -->
      <Card class="space-y-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <ShieldAlert class="h-4 w-4 text-amber-400" />
            <h2 class="text-sm font-semibold text-slate-100">1. 新建任务默认拦截模式</h2>
          </div>
          <span class="text-[11px] text-slate-400">
            新建任务时自动带入此模式，仍可在单个任务中按需覆盖调整
          </span>
        </div>

        <div class="grid grid-cols-1 gap-3 md:grid-cols-3">
          <button
            v-for="opt in DEFAULT_MODE_OPTIONS"
            :key="opt.value"
            type="button"
            class="rounded-xl border p-3.5 text-left transition-all cursor-pointer"
            :class="
              interceptConfig.default_mode === opt.value
                ? opt.value === 'custody'
                  ? 'border-purple-500/70 bg-purple-500/12 text-slate-100 shadow-[0_0_20px_rgba(168,85,247,0.12)]'
                  : opt.value === 'manual'
                    ? 'border-amber-500/70 bg-amber-500/12 text-slate-100 shadow-[0_0_20px_rgba(245,158,11,0.12)]'
                    : 'border-cyan-500/70 bg-cyan-500/12 text-slate-100 shadow-[0_0_20px_rgba(6,182,212,0.12)]'
                : 'border-[#1E293B] bg-[#020617]/75 text-slate-400 hover:border-slate-600 hover:text-slate-200'
            "
            @click="interceptConfig.default_mode = opt.value"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold">{{ opt.title }}</span>
              <span
                class="flex h-4 w-4 shrink-0 items-center justify-center rounded-full border"
                :class="
                  interceptConfig.default_mode === opt.value
                    ? 'border-cyan-400 bg-cyan-500 text-slate-950'
                    : 'border-slate-600 bg-[#0F172A]'
                "
              >
                <Check v-if="interceptConfig.default_mode === opt.value" class="h-2.5 w-2.5 stroke-[3]" />
              </span>
            </div>
            <p class="mt-1.5 text-[11px] leading-relaxed text-slate-400">{{ opt.subtitle }}</p>
          </button>
        </div>
      </Card>

      <!-- 2. 内置风险规则库与自定义拦截规则 -->
      <Card class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <Sliders class="h-4 w-4 text-cyan-400" />
            <h2 class="text-sm font-semibold text-slate-100">2. 内置风险规则库</h2>
          </div>
          <span class="text-[11px] text-slate-400">
            内置工具与外部 MCP 工具统一走本规则库与任务 deny 红线评估（不再盲目拦截全部 MCP 调用）
          </span>
        </div>

        <!-- 2a. 可逐条开关的内置安全规则卡片 -->
        <div class="space-y-2.5">
          <div class="flex items-center justify-between gap-2">
            <span class="text-xs font-semibold text-slate-200">内置安全规则（跨内置工具与 MCP 工具统一生效）</span>
            <Badge variant="cyan" class="font-mono-code text-[10px]">
              {{ interceptConfig.builtin_rules.filter((r) => r.enabled).length }} /
              {{ interceptConfig.builtin_rules.length }} 项启用
            </Badge>
          </div>
          <div class="grid grid-cols-1 gap-3 lg:grid-cols-3">
            <div
              v-for="rule in interceptConfig.builtin_rules"
              :key="rule.id"
              class="flex flex-col justify-between gap-2.5 rounded-xl border p-3.5 transition-colors"
              :class="
                rule.enabled
                  ? 'border-[#1E293B] bg-[#020617]/80'
                  : 'border-[#1E293B]/60 bg-[#020617]/45 opacity-65'
              "
            >
              <div class="space-y-1.5">
                <div class="flex items-start justify-between gap-2">
                  <div class="space-y-1">
                    <div class="text-xs font-semibold text-slate-100">{{ rule.name }}</div>
                    <div class="flex flex-wrap items-center gap-1.5">
                      <Badge :variant="builtinSeverityBadge(rule.severity)" class="text-[10px]">
                        {{ builtinSeverityLabel(rule.severity) }}
                      </Badge>
                      <Badge variant="slate" class="text-[10px]">
                        {{ rule.category }}
                      </Badge>
                    </div>
                  </div>
                  <label class="inline-flex shrink-0 items-center gap-1.5 text-xs text-slate-300 cursor-pointer">
                    <input
                      v-model="rule.enabled"
                      type="checkbox"
                      class="h-4 w-4 accent-cyan-500 cursor-pointer"
                    />
                    <span>{{ rule.enabled ? '已开启' : '已关闭' }}</span>
                  </label>
                </div>
                <p class="text-[11px] leading-relaxed text-slate-400">
                  {{ rule.description }}
                </p>
              </div>
              <div class="font-mono-code text-[10px] text-slate-500">
                ID: {{ rule.id }}
              </div>
            </div>
          </div>
        </div>

        <!-- 2b. 高频并发压测阈值 -->
        <div class="space-y-2.5 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div class="text-xs font-semibold text-slate-100">高频并发压测拦截</div>
              <p class="mt-0.5 text-[11px] text-slate-400">
                当 <code class="font-mono-code text-cyan-300">http_probe</code> 的并发/重复次数达到阈值时触发拦截
              </p>
            </div>
            <label class="inline-flex items-center gap-1.5 text-xs text-slate-300 cursor-pointer">
              <input
                v-model="interceptConfig.burst_repeat_enabled"
                type="checkbox"
                class="h-4 w-4 accent-cyan-500 cursor-pointer"
              />
              <span>{{ interceptConfig.burst_repeat_enabled ? '已开启' : '已关闭' }}</span>
            </label>
          </div>
          <div class="flex flex-wrap items-center gap-2 pt-1">
            <span class="text-[11px] text-slate-400">触发阈值：</span>
            <span class="font-mono-code text-xs text-slate-300">repeat &gt;=</span>
            <Input
              :model-value="String(interceptConfig.burst_repeat_threshold)"
              type="number"
              class="h-8 w-20 text-center font-mono-code text-xs"
              :disabled="!interceptConfig.burst_repeat_enabled"
              @update:model-value="
                (v) => (interceptConfig.burst_repeat_threshold = Math.max(2, Number(v) || 2))
              "
            />
            <span class="text-[11px] text-slate-500">（最小 2 次，默认 5 次）</span>
          </div>
        </div>

        <!-- 2b. 敏感路径 / 关键词标签管理 -->
        <div class="space-y-3 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div class="text-xs font-semibold text-slate-100">敏感路径 / URL 关键词拦截</div>
              <p class="mt-0.5 text-[11px] text-slate-400">
                当 <code class="font-mono-code text-cyan-300">http_probe</code> /
                <code class="font-mono-code text-cyan-300">fetch_page_and_js</code> 目标 URL 包含下列关键词时触发拦截
              </p>
            </div>
            <label class="inline-flex items-center gap-1.5 text-xs text-slate-300 cursor-pointer">
              <input
                v-model="interceptConfig.sensitive_url_enabled"
                type="checkbox"
                class="h-4 w-4 accent-cyan-500 cursor-pointer"
              />
              <span>{{ interceptConfig.sensitive_url_enabled ? '已开启' : '已关闭' }}</span>
            </label>
          </div>

          <div class="flex flex-wrap items-center gap-1.5">
            <span
              v-for="kw in interceptConfig.sensitive_keywords"
              :key="kw"
              class="inline-flex items-center gap-1 rounded-lg border border-amber-500/35 bg-amber-500/10 px-2.5 py-1 font-mono-code text-[11px] text-amber-200"
            >
              <span>{{ kw }}</span>
              <button
                type="button"
                class="text-amber-300/70 transition-colors hover:text-red-300 cursor-pointer"
                :title="`删除关键词 ${kw}`"
                @click="removeKeyword(kw)"
              >
                <X class="h-3 w-3" />
              </button>
            </span>
            <span
              v-if="!interceptConfig.sensitive_keywords.length"
              class="text-[11px] text-slate-500"
            >
              暂无关键词，可在下方输入添加
            </span>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <Input
              v-model="newKeyword"
              placeholder="输入新敏感关键词（如 withdraw / transfer / billing），回车添加"
              class="h-8 max-w-md text-xs"
              :disabled="!interceptConfig.sensitive_url_enabled"
              @keyup.enter="addKeyword"
            />
            <Button
              variant="outline"
              size="sm"
              class="h-8"
              :disabled="!interceptConfig.sensitive_url_enabled || !newKeyword.trim()"
              @click="addKeyword"
            >
              <Plus class="h-3.5 w-3.5" />
              <span>添加关键词</span>
            </Button>
          </div>
        </div>

        <!-- 2c. 自定义拦截规则 -->
        <div class="space-y-3 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div class="flex items-center gap-2">
                <span class="text-xs font-semibold text-slate-100">自定义拦截规则</span>
                <Badge variant="slate" class="font-mono-code text-[10px]">
                  共 {{ interceptConfig.custom_rules.length }} 条
                </Badge>
              </div>
              <p class="mt-0.5 text-[11px] text-slate-400">
                支持按工具通配符（如 <code class="font-mono-code text-cyan-300">http_probe</code> /
                <code class="font-mono-code text-cyan-300">mcp_*</code> /
                <code class="font-mono-code text-cyan-300">*</code>）与参数/URL 子串或正则表达式精准拦截
              </p>
            </div>
            <Button
              variant="outline"
              size="sm"
              class="h-8"
              @click="showNewRuleForm = !showNewRuleForm"
            >
              <Plus class="h-3.5 w-3.5" />
              <span>{{ showNewRuleForm ? '取消新增' : '新增自定义规则' }}</span>
            </Button>
          </div>

          <!-- 新增自定义规则表单 -->
          <div
            v-if="showNewRuleForm"
            class="space-y-3 rounded-xl border border-cyan-500/35 bg-[#0F172A]/85 p-3.5"
          >
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div>
                <label class="mb-1 block text-[11px] font-medium text-slate-300">
                  规则名称 <span class="text-red-400">*</span>
                </label>
                <Input
                  v-model="newRule.name"
                  placeholder="例如：生产计费接口拦截"
                  class="h-8 text-xs"
                />
              </div>
              <div>
                <label class="mb-1 block text-[11px] font-medium text-slate-300">
                  工具匹配模式（支持 * 通配）
                </label>
                <Input
                  v-model="newRule.tool_pattern"
                  placeholder="例如：http_probe / mcp_* / *"
                  class="h-8 font-mono-code text-xs"
                />
              </div>
              <div>
                <label class="mb-1 block text-[11px] font-medium text-slate-300">
                  参数 / URL 匹配（子串或正则，留空匹配全部）
                </label>
                <Input
                  v-model="newRule.arg_pattern"
                  placeholder="例如：/billing/ 或 (withdraw|refund)/v[12]"
                  class="h-8 font-mono-code text-xs"
                />
              </div>
              <div>
                <label class="mb-1 block text-[11px] font-medium text-slate-300">
                  风险说明（展示在审批卡片与审计日志中）
                </label>
                <Input
                  v-model="newRule.risk_reason"
                  placeholder="例如：涉及资金扣款或计费写入，必须经人工复核"
                  class="h-8 text-xs"
                />
              </div>
            </div>
            <div class="flex items-center justify-end gap-2">
              <Button variant="ghost" size="sm" class="h-8 text-xs" @click="showNewRuleForm = false">
                取消
              </Button>
              <Button variant="cyan" size="sm" class="h-8 text-xs" @click="addCustomRule">
                <Check class="h-3.5 w-3.5" />
                <span>加入规则列表</span>
              </Button>
            </div>
          </div>

          <!-- 规则列表 -->
          <div
            v-if="!interceptConfig.custom_rules.length"
            class="rounded-lg border border-dashed border-[#1E293B] py-6 text-center text-xs text-slate-500"
          >
            暂无自定义拦截规则，点击右上角「新增自定义规则」按业务需求添加。
          </div>

          <div v-else class="space-y-2">
            <div
              v-for="rule in interceptConfig.custom_rules"
              :key="rule.id"
              class="flex flex-wrap items-center justify-between gap-3 rounded-xl border px-3.5 py-2.5 transition-colors"
              :class="
                rule.enabled
                  ? 'border-[#1E293B] bg-[#0F172A]/75'
                  : 'border-[#1E293B]/60 bg-[#020617]/50 opacity-65'
              "
            >
              <div class="min-w-0 flex-1 space-y-1">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="text-xs font-semibold text-slate-100">{{ rule.name }}</span>
                  <Badge variant="cyan" class="font-mono-code text-[10px]">
                    工具：{{ rule.tool_pattern || '*' }}
                  </Badge>
                  <Badge v-if="rule.arg_pattern" variant="amber" class="font-mono-code text-[10px]">
                    匹配：{{ rule.arg_pattern }}
                  </Badge>
                  <Badge :variant="rule.enabled ? 'emerald' : 'slate'" class="text-[10px]">
                    {{ rule.enabled ? '已启用' : '已停用' }}
                  </Badge>
                </div>
                <div class="text-[11px] text-slate-400">{{ rule.risk_reason }}</div>
              </div>
              <div class="flex shrink-0 items-center gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  class="h-7 px-2.5 text-[11px]"
                  @click="toggleCustomRule(rule.id)"
                >
                  {{ rule.enabled ? '停用' : '启用' }}
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-7 w-7 p-0 text-red-400 hover:bg-red-500/10"
                  title="删除规则"
                  @click="removeCustomRule(rule.id)"
                >
                  <Trash2 class="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
          </div>
        </div>
      </Card>

      <!-- 3. LLM 托管审批与超时配置 -->
      <Card class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <Bot class="h-4 w-4 text-purple-400" />
            <h2 class="text-sm font-semibold text-slate-100">3. LLM 托管审批与超时配置</h2>
          </div>
          <span class="text-[11px] text-slate-400">
            双层 Fail-Closed 超时兜底：LLM 托管超时自动转人工，人工审批超时自动拒绝并立即释放 Worker
          </span>
        </div>

        <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <!-- 托管审查专用模型 -->
          <div class="space-y-2 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
            <label class="block text-xs font-semibold text-slate-100">托管审查专用模型</label>
            <select
              v-model="interceptConfig.custody_profile_id"
              class="w-full rounded-lg border border-[#1E293B] bg-[#0F172A] px-3 py-2 text-xs text-slate-100 focus:border-purple-500/70 focus:outline-none"
            >
              <option value="">跟随当前激活模型（{{ activeProfileLabel }}）</option>
              <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                {{ p.name }}（{{ p.model }}）
              </option>
            </select>
            <p class="text-[11px] text-slate-400">
              建议选择推理稳定、响应较快的模型作为安全托管审查官；若专用模型故障，将按故障转移链自动降级。
            </p>
          </div>

          <!-- 超时 / 不确定兜底策略 -->
          <div class="space-y-2 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
            <label class="block text-xs font-semibold text-slate-100">超时 / 不确定兜底策略</label>
            <div class="space-y-2">
              <button
                v-for="opt in CUSTODY_FALLBACK_OPTIONS"
                :key="opt.value"
                type="button"
                class="w-full rounded-lg border px-3 py-2 text-left transition-all cursor-pointer"
                :class="
                  interceptConfig.custody_fallback === opt.value
                    ? 'border-purple-500/65 bg-purple-500/12 text-slate-100'
                    : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:border-slate-600 hover:text-slate-200'
                "
                @click="interceptConfig.custody_fallback = opt.value"
              >
                <div class="flex items-center justify-between gap-2">
                  <span class="text-xs font-semibold">{{ opt.title }}</span>
                  <span
                    class="flex h-4 w-4 shrink-0 items-center justify-center rounded-full border"
                    :class="
                      interceptConfig.custody_fallback === opt.value
                        ? 'border-purple-400 bg-purple-500 text-slate-950'
                        : 'border-slate-600 bg-[#0F172A]'
                    "
                  >
                    <Check
                      v-if="interceptConfig.custody_fallback === opt.value"
                      class="h-2.5 w-2.5 stroke-[3]"
                    />
                  </span>
                </div>
                <p class="mt-0.5 text-[11px] leading-relaxed text-slate-400">{{ opt.desc }}</p>
              </button>
            </div>
          </div>

          <!-- LLM 托管审批超时（秒） -->
          <div class="space-y-2.5 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
            <div class="flex items-center justify-between gap-2">
              <label class="block text-xs font-semibold text-slate-100">LLM 托管审批超时（秒）</label>
              <Badge variant="purple" class="font-mono-code text-[10px]">
                当前 {{ interceptConfig.custody_timeout_seconds }}s
              </Badge>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <Input
                :model-value="String(interceptConfig.custody_timeout_seconds)"
                type="number"
                class="h-8 w-24 text-center font-mono-code text-xs"
                @update:model-value="
                  (v) =>
                    (interceptConfig.custody_timeout_seconds = Math.max(
                      5,
                      Math.min(300, Number(v) || 30),
                    ))
                "
              />
              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  v-for="sec in CUSTODY_TIMEOUT_PRESETS"
                  :key="sec"
                  type="button"
                  class="rounded-md border px-2 py-1 font-mono-code text-[11px] transition-colors cursor-pointer"
                  :class="
                    interceptConfig.custody_timeout_seconds === sec
                      ? 'border-purple-500/65 bg-purple-500/15 text-purple-200'
                      : 'border-[#1E293B] bg-[#0F172A] text-slate-400 hover:border-slate-600 hover:text-slate-200'
                  "
                  @click="interceptConfig.custody_timeout_seconds = sec"
                >
                  {{ sec }}s
                </button>
              </div>
            </div>
            <p class="text-[11px] leading-relaxed text-slate-400">
              默认 30 秒（范围 5–300 秒）。若托管 LLM 在此时间内未返回明确裁决，将立即按上方兜底策略自动转人工审批或直接拒绝。
            </p>
          </div>

          <!-- 人工审批超时（秒） -->
          <div class="space-y-2.5 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
            <div class="flex items-center justify-between gap-2">
              <label class="block text-xs font-semibold text-slate-100">人工审批超时（秒）</label>
              <Badge variant="amber" class="font-mono-code text-[10px]">
                当前 {{ interceptConfig.manual_timeout_seconds }}s
              </Badge>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <Input
                :model-value="String(interceptConfig.manual_timeout_seconds)"
                type="number"
                class="h-8 w-24 text-center font-mono-code text-xs"
                @update:model-value="
                  (v) =>
                    (interceptConfig.manual_timeout_seconds = Math.max(
                      10,
                      Math.min(3600, Number(v) || 300),
                    ))
                "
              />
              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  v-for="sec in MANUAL_TIMEOUT_PRESETS"
                  :key="sec"
                  type="button"
                  class="rounded-md border px-2 py-1 font-mono-code text-[11px] transition-colors cursor-pointer"
                  :class="
                    interceptConfig.manual_timeout_seconds === sec
                      ? 'border-amber-500/65 bg-amber-500/15 text-amber-200'
                      : 'border-[#1E293B] bg-[#0F172A] text-slate-400 hover:border-slate-600 hover:text-slate-200'
                  "
                  @click="interceptConfig.manual_timeout_seconds = sec"
                >
                  {{ sec }}s
                </button>
              </div>
            </div>
            <p class="text-[11px] leading-relaxed text-slate-400">
              默认 300 秒（范围 10–3600 秒）。超时无人处理将按安全默认自动拒绝并立即释放挂起的 Worker，防止任务永久卡死。
            </p>
          </div>
        </div>

        <!-- 托管审查系统提示词 -->
        <div class="space-y-2 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <label class="block text-xs font-semibold text-slate-100">托管审查系统提示词</label>
              <p class="mt-0.5 text-[11px] text-slate-400">
                指导托管审查 LLM 如何权衡授权范围、非破坏性原则与高危红线（留空保存将自动恢复默认提示词）
              </p>
            </div>
            <Button variant="outline" size="sm" class="h-7 text-[11px]" @click="restoreDefaultPrompt">
              <RotateCcw class="h-3 w-3" />
              <span>恢复默认提示词</span>
            </Button>
          </div>
          <textarea
            v-model="interceptConfig.custody_system_prompt"
            rows="4"
            placeholder="输入托管审查系统提示词..."
            class="w-full rounded-lg border border-[#1E293B] bg-[#0F172A] px-3 py-2.5 text-xs leading-relaxed text-slate-100 placeholder:text-slate-500 focus:border-purple-500/70 focus:outline-none focus:ring-2 focus:ring-purple-500/20"
          />
        </div>
      </Card>

      <!-- 底部保存栏：存在未保存更改时自动吸底高亮提示 -->
      <div
        v-if="hasUnsavedChanges"
        class="sticky bottom-4 z-20 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/55 bg-[#0F172A]/95 px-4 py-3 shadow-[0_16px_48px_rgba(2,6,23,0.92)] backdrop-blur-md"
      >
        <div class="flex items-center gap-2 text-xs font-medium text-amber-200">
          <span class="h-2 w-2 shrink-0 animate-pulse rounded-full bg-amber-400" />
          <span>有未保存的拦截配置更改</span>
        </div>
        <div class="flex items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            :disabled="configSaving"
            @click="resetConfigChanges"
          >
            <RotateCcw class="h-3.5 w-3.5" />
            <span>重置</span>
          </Button>
          <Button
            variant="primary"
            size="sm"
            :disabled="configSaving || configLoading"
            @click="handleSaveConfig"
          >
            <Save class="h-3.5 w-3.5" />
            <span>{{ configSaving ? '正在保存...' : '保存配置' }}</span>
          </Button>
        </div>
      </div>

      <div
        v-else
        class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#1E293B] bg-[#0F172A]/75 px-4 py-3"
      >
        <div class="text-xs text-slate-400">
          当前拦截规则与托管审查器配置已与服务端同步；修改任意项后可一键保存生效。
        </div>
        <Button
          variant="outline"
          size="sm"
          :disabled="configSaving || configLoading"
          @click="handleSaveConfig"
        >
          <Save class="h-3.5 w-3.5" />
          <span>{{ configSaving ? '正在保存...' : '保存配置' }}</span>
        </Button>
      </div>
    </template>
  </div>
</template>
