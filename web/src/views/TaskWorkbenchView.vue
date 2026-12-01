<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  ArrowLeft,
  Bot,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Clock,
  Copy,
  Cpu,
  Crosshair,
  Download,
  ExternalLink,
  FileText,
  GitBranch,
  Globe,
  History,
  Info,
  Link2,
  ListTodo,
  MessageCircleQuestion,
  Network,
  Pause,
  Play,
  Radio,
  RefreshCw,
  RotateCcw,
  Search,
  Shield,
  ShieldAlert,
  Sparkles,
  Square,
  Tag,
  Terminal,
  Trash2,
  Wrench,
  X,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Select from '@/components/ui/Select.vue'
import Tabs, { type TabItem } from '@/components/ui/Tabs.vue'
import Table from '@/components/ui/Table.vue'
import StatCard from '@/components/ui/StatCard.vue'
import PaginationBar from '@/components/ui/PaginationBar.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import TaskExplorationGraph from '@/components/TaskExplorationGraph.vue'
import TaskAssetStarGraph from '@/components/TaskAssetStarGraph.vue'
import TrafficReplayDrawer from '@/components/TrafficReplayDrawer.vue'
import TaskSideQuestionDrawer from '@/components/TaskSideQuestionDrawer.vue'
import TaskGoalsConstraintsPanel from '@/components/TaskGoalsConstraintsPanel.vue'
import TaskApprovalsPanel from '@/components/TaskApprovalsPanel.vue'
import TaskAgentsConsole from '@/components/TaskAgentsConsole.vue'
import TaskBrowserViewer from '@/components/TaskBrowserViewer.vue'
import DeleteTaskModal, { type TaskDeleteDonePayload } from '@/components/DeleteTaskModal.vue'
import MarkdownContent from '@/components/ui/MarkdownContent.vue'
import {
  decideApproval,
  downloadTaskReport,
  getAssetGraph,
  getLLMUsage,
  getTask,
  getTaskFindings,
  getTaskGoals,
  getTaskGraph,
  getTaskHistoryContext,
  listCentralFindings,
  listLLMProfiles,
  listTaskApprovals,
  listTaskChat,
  listTrafficPage,
  patchFinding,
  pauseTask,
  resumeTask,
  retestFinding,
  startTask,
  stopTask,
  subscribeTaskEvents,
  updateTaskInterceptMode,
  type ReportFormat,
} from '@/api/client'
import {
  BROADCAST_CATEGORY_META,
  BROADCAST_LEVEL_META,
  INTERCEPT_MODE_META,
  RETEST_STATUS_META,
  SEVERITY_META,
  TASK_STATUS_META,
  TERMINAL_REASON_META,
} from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import { broadcastCategoryToSemanticKind } from '@/lib/themes'
import type {
  ActivityEvent,
  ApprovalRecord,
  AssetEdge,
  AssetNode,
  BroadcastItem,
  BroadcastLevel,
  ChatMessage,
  ConstraintItem,
  Finding,
  GoalItem,
  Intent,
  InterceptMode,
  LLMProfile,
  LLMUsageResponse,
  Task,
  TaskGraphResponse,
  TestTemplate,
  TodoItem,
  TaskHistoryContextResponse,
  TrafficRecord,
} from '@/api/types'

type WorkbenchTab =
  | 'mainagent'
  | 'broadcast'
  | 'goals'
  | 'approvals'
  | 'execution'
  | 'todos'
  | 'graph'
  | 'findings'
  | 'traffic'
  | 'browser'

const props = defineProps<{
  taskId: string
  templates: TestTemplate[]
  initialTab?: WorkbenchTab
}>()

const emit = defineEmits<{
  back: []
  openTarget: [targetKey: string]
  openTask: [taskId: string]
  deleted: [payload: TaskDeleteDonePayload]
}>()

const activeTab = ref<WorkbenchTab>(props.initialTab || 'goals')
const loading = ref(false)
const actionBusy = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')

const task = ref<Task | null>(null)
const todos = ref<TodoItem[]>([])
const intents = ref<Intent[]>([])
const activities = ref<ActivityEvent[]>([])
const broadcasts = ref<BroadcastItem[]>([])
const graphData = ref<TaskGraphResponse>({ nodes: [], edges: [], anchors: [] })
const graphSubView = ref<'causal' | 'assets'>('causal')
const assetGraphNodes = ref<AssetNode[]>([])
const assetGraphEdges = ref<AssetEdge[]>([])
const assetGraphLoading = ref(false)
const selectedTaskAssetId = ref<string | null>(null)
const findings = ref<Finding[]>([])
const priorTargetFingerprints = ref<Set<string>>(new Set())
const triageMenuFindingId = ref<string | null>(null)
const triagingFindingId = ref<string | null>(null)
const taskHistoryContext = ref<TaskHistoryContextResponse | null>(null)
const historyContextExpanded = ref(false)
const trafficRecords = ref<TrafficRecord[]>([])
const trafficTotal = ref(0)
const trafficFilteredTotal = ref(0)

// 两层目标与红线约束、高危拦截审批、MainAgent 主控对话
const goals = ref<GoalItem[]>([])
const constraints = ref<ConstraintItem[]>([])
const llmProfiles = ref<LLMProfile[]>([])
const llmUsage = ref<LLMUsageResponse | null>(null)
const approvals = ref<ApprovalRecord[]>([])
const interceptMode = ref<InterceptMode>('off')
const updatingIntercept = ref(false)
const chatMessages = ref<ChatMessage[]>([])

const sseConnected = ref(false)
const executionSubTab = ref<'tools' | 'planner'>('tools')
const workerFilter = ref('all')
const toolFilter = ref('all')
const toolStatusFilter = ref<'all' | 'ok' | 'error'>('all')
const executionSearch = ref('')
const executionPage = ref(1)
const executionPageSize = ref(25)
const selectedExecution = ref<ActivityEvent | null>(null)
const copiedField = ref<'args' | 'result' | 'think' | null>(null)
const broadcastLevelFilter = ref<'all' | BroadcastLevel>('all')
const broadcastPage = ref(1)
const broadcastPageSize = ref(25)
const selectedBroadcast = ref<BroadcastItem | null>(null)

const retestingId = ref<string | null>(null)

const selectedTraffic = ref<TrafficRecord | null>(null)
const drawerOpen = ref(false)
const sideQuestionOpen = ref(false)
const deleteModalOpen = ref(false)
const trafficSearch = ref('')
const trafficMethodFilter = ref('all')
const trafficPage = ref(1)
const trafficPageSize = ref(25)
let trafficSearchTimer: ReturnType<typeof setTimeout> | null = null

async function loadTaskTrafficPage() {
  try {
    const res = await listTrafficPage({
      taskId: props.taskId,
      page: trafficPage.value,
      pageSize: trafficPageSize.value,
      search: trafficSearch.value,
      method: trafficMethodFilter.value,
    })
    trafficRecords.value = res.records
    trafficFilteredTotal.value = res.total
    if (!trafficSearch.value.trim() && trafficMethodFilter.value === 'all') {
      trafficTotal.value = res.total
    }
  } catch {
    // 保持当前列表
  }
}

const trafficTotalPages = computed(() =>
  Math.max(1, Math.ceil(trafficFilteredTotal.value / trafficPageSize.value)),
)

const paginatedTaskTraffic = computed(() => trafficRecords.value)

watch([trafficMethodFilter, trafficPageSize], () => {
  trafficPage.value = 1
  loadTaskTrafficPage()
})

watch(trafficSearch, () => {
  if (trafficSearchTimer) clearTimeout(trafficSearchTimer)
  trafficSearchTimer = setTimeout(() => {
    trafficPage.value = 1
    loadTaskTrafficPage()
  }, 250)
})

watch(trafficPage, () => {
  loadTaskTrafficPage()
})
const REPORT_FORMAT_OPTIONS: Array<{ id: ReportFormat; label: string; ext: string }> = [
  { id: 'md', label: 'Markdown 报告', ext: '.md' },
]
const selectedReportFormat = ref<ReportFormat>('md')
const downloadingReport = ref(false)
const exportMenuOpen = ref(false)
const exportMenuRef = ref<HTMLElement | null>(null)
const tabsScrollRef = ref<HTMLElement | null>(null)
const tabsCanScrollLeft = ref(false)
const tabsCanScrollRight = ref(false)
let tabsResizeObserver: ResizeObserver | null = null

function updateTabsScrollState() {
  const el = tabsScrollRef.value
  if (!el) return
  tabsCanScrollLeft.value = el.scrollLeft > 2
  tabsCanScrollRight.value = el.scrollLeft + el.clientWidth < el.scrollWidth - 2
}

function scrollTabsBy(delta: number) {
  const el = tabsScrollRef.value
  if (!el) return
  el.scrollBy({ left: delta, behavior: 'smooth' })
}

const nowTs = ref(Date.now())
let clockTimer: ReturnType<typeof setInterval> | null = null
let unsubscribeSSE: (() => void) | null = null

const pendingApprovals = computed(() =>
  approvals.value
    .filter((a) => a.status === 'pending')
    .sort((a, b) => {
      const ae = a.expires_at ? new Date(a.expires_at).getTime() : Number.MAX_SAFE_INTEGER
      const be = b.expires_at ? new Date(b.expires_at).getTime() : Number.MAX_SAFE_INTEGER
      return ae - be
    }),
)

const pendingApprovalsCount = computed(() => pendingApprovals.value.length)
const urgentPendingApproval = computed(() => pendingApprovals.value[0] ?? null)
const quickDecidingApprovalId = ref<string | null>(null)

const urgentPendingRemainingSec = computed<number | null>(() => {
  const exp = urgentPendingApproval.value?.expires_at
  if (!exp) return null
  const expMs = new Date(exp).getTime()
  if (Number.isNaN(expMs)) return null
  return Math.max(0, Math.ceil((expMs - nowTs.value) / 1000))
})

const urgentPendingClock = computed(() => {
  const rem = urgentPendingRemainingSec.value
  if (rem === null) return ''
  if (rem <= 0) return '00:00'
  const mins = Math.floor(rem / 60)
  const secs = rem % 60
  return `${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`
})

const urgentPendingProgressPct = computed<number | null>(() => {
  const rec = urgentPendingApproval.value
  if (!rec?.expires_at || !rec.created_at) return null
  const startMs = new Date(rec.created_at).getTime()
  const expMs = new Date(rec.expires_at).getTime()
  if (Number.isNaN(startMs) || Number.isNaN(expMs) || expMs <= startMs) return null
  return Math.max(0, Math.min(100, ((expMs - nowTs.value) / (expMs - startMs)) * 100))
})

async function handleQuickApprovalDecision(decision: 'approve' | 'reject') {
  const rec = urgentPendingApproval.value
  if (!rec || quickDecidingApprovalId.value) return
  quickDecidingApprovalId.value = rec.id
  errorMsg.value = ''
  try {
    await decideApproval(rec.id, decision)
    feedbackMsg.value = `已快速${decision === 'approve' ? '单次放行' : '拒绝'}「${rec.tool_name}」`
    await refreshApprovals()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '快速提交审批决策失败'
  } finally {
    quickDecidingApprovalId.value = null
  }
}

const todoProgress = computed(() => {
  const total = todos.value.length
  if (!total) return { total: 0, done: 0, inProgress: 0, pending: 0, blocked: 0, percent: 0 }
  const done = todos.value.filter((t) => t.status === 'done').length
  const inProgress = todos.value.filter((t) => t.status === 'in_progress').length
  const blocked = todos.value.filter((t) => t.status === 'blocked').length
  const pending = total - done - inProgress - blocked
  return { total, done, inProgress, pending, blocked, percent: Math.round((done / total) * 100) }
})

// 仅保留高价值里程碑节点播报：目标、意图、人工提示、关键事实/资产、短板发现、高危审批、关键状态
const ALLOWED_BROADCAST_CATEGORIES = new Set([
  'goal',
  'intent',
  'planner',
  'human',
  'fact',
  'asset',
  'finding',
  'approval',
  'intercept',
  'lifecycle',
  'wrapup',
  'llm_failover',
])

const curatedBroadcasts = computed(() =>
  broadcasts.value.filter((b) => !b.category || ALLOWED_BROADCAST_CATEGORIES.has(b.category)),
)

const tabs = computed<TabItem[]>(() => [
  { id: 'goals', label: '任务总览', badge: goals.value.length + constraints.value.length },
  {
    id: 'mainagent',
    label: 'Agent 指挥台',
    badge: chatMessages.value.length,
  },
  { id: 'broadcast', label: '播报板', badge: curatedBroadcasts.value.length },
  { id: 'execution', label: '工具执行', badge: toolExecutionList.value.length },
  {
    id: 'approvals',
    label: '拦截审批',
    badge: pendingApprovalsCount.value > 0 ? pendingApprovalsCount.value : approvals.value.length,
    badgeAlert: pendingApprovalsCount.value > 0,
  },
  { id: 'graph', label: '探索链路', badge: graphData.value.nodes.length },
  { id: 'findings', label: '发现复测', badge: findings.value.length },
  { id: 'traffic', label: '流量录制', badge: trafficTotal.value },
  { id: 'browser', label: '浏览器观察' },
])

const shortTargetUrl = computed(() => {
  const raw = task.value?.target_url || ''
  if (!raw) return ''
  try {
    const u = new URL(raw)
    const path = u.pathname && u.pathname !== '/' ? u.pathname : ''
    return `${u.host}${path}`
  } catch {
    return raw.replace(/^https?:\/\//i, '')
  }
})

const elapsedLabel = computed(() => {
  const t = task.value
  if (!t?.started_at) return `0m/${t?.timeout_minutes ?? 30}m`
  const start = new Date(t.started_at).getTime()
  const end = t.finished_at ? new Date(t.finished_at).getTime() : nowTs.value
  const diffSec = Math.max(0, Math.floor((end - start) / 1000))
  const mins = Math.floor(diffSec / 60)
  const secs = diffSec % 60
  const elapsedStr = mins > 0 ? `${mins}m${secs.toString().padStart(2, '0')}s` : `${secs}s`
  const pausedSuffix = t.status === 'paused' ? '（已暂停）' : ''
  return (t.timeout_minutes ?? 0) > 0
    ? `${elapsedStr}/${t.timeout_minutes}m${pausedSuffix}`
    : `${elapsedStr} · 不限时${pausedSuffix}`
})

const activeWorkers = computed(() => {
  const set = new Set<string>()
  for (const intent of intents.value) {
    if (intent.status === 'running' && intent.worker) {
      set.add(intent.worker)
    }
  }
  for (const todo of todos.value) {
    if (todo.status === 'in_progress' && todo.worker) {
      set.add(todo.worker)
    }
  }
  return Array.from(set)
})

const llmFailoverCount = computed(
  () => broadcasts.value.filter((b) => b.category === 'llm_failover').length,
)

const filteredBroadcasts = computed(() => {
  if (broadcastLevelFilter.value === 'all') return curatedBroadcasts.value
  return curatedBroadcasts.value.filter((b) => b.level === broadcastLevelFilter.value)
})

const broadcastTotalPages = computed(() =>
  Math.max(1, Math.ceil(filteredBroadcasts.value.length / broadcastPageSize.value)),
)

const paginatedBroadcasts = computed(() => {
  const page = Math.min(broadcastPage.value, broadcastTotalPages.value)
  const start = (page - 1) * broadcastPageSize.value
  return filteredBroadcasts.value.slice(start, start + broadcastPageSize.value)
})

const selectedBroadcastIndex = computed(() => {
  if (!selectedBroadcast.value) return -1
  return filteredBroadcasts.value.findIndex((b) => b.id === selectedBroadcast.value?.id)
})

function stepBroadcastDetail(delta: -1 | 1) {
  const idx = selectedBroadcastIndex.value
  if (idx < 0) return
  const next = filteredBroadcasts.value[idx + delta]
  if (next) selectedBroadcast.value = next
}

function getBroadcastCardClass(level: BroadcastLevel, selected: boolean): string {
  if (selected) return 'border-neutral-950 bg-neutral-100'
  switch (level) {
    case 'critical':
      return 'border-red-200 bg-red-50/45 hover:border-red-300'
    case 'success':
      return 'border-emerald-200 bg-emerald-50/45 hover:border-emerald-300'
    case 'warn':
      return 'border-amber-200 bg-amber-50/45 hover:border-amber-300'
    default:
      return 'border-neutral-200 bg-white hover:border-neutral-400'
  }
}

function getBroadcastDotClass(level: BroadcastLevel): string {
  switch (level) {
    case 'critical':
      return 'bg-red-600'
    case 'success':
      return 'bg-emerald-600'
    case 'warn':
      return 'bg-amber-600'
    default:
      return 'bg-neutral-900'
  }
}

watch([broadcastLevelFilter, broadcastPageSize], () => {
  broadcastPage.value = 1
})

const toolExecutionList = computed(() =>
  activities.value.filter((act) => act.type === 'worker_tool_result'),
)

const plannerThinkList = computed(() =>
  activities.value.filter((act) => act.type === 'planner_think'),
)

const availableWorkers = computed(() => {
  const set = new Set<string>()
  for (const act of toolExecutionList.value) {
    const w = act.worker || act.actor
    if (w) set.add(w)
  }
  return Array.from(set)
})

const availableTools = computed(() => {
  const set = new Set<string>()
  for (const act of toolExecutionList.value) {
    const t = getToolName(act)
    if (t) set.add(t)
  }
  return Array.from(set)
})

const filteredToolExecutions = computed(() => {
  const q = executionSearch.value.trim().toLowerCase()
  return toolExecutionList.value.filter((act) => {
    if (workerFilter.value !== 'all') {
      const w = act.worker || act.actor || ''
      if (w !== workerFilter.value) return false
    }
    if (toolFilter.value !== 'all' && getToolName(act) !== toolFilter.value) return false
    if (toolStatusFilter.value === 'ok' && !isToolOk(act)) return false
    if (toolStatusFilter.value === 'error' && isToolOk(act)) return false
    if (q) {
      const hay = `${getToolName(act)} ${act.worker || act.actor || ''} ${getToolArguments(act)} ${getToolResultPreview(act)}`.toLowerCase()
      if (!hay.includes(q)) return false
    }
    return true
  })
})

const filteredPlannerThinks = computed(() => {
  const q = executionSearch.value.trim().toLowerCase()
  return plannerThinkList.value.filter((act) => {
    if (!q) return true
    const hay = `${act.title || ''} ${act.summary || ''} ${act.detail || ''}`.toLowerCase()
    return hay.includes(q)
  })
})

const activeExecutionList = computed(() =>
  executionSubTab.value === 'tools' ? filteredToolExecutions.value : filteredPlannerThinks.value,
)

const executionTotalPages = computed(() =>
  Math.max(1, Math.ceil(activeExecutionList.value.length / executionPageSize.value)),
)

const paginatedExecutions = computed(() => {
  const page = Math.min(executionPage.value, executionTotalPages.value)
  const start = (page - 1) * executionPageSize.value
  return activeExecutionList.value.slice(start, start + executionPageSize.value)
})

watch([executionSubTab, workerFilter, toolFilter, toolStatusFilter, executionSearch, executionPageSize], () => {
  executionPage.value = 1
})

function getToolName(act: ActivityEvent): string {
  return act.tool_name || (typeof act.metadata?.tool === 'string' ? act.metadata.tool : '')
}

function getToolArguments(act: ActivityEvent): string {
  const raw = act.metadata?.arguments
  if (!raw) return ''
  return typeof raw === 'string' ? raw : JSON.stringify(raw, null, 2)
}

function getToolResultPreview(act: ActivityEvent): string {
  const raw = act.metadata?.result_preview
  if (typeof raw === 'string' && raw.trim()) return raw
  return act.summary || act.detail || ''
}

function getToolArgsSummary(act: ActivityEvent): string {
  const raw = getToolArguments(act).trim()
  if (!raw) return '—'
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      const parts: string[] = []
      const priorityKeys = ['method', 'url', 'path', 'command', 'query', 'target_url', 'name', 'title', 'email']
      for (const k of priorityKeys) {
        if (parsed[k] !== undefined && parsed[k] !== '') {
          parts.push(`${k}=${String(parsed[k])}`)
        }
      }
      if (parts.length) {
        const joined = parts.join(' · ')
        return joined.length > 96 ? `${joined.slice(0, 96)}…` : joined
      }
    }
  } catch {
    // 非 JSON 参数直接压缩空白展示
  }
  const compact = raw.replace(/\s+/g, ' ')
  return compact.length > 96 ? `${compact.slice(0, 96)}…` : compact
}

function formatPrettyText(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2)
  } catch {
    return trimmed
  }
}

function getToolDurationMs(act: ActivityEvent): number | null {
  const v = act.metadata?.duration_ms
  return typeof v === 'number' && v >= 0 ? v : null
}

function isToolOk(act: ActivityEvent): boolean {
  if (typeof act.metadata?.ok === 'boolean') return act.metadata.ok
  return true
}

const selectedExecutionIndex = computed(() => {
  if (!selectedExecution.value) return -1
  return activeExecutionList.value.findIndex((item) => item.id === selectedExecution.value?.id)
})

function openExecutionDetail(act: ActivityEvent) {
  selectedExecution.value = act
  copiedField.value = null
}

function stepExecutionDetail(delta: -1 | 1) {
  const idx = selectedExecutionIndex.value
  if (idx < 0) return
  const next = activeExecutionList.value[idx + delta]
  if (next) {
    selectedExecution.value = next
    copiedField.value = null
  }
}

// 发现与复测：筛选、分页、业务风险直白解读、技术成因/复现步骤结构化拆解与右侧详情抽屉
const findingSearch = ref('')
const findingSeverityFilter = ref<'all' | 'critical' | 'high' | 'medium' | 'low'>('all')
const findingPage = ref(1)
const findingPageSize = ref(15)
const selectedFinding = ref<Finding | null>(null)
const showAllEvidence = ref(false)

const findingSeverityCounts = computed(() => {
  const counts = { critical: 0, high: 0, medium: 0, low: 0 }
  for (const f of findings.value) {
    if (f.severity === 'critical') counts.critical++
    else if (f.severity === 'high') counts.high++
    else if (f.severity === 'medium') counts.medium++
    else counts.low++
  }
  return counts
})

function findingNormalizedStatus(f: Finding): string {
  return (f.status || f.retest_status || 'open').toLowerCase()
}

function isFindingInactive(f: Finding): boolean {
  const st = findingNormalizedStatus(f)
  return st === 'duplicate' || st === 'false_positive' || st === 'ignored'
}

const localDuplicateFindingIds = computed(() => {
  const seen = new Set<string>()
  const dupIds = new Set<string>()
  for (const f of findings.value) {
    const fp = (f.fingerprint || '').trim()
    if (!fp) continue
    if (seen.has(fp)) {
      dupIds.add(f.id)
    } else {
      seen.add(fp)
    }
  }
  return dupIds
})

function isSuspectedDuplicateFinding(f: Finding): boolean {
  const st = findingNormalizedStatus(f)
  if (st === 'duplicate') return true
  const fp = (f.fingerprint || '').trim()
  if (fp && priorTargetFingerprints.value.has(fp)) return true
  return localDuplicateFindingIds.value.has(f.id)
}

const suspectedDuplicateCount = computed(
  () => findings.value.filter((f) => isSuspectedDuplicateFinding(f)).length,
)

function findingStatusMeta(f: Finding) {
  const st = findingNormalizedStatus(f) as keyof typeof RETEST_STATUS_META
  return RETEST_STATUS_META[st] || { label: st || '未修复', badge: 'slate' as const }
}

function toggleFindingSeverity(sev: 'critical' | 'high' | 'medium' | 'low') {
  findingSeverityFilter.value = findingSeverityFilter.value === sev ? 'all' : sev
}

interface ParsedFindingDetail {
  technicalCause: string
  reproSteps: Array<{ text: string; trafficIds: string[] }>
}

function extractTrafficIds(text: string): string[] {
  const matches = text.match(/\btr_[a-zA-Z0-9]+\b/g) || []
  return Array.from(new Set(matches))
}

function splitFindingDetail(summary: string): ParsedFindingDetail {
  const raw = (summary || '').trim()
  if (!raw) return { technicalCause: '暂无技术成因描述', reproSteps: [] }

  // 1. 优先识别显式 Markdown 分节（### 技术成因 / ### 复现步骤）
  const reproHeadingMatch = raw.match(/(?:^|\n)#{1,4}\s*(?:复现步骤|复现过程|验证步骤|验证过程|复现与验证)[^\n]*\n([\s\S]*)$/i)
  if (reproHeadingMatch) {
    const causePart = raw
      .slice(0, reproHeadingMatch.index)
      .replace(/(?:^|\n)#{1,4}\s*(?:技术成因|技术风险|原因分析)[^\n]*\n?/i, '')
      .trim()
    const reproBody = reproHeadingMatch[1].trim()
    const lines = reproBody
      .split(/\n+/)
      .map((l) => l.replace(/^\s*(?:[-*•]|\d+[.)、])\s*/, '').trim())
      .filter(Boolean)
    return {
      technicalCause: causePart || raw,
      reproSteps: lines.map((line) => ({ text: line, trafficIds: extractTrafficIds(line) })),
    }
  }

  // 2. 对历史单段长文本进行语义拆分：将「例如 / 实测 / 提交 / → / tr_xxx」类验证过程拆入复现步骤
  const normalized = raw.replace(/\r\n/g, '\n')
  const parts = normalized
    .split(/(?:；|;|\n)+/)
    .map((p) => p.trim())
    .filter(Boolean)

  const causeParts: string[] = []
  const reproSteps: Array<{ text: string; trafficIds: string[] }> = []

  const isReproClause = (s: string) =>
    /(?:例如[：:]|实测|复现|验证[：:]|不提交|提交任意|发送\s*\d+|连续\s*\d+|→|->|\btr_[a-zA-Z0-9]+\b|返回\s*[245]\d{2}|响应[：:])/.test(s)

  for (let idx = 0; idx < parts.length; idx++) {
    const part = parts[idx]
    // 如果首句包含“：”且后半句是具体请求/响应示例（如「...：不提交 ticket → 400」或「...，例如：{...}」）
    if (idx === 0) {
      const exampleSplit = part.match(/^(.{12,}?)[，,。]\s*(例如[：:][\s\S]+)$/)
      if (exampleSplit) {
        causeParts.push(exampleSplit[1].trim())
        const ex = exampleSplit[2].trim()
        reproSteps.push({ text: ex, trafficIds: extractTrafficIds(ex) })
        continue
      }
      const colonSplit = part.match(/^(.{16,}?)[：:]\s*((?:不提交|提交|以\s*(?:GET|POST|PUT)|连续|向\s*\/)[\s\S]+)$/)
      if (colonSplit) {
        causeParts.push(colonSplit[1].trim())
        const step = colonSplit[2].trim()
        reproSteps.push({ text: step, trafficIds: extractTrafficIds(step) })
        continue
      }
      causeParts.push(part)
      continue
    }

    if (isReproClause(part) || reproSteps.length > 0) {
      reproSteps.push({ text: part, trafficIds: extractTrafficIds(part) })
    } else {
      causeParts.push(part)
    }
  }

  return {
    technicalCause: causeParts.join('；') || raw,
    reproSteps,
  }
}

const parsedSelectedFinding = computed<ParsedFindingDetail>(() =>
  splitFindingDetail(selectedFinding.value?.summary || ''),
)

function deriveBusinessRisk(finding: Finding): { headline: string; impact: string } {
  const hay = `${finding.title || ''} ${finding.summary || ''} ${finding.entry_point || ''} ${finding.auth_method || ''}`.toLowerCase()
  const entry = finding.entry_point || '目标业务入口'

  if (/(sms|otp|短信|轰炸|验证码.*重放|验证码.*复用|send.*code|verify.*code)/.test(hay)) {
    return {
      headline: '短信资损与验证码滥用风险',
      impact: `攻击者可利用 ${entry} 高频触发短信/验证码接口或复用验证码，直接造成短信通道费用暴增、正常用户遭受短信轰炸，并可能绕过手机号核验完成批量注册。`,
    }
  }
  if (/(captcha|人机|图形验证码|滑块|无验证码|绕过.*验证|batch|批量.*注册|自动.*注册)/.test(hay)) {
    return {
      headline: '黑产脚本批量恶意注册与薅羊毛风险',
      impact: `黑产无需人工介入即可通过 ${entry} 自动化批量注册虚假账号，直接消耗新人礼遇/营销补贴预算、制造虚假增长数据并污染平台账号生态。`,
    }
  }
  if (/(邮箱别名|临时邮箱|disposable|alias|\+.*邮箱|dot.*trick|一次.*邮箱|mail)/.test(hay)) {
    return {
      headline: '单一身份裂变多小号与补贴套利风险',
      impact: `恶意用户可通过临时邮箱或邮箱别名技巧在 ${entry} 绕过唯一性限制，零成本裂变大量小号用于重复领取新客权益、刷单刷评或规避封禁。`,
    }
  }
  if (/(枚举|enumerat|已注册|存在性|手机号.*探测|用户.*泄露|撞库)/.test(hay)) {
    return {
      headline: '存量用户隐私泄露与撞库摸底风险',
      impact: `外部攻击者可通过 ${entry} 批量探测手机号或邮箱是否已注册，导致平台存量客户名单外泄，并为后续撞库盗号、精准电信诈骗提供目标清单。`,
    }
  }
  if (/(限流|频控|rate.?limit|x-forwarded-for|xff|ip.*伪造|并发|race|竞态|防刷)/.test(hay)) {
    return {
      headline: '服务端频控失效与高并发刷接口风险',
      impact: `攻击者可通过伪造来源头或并发请求绕过 ${entry} 的频率限制，使反爬/防刷机制形同虚设，易引发批量扫号、接口资源耗尽或业务服务抖动。`,
    }
  }
  if (/(越权|未授权|鉴权|token|session|jwt|idor|bypass|绕过.*权限|接管)/.test(hay)) {
    return {
      headline: '身份鉴权失效与账号越权接管风险',
      impact: `攻击者可在 ${entry} 绕过正常身份校验直接调用敏感操作或篡改归属参数，存在用户账号被接管、敏感业务数据被非法读写或篡改的直接风险。`,
    }
  }
  const sevLabel = SEVERITY_META[finding.severity]?.label ?? finding.severity
  return {
    headline: `${sevLabel}级业务风控防线缺口`,
    impact: `黑产或恶意脚本可利用 ${entry} 的防护薄弱点绕过正常业务校验，直接引发批量虚假账号注册、营销资源被薅取或核心业务链路受损。`,
  }
}

const filteredFindings = computed(() => {
  const q = findingSearch.value.trim().toLowerCase()
  return findings.value.filter((f) => {
    if (findingSeverityFilter.value !== 'all' && f.severity !== findingSeverityFilter.value) {
      return false
    }
    if (q) {
      const biz = deriveBusinessRisk(f)
      const hay = `${f.title} ${f.summary} ${f.entry_point} ${f.auth_method} ${biz.headline} ${biz.impact}`.toLowerCase()
      if (!hay.includes(q)) return false
    }
    return true
  })
})

const findingTotalPages = computed(() =>
  Math.max(1, Math.ceil(filteredFindings.value.length / findingPageSize.value)),
)

const paginatedFindings = computed(() => {
  const page = Math.min(findingPage.value, findingTotalPages.value)
  const start = (page - 1) * findingPageSize.value
  return filteredFindings.value.slice(start, start + findingPageSize.value)
})

const selectedFindingIndex = computed(() => {
  if (!selectedFinding.value) return -1
  return filteredFindings.value.findIndex((f) => f.id === selectedFinding.value?.id)
})

function openFindingDetail(finding: Finding) {
  selectedFinding.value = finding
  showAllEvidence.value = false
}

function stepFindingDetail(delta: -1 | 1) {
  const idx = selectedFindingIndex.value
  if (idx < 0) return
  const next = filteredFindings.value[idx + delta]
  if (next) {
    selectedFinding.value = next
    showAllEvidence.value = false
  }
}

watch([findingSearch, findingSeverityFilter, findingPageSize], () => {
  findingPage.value = 1
})

watch(findings, (list) => {
  if (!selectedFinding.value) return
  const updated = list.find((f) => f.id === selectedFinding.value?.id)
  if (updated) {
    selectedFinding.value = updated
  }
})

async function copyExecutionText(field: 'args' | 'result' | 'think', text: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copiedField.value = field
    window.setTimeout(() => {
      if (copiedField.value === field) copiedField.value = null
    }, 1500)
  } catch {
    // 忽略剪贴板权限异常
  }
}

function parseBroadcastFromEvent(event: ActivityEvent): BroadcastItem | null {
  if (event.type !== 'broadcast') return null
  const meta = event.metadata || {}
  const rawLevel = String(meta.level || 'info') as BroadcastLevel
  const level: BroadcastLevel = ['info', 'success', 'warn', 'critical'].includes(rawLevel)
    ? rawLevel
    : 'info'
  return {
    id: String(meta.broadcast_id || event.id),
    task_id: event.task_id || props.taskId,
    level,
    category: String(meta.category || 'lifecycle'),
    title: event.title,
    detail: event.detail || event.summary,
    worker: event.worker || event.actor,
    created_at: event.created_at,
  }
}

async function refreshGoalsAndConstraints() {
  try {
    const res = await getTaskGoals(props.taskId)
    goals.value = res.goals
    constraints.value = res.constraints
  } catch {
    // 忽略局部刷新失败
  }
}

async function refreshApprovals() {
  try {
    const res = await listTaskApprovals(props.taskId)
    approvals.value = res.approvals
    if (res.intercept_mode) {
      interceptMode.value = res.intercept_mode
    }
  } catch {
    // 忽略局部刷新失败
  }
}

async function refreshChat() {
  try {
    chatMessages.value = await listTaskChat(props.taskId)
  } catch {
    // 忽略局部刷新失败
  }
}

async function handleMainAgentUpdated() {
  await Promise.all([refreshChat(), refreshGoalsAndConstraints(), refreshTaskSummary()])
}

async function handleChangeInterceptMode(mode: InterceptMode) {
  if (updatingIntercept.value || interceptMode.value === mode) return
  updatingIntercept.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const res = await updateTaskInterceptMode(props.taskId, mode)
    interceptMode.value = res.intercept_mode || mode
    if (task.value) {
      task.value = { ...task.value, intercept_mode: interceptMode.value }
    }
    feedbackMsg.value = `已切换高危动作拦截模式为「${INTERCEPT_MODE_META[interceptMode.value]?.label ?? interceptMode.value}」`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '切换高危拦截模式失败'
  } finally {
    updatingIntercept.value = false
  }
}

// 本任务作用域资产图（域名 -> URL）派生逻辑
const TASK_URL_KINDS = new Set(['url', 'entry_point', 'endpoint'])

interface TaskAssetDomainItem {
  id: string
  kind: 'domain'
  domain: string
  company: string
  urlCount: number
  testedCount: number
  findingUrlCount: number
}

interface TaskAssetUrlItem {
  id: string
  kind: 'url'
  url: string
  label: string
  method: string
  domain: string
  domainNodeId: string
  company: string
  authMethod: string
  defenses: string[]
  tested: boolean
  linkedFindings: Finding[]
}

function normalizeHost(raw: string): string {
  const trimmed = raw.trim().toLowerCase()
  if (!trimmed) return ''
  try {
    return new URL(/^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`).host.toLowerCase()
  } catch {
    return trimmed.replace(/^https?:\/\//i, '').split('/')[0].toLowerCase()
  }
}

function extractAssetDomain(n: AssetNode): string {
  if (n.kind === 'domain') return n.label.trim()
  const meta = n.metadata || {}
  const direct = (n.domain || String(meta.domain || meta.host || '')).trim()
  if (direct) return direct
  const rawUrl = n.url || (TASK_URL_KINDS.has(n.kind) ? n.label : '')
  if (rawUrl) return normalizeHost(rawUrl)
  return ''
}

function normalizeUrlKey(raw: string): string {
  const trimmed = raw.trim().toLowerCase()
  if (!trimmed) return ''
  try {
    const u = new URL(/^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`)
    return `${u.host}${u.pathname}`.replace(/\/+$/, '')
  } catch {
    return trimmed.replace(/^https?:\/\//i, '').split('?')[0].replace(/\/+$/, '')
  }
}

const taskScopedAssets = computed(() => {
  const nodesList = assetGraphNodes.value
  const edgesList = assetGraphEdges.value
  const nodeById = new Map<string, AssetNode>()
  for (const n of nodesList) {
    nodeById.set(n.id, n)
  }

  // 任务允许的宿主集合（target_url host + allowed_hosts）
  const allowedPatterns: string[] = []
  const targetHost = normalizeHost(task.value?.target_url || '')
  if (targetHost) allowedPatterns.push(targetHost)
  for (const h of task.value?.allowed_hosts || []) {
    const norm = h.trim().toLowerCase()
    if (norm) allowedPatterns.push(norm)
  }

  const matchesTaskHost = (hostRaw: string): boolean => {
    const host = normalizeHost(hostRaw)
    if (!host || !allowedPatterns.length) return false
    return allowedPatterns.some((pattern) => {
      if (pattern.startsWith('*.')) {
        const suffix = pattern.slice(2)
        return host === suffix || host.endsWith(`.${suffix}`)
      }
      const cleanPattern = normalizeHost(pattern)
      return host === cleanPattern || host.endsWith(`.${cleanPattern}`)
    })
  }

  // 探索图锚点资产 ID + finding 节点关联资产 ID
  const anchoredAssetIds = new Set<string>()
  const findingLinkedAssetIds = new Set<string>()
  for (const a of graphData.value.anchors || []) {
    if (a.asset_id) anchoredAssetIds.add(a.asset_id)
  }
  const findingNodeIds = new Set<string>()
  for (const gn of graphData.value.nodes || []) {
    if (gn.asset_id) anchoredAssetIds.add(gn.asset_id)
    if ((gn.kind || '').toLowerCase() === 'finding') {
      findingNodeIds.add(gn.id)
      if (gn.asset_id) findingLinkedAssetIds.add(gn.asset_id)
    }
  }
  for (const a of graphData.value.anchors || []) {
    if (findingNodeIds.has(a.node_id) && a.asset_id) {
      findingLinkedAssetIds.add(a.asset_id)
    }
  }

  // 流量录制中已命中的 URL 集合，用于补充“已测”状态
  const trafficUrlKeys = new Set<string>()
  for (const rec of trafficRecords.value) {
    const k = normalizeUrlKey(rec.url)
    if (k) trafficUrlKeys.add(k)
  }

  // 边索引：domain->url (exposes) 与 url->defense_control (protected_by)
  const urlIdToDomainNode = new Map<string, AssetNode>()
  const urlIdToDefenses = new Map<string, Set<string>>()
  for (const e of edgesList) {
    const src = nodeById.get(e.source)
    const tgt = nodeById.get(e.target)
    if (!src || !tgt) continue
    const rel = (e.relation || e.label || '').toLowerCase()
    if (rel === 'exposes' || (src.kind === 'domain' && TASK_URL_KINDS.has(tgt.kind))) {
      urlIdToDomainNode.set(tgt.id, src)
    } else if (rel === 'protected_by' || tgt.kind === 'defense_control' || src.kind === 'defense_control') {
      const urlNode = TASK_URL_KINDS.has(src.kind) ? src : TASK_URL_KINDS.has(tgt.kind) ? tgt : null
      const defNode = src.kind === 'defense_control' ? src : tgt.kind === 'defense_control' ? tgt : null
      if (urlNode && defNode) {
        let set = urlIdToDefenses.get(urlNode.id)
        if (!set) {
          set = new Set<string>()
          urlIdToDefenses.set(urlNode.id, set)
        }
        set.add((defNode.defense_type || defNode.label).trim())
      }
    }
  }

  // 筛选与本任务相关的 URL 节点
  const matchedUrlNodes: AssetNode[] = []
  const matchedUrlIds = new Set<string>()
  for (const n of nodesList) {
    if (!TASK_URL_KINDS.has(n.kind)) continue
    const dom = urlIdToDomainNode.get(n.id)?.label || extractAssetDomain(n)
    const metaTaskId = String(n.metadata?.task_id || '')
    const isTaskMatch =
      anchoredAssetIds.has(n.id) ||
      n.task_id === props.taskId ||
      metaTaskId === props.taskId ||
      matchesTaskHost(dom)
    if (isTaskMatch) {
      matchedUrlNodes.push(n)
      matchedUrlIds.add(n.id)
    }
  }

  // 构建域名表（显式匹配本任务的 domain 节点 + 被选中 URL 的所属域名）
  const domainMap = new Map<string, TaskAssetDomainItem>()
  const ensureDomain = (domainName: string, explicitNode?: AssetNode): TaskAssetDomainItem => {
    const key = normalizeHost(domainName) || domainName.trim().toLowerCase()
    let item = domainMap.get(key)
    if (!item) {
      item = {
        id: explicitNode?.id || `task-domain:${key}`,
        kind: 'domain',
        domain: explicitNode?.label?.trim() || domainName.trim(),
        company: explicitNode?.company || String(explicitNode?.metadata?.company || '') || task.value?.company || '',
        urlCount: 0,
        testedCount: 0,
        findingUrlCount: 0,
      }
      domainMap.set(key, item)
    }
    return item
  }

  for (const n of nodesList) {
    if (n.kind !== 'domain') continue
    const metaTaskId = String(n.metadata?.task_id || '')
    const isTaskMatch =
      anchoredAssetIds.has(n.id) ||
      n.task_id === props.taskId ||
      metaTaskId === props.taskId ||
      matchesTaskHost(n.label) ||
      matchesTaskHost(extractAssetDomain(n))
    if (isTaskMatch) {
      ensureDomain(n.label || extractAssetDomain(n), n)
    }
  }

  // 构建 URL 列表并关联发现短板 / 已测状态
  const urls: TaskAssetUrlItem[] = matchedUrlNodes.map((n) => {
    const parentDomainNode = urlIdToDomainNode.get(n.id)
    const domainName = parentDomainNode?.label?.trim() || extractAssetDomain(n) || targetHost || '未分类域名'
    const domItem = ensureDomain(domainName, parentDomainNode)

    const urlStr = (n.url || n.label || '').trim()
    const urlKey = normalizeUrlKey(urlStr)
    const linkedFindings = findings.value.filter((f) => {
      if (findingLinkedAssetIds.has(n.id)) return true
      if (!f.entry_point) return false
      const fKey = normalizeUrlKey(f.entry_point)
      return Boolean(fKey && urlKey && (fKey === urlKey || fKey.includes(urlKey) || urlKey.includes(fKey)))
    })
    const hasFinding = findingLinkedAssetIds.has(n.id) || linkedFindings.length > 0
    const tested =
      Boolean(n.tested) ||
      Boolean(n.metadata?.tested) ||
      (Boolean(urlKey) && trafficUrlKeys.has(urlKey)) ||
      hasFinding

    const defenseSet = new Set<string>(urlIdToDefenses.get(n.id) ?? [])
    const directDef = (n.defense_type || String(n.metadata?.control_type || '')).trim()
    if (directDef) defenseSet.add(directDef)
    const obsDefs = n.metadata?.observed_defenses
    if (Array.isArray(obsDefs)) {
      for (const item of obsDefs) {
        if (typeof item === 'string' && item.trim()) {
          defenseSet.add(item.trim())
        }
      }
    }

    domItem.urlCount += 1
    if (tested) domItem.testedCount += 1
    if (hasFinding) domItem.findingUrlCount += 1

    return {
      id: n.id,
      kind: 'url',
      url: urlStr,
      label: n.label,
      method: (n.method || String(n.metadata?.method || '')).trim().toUpperCase(),
      domain: domItem.domain,
      domainNodeId: domItem.id,
      company: n.company || String(n.metadata?.company || '') || domItem.company,
      authMethod: (n.auth_method || String(n.metadata?.auth_method || '')).trim(),
      defenses: Array.from(defenseSet),
      tested,
      linkedFindings,
    }
  })

  const domains = Array.from(domainMap.values()).sort(
    (a, b) => b.findingUrlCount - a.findingUrlCount || b.urlCount - a.urlCount || a.domain.localeCompare(b.domain),
  )

  return { domains, urls }
})

const taskStarUrls = computed(() =>
  taskScopedAssets.value.urls.map((u) => ({
    id: u.id,
    url: u.url,
    label: u.url.replace(/^https?:\/\/[^/]+/i, '') || u.url,
    method: u.method,
    domain: u.domain,
    domainNodeId: u.domainNodeId,
    tested: u.tested,
    findingCount: u.linkedFindings.length,
    defenses: u.defenses,
  })),
)

const selectedTaskAsset = computed<TaskAssetDomainItem | TaskAssetUrlItem | null>(() => {
  if (!selectedTaskAssetId.value) return null
  const dom = taskScopedAssets.value.domains.find((d) => d.id === selectedTaskAssetId.value)
  if (dom) return dom
  return taskScopedAssets.value.urls.find((u) => u.id === selectedTaskAssetId.value) ?? null
})

async function refreshTaskAssetGraph() {
  assetGraphLoading.value = true
  try {
    const res = await getAssetGraph()
    assetGraphNodes.value = res.nodes
    assetGraphEdges.value = res.edges
  } catch {
    // 忽略局部刷新失败
  } finally {
    assetGraphLoading.value = false
  }
}

async function loadAll() {
  loading.value = true
  errorMsg.value = ''
  try {
    const [detail, graph, findingList, traffic, goalsRes, approvalsRes, chatList, globalAssets, poolRes, usageRes, historyCtx] =
      await Promise.all([
        getTask(props.taskId),
        getTaskGraph(props.taskId).catch(() => ({ nodes: [], edges: [], anchors: [] })),
        getTaskFindings(props.taskId).catch(() => []),
        listTrafficPage({
          taskId: props.taskId,
          page: trafficPage.value,
          pageSize: trafficPageSize.value,
          search: trafficSearch.value,
          method: trafficMethodFilter.value,
        }).catch(() => ({ records: [], total: 0, limit: trafficPageSize.value, offset: 0 })),
        getTaskGoals(props.taskId).catch(() => ({ goals: [], constraints: [] })),
        listTaskApprovals(props.taskId).catch(() => ({ approvals: [], intercept_mode: 'off' as InterceptMode })),
        listTaskChat(props.taskId).catch(() => []),
        getAssetGraph().catch(() => ({ nodes: [], edges: [] })),
        listLLMProfiles().catch(() => ({ profiles: [], routing: { default_chain: [], planner_profile_id: '', worker_profile_id: '', retester_profile_id: '' } })),
        getLLMUsage().catch(() => null),
        getTaskHistoryContext(props.taskId).catch(() => null),
      ])
    if (JSON.stringify(detail.task) !== JSON.stringify(task.value)) {
      task.value = detail.task
    }
    todos.value = detail.todos || []
    intents.value = detail.intents || []
    activities.value = detail.activities || []
    broadcasts.value = [...(detail.broadcasts || [])].sort(
      (a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime(),
    )
    graphData.value = graph
    findings.value = findingList.length ? findingList : detail.findings || []
    trafficRecords.value = traffic.records
    trafficFilteredTotal.value = traffic.total
    if (!trafficSearch.value.trim() && trafficMethodFilter.value === 'all') {
      trafficTotal.value = traffic.total
    }
    goals.value = goalsRes.goals
    constraints.value = goalsRes.constraints
    approvals.value = approvalsRes.approvals
    interceptMode.value = (detail.task?.intercept_mode || approvalsRes.intercept_mode || 'off') as InterceptMode
    chatMessages.value = chatList
    assetGraphNodes.value = globalAssets.nodes
    assetGraphEdges.value = globalAssets.edges
    llmProfiles.value = poolRes.profiles || []
    llmUsage.value = usageRes
    taskHistoryContext.value = historyCtx
    const targetDomain = historyCtx?.context?.main_domain || detail.task?.main_domain || ''
    if (targetDomain) {
      const centralRes = await listCentralFindings({ target: targetDomain, limit: 500 }).catch(() => ({
        findings: [],
        total: 0,
      }))
      const fpSet = new Set<string>()
      for (const cf of centralRes.findings) {
        if (!cf.fingerprint) continue
        if (cf.source_task_id !== props.taskId && cf.run_id !== props.taskId) {
          fpSet.add(cf.fingerprint)
        }
      }
      priorTargetFingerprints.value = fpSet
    } else {
      priorTargetFingerprints.value = new Set()
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载任务详情失败'
  } finally {
    loading.value = false
  }
}

// 后台防抖刷新定时器与并发单飞锁，避免高频 SSE 事件触发全量重绘闪屏
let summaryRefreshTimer: ReturnType<typeof setTimeout> | null = null
let graphRefreshTimer: ReturnType<typeof setTimeout> | null = null
let goalsRefreshTimer: ReturnType<typeof setTimeout> | null = null
let approvalsRefreshTimer: ReturnType<typeof setTimeout> | null = null
let chatRefreshTimer: ReturnType<typeof setTimeout> | null = null
let summaryInFlight = false
let graphInFlight = false

function clearDebounceTimers() {
  if (summaryRefreshTimer) {
    clearTimeout(summaryRefreshTimer)
    summaryRefreshTimer = null
  }
  if (graphRefreshTimer) {
    clearTimeout(graphRefreshTimer)
    graphRefreshTimer = null
  }
  if (goalsRefreshTimer) {
    clearTimeout(goalsRefreshTimer)
    goalsRefreshTimer = null
  }
  if (approvalsRefreshTimer) {
    clearTimeout(approvalsRefreshTimer)
    approvalsRefreshTimer = null
  }
  if (chatRefreshTimer) {
    clearTimeout(chatRefreshTimer)
    chatRefreshTimer = null
  }
}

function mergeBroadcasts(current: BroadcastItem[], incoming: BroadcastItem[]): BroadcastItem[] {
  const byId = new Map<string, BroadcastItem>()
  for (const item of current) byId.set(item.id, item)
  for (const item of incoming) byId.set(item.id, item)
  return Array.from(byId.values())
    .sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
    .slice(0, 200)
}

async function refreshTaskSummary() {
  if (summaryInFlight) return
  summaryInFlight = true
  try {
    const [detail, usageRes] = await Promise.all([
      getTask(props.taskId),
      getLLMUsage().catch(() => llmUsage.value),
    ])
    if (JSON.stringify(detail.task) !== JSON.stringify(task.value)) {
      task.value = detail.task
    }
    if (detail.todos) {
      const nextTodos = detail.todos
      if (JSON.stringify(nextTodos) !== JSON.stringify(todos.value)) {
        todos.value = nextTodos
      }
    }
    if (detail.intents) {
      const nextIntents = detail.intents
      if (JSON.stringify(nextIntents) !== JSON.stringify(intents.value)) {
        intents.value = nextIntents
      }
    }
    if (detail.broadcasts?.length) {
      const merged = mergeBroadcasts(broadcasts.value, detail.broadcasts)
      if (merged.length !== broadcasts.value.length || merged[0]?.id !== broadcasts.value[0]?.id) {
        broadcasts.value = merged
      }
    }
    if (usageRes) {
      llmUsage.value = usageRes
    }
  } catch {
    // 忽略后台增量刷新失败
  } finally {
    summaryInFlight = false
  }
}

async function refreshGraphAndFindings() {
  if (graphInFlight) return
  graphInFlight = true
  try {
    const [graph, findingList, traffic, globalAssets] = await Promise.all([
      getTaskGraph(props.taskId).catch(() => graphData.value),
      getTaskFindings(props.taskId).catch(() => findings.value),
      listTrafficPage({
        taskId: props.taskId,
        page: trafficPage.value,
        pageSize: trafficPageSize.value,
        search: trafficSearch.value,
        method: trafficMethodFilter.value,
      }).catch(() => ({
        records: trafficRecords.value,
        total: trafficFilteredTotal.value,
        limit: trafficPageSize.value,
        offset: (trafficPage.value - 1) * trafficPageSize.value,
      })),
      getAssetGraph().catch(() => ({ nodes: assetGraphNodes.value, edges: assetGraphEdges.value })),
    ])
    if (
      graph.nodes.length !== graphData.value.nodes.length ||
      graph.edges.length !== graphData.value.edges.length ||
      graph.anchors.length !== graphData.value.anchors.length
    ) {
      graphData.value = graph
    }
    if (JSON.stringify(findingList) !== JSON.stringify(findings.value)) {
      findings.value = findingList
    }
    if (
      traffic.total !== trafficFilteredTotal.value ||
      traffic.records.length !== trafficRecords.value.length ||
      traffic.records[0]?.id !== trafficRecords.value[0]?.id
    ) {
      trafficRecords.value = traffic.records
      trafficFilteredTotal.value = traffic.total
      if (!trafficSearch.value.trim() && trafficMethodFilter.value === 'all') {
        trafficTotal.value = traffic.total
      }
    }
    if (
      globalAssets.nodes.length !== assetGraphNodes.value.length ||
      globalAssets.edges.length !== assetGraphEdges.value.length
    ) {
      assetGraphNodes.value = globalAssets.nodes
      assetGraphEdges.value = globalAssets.edges
    }
  } finally {
    graphInFlight = false
  }
}

function scheduleRefreshSummary(delayMs = 1000) {
  if (summaryRefreshTimer) return
  summaryRefreshTimer = setTimeout(() => {
    summaryRefreshTimer = null
    refreshTaskSummary()
  }, delayMs)
}

function scheduleRefreshGraphAndFindings(delayMs = 1500) {
  if (graphRefreshTimer) return
  graphRefreshTimer = setTimeout(() => {
    graphRefreshTimer = null
    refreshGraphAndFindings()
  }, delayMs)
}

function scheduleRefreshGoals(delayMs = 800) {
  if (goalsRefreshTimer) return
  goalsRefreshTimer = setTimeout(() => {
    goalsRefreshTimer = null
    refreshGoalsAndConstraints()
  }, delayMs)
}

function scheduleRefreshApprovals(delayMs = 800) {
  if (approvalsRefreshTimer) return
  approvalsRefreshTimer = setTimeout(() => {
    approvalsRefreshTimer = null
    refreshApprovals()
  }, delayMs)
}

function scheduleRefreshChat(delayMs = 500) {
  if (chatRefreshTimer) return
  chatRefreshTimer = setTimeout(() => {
    chatRefreshTimer = null
    refreshChat()
  }, delayMs)
}

function connectSSE() {
  unsubscribeSSE?.()
  sseConnected.value = false
  unsubscribeSSE = subscribeTaskEvents(props.taskId, {
    onOpen: () => {
      sseConnected.value = true
    },
    onError: () => {
      sseConnected.value = false
    },
    onEvent: (event) => {
      sseConnected.value = true
      if (event.type === 'broadcast') {
        const b = parseBroadcastFromEvent(event)
        if (b && !broadcasts.value.some((item) => item.id === b.id)) {
          broadcasts.value = [b, ...broadcasts.value].slice(0, 200)
        }
        if (b?.category === 'wrapup' || b?.category === 'lifecycle') {
          scheduleRefreshSummary(400)
        }
      }
      if (!activities.value.some((a) => a.id === event.id)) {
        activities.value = [event, ...activities.value].slice(0, 500)
      }
      if (event.type === 'todo_updated' || event.type === 'task_status') {
        scheduleRefreshSummary(800)
      }
      if (
        event.type === 'graph_updated' ||
        event.type === 'finding_created' ||
        event.type === 'worker_tool_result'
      ) {
        scheduleRefreshGraphAndFindings(1500)
        scheduleRefreshSummary(1500)
      }
      if (event.type === 'approval_required' || event.type === 'approval_decided') {
        scheduleRefreshApprovals(500)
      }
      if (event.type === 'goal_updated' || event.type === 'constraint_updated') {
        scheduleRefreshGoals(600)
      }
      if (event.type === 'mainagent_chat') {
        scheduleRefreshChat(400)
      }
    },
  })
}

async function handleControl(action: 'start' | 'pause' | 'resume' | 'stop') {
  actionBusy.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    if (action === 'start') task.value = await startTask(props.taskId)
    if (action === 'pause') task.value = await pauseTask(props.taskId)
    if (action === 'resume') task.value = await resumeTask(props.taskId)
    if (action === 'stop') task.value = await stopTask(props.taskId)
    await refreshTaskSummary()
    scheduleRefreshGraphAndFindings(500)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '执行任务控制操作失败'
  } finally {
    actionBusy.value = false
  }
}

async function handleDownloadReport(format: ReportFormat = selectedReportFormat.value) {
  exportMenuOpen.value = false
  if (downloadingReport.value) return
  downloadingReport.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const { filename } = await downloadTaskReport(props.taskId, format)
    feedbackMsg.value = `已开始下载报告：${filename}`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '下载报告失败，请稍后重试'
  } finally {
    downloadingReport.value = false
  }
}

function handleDocumentClick(e: MouseEvent) {
  if (exportMenuOpen.value && exportMenuRef.value && !exportMenuRef.value.contains(e.target as Node)) {
    exportMenuOpen.value = false
  }
  if (triageMenuFindingId.value) {
    const target = e.target as HTMLElement | null
    if (!target?.closest('[data-triage-menu]')) {
      triageMenuFindingId.value = null
    }
  }
}

async function handleTriageFinding(
  finding: Finding,
  status: 'duplicate' | 'false_positive' | 'fixed' | 'open',
) {
  triageMenuFindingId.value = null
  triagingFindingId.value = finding.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  const labelMap: Record<typeof status, string> = {
    duplicate: '重复',
    false_positive: '误报',
    fixed: '已修复',
    open: '未修复 (open)',
  }
  try {
    const res = await patchFinding(finding.id, {
      status,
      reason: `任务工作台人工处置：${labelMap[status]}`,
      task_id: props.taskId,
    })
    findings.value = findings.value.map((item) =>
      item.id === finding.id
        ? {
            ...item,
            status: res.finding.status,
            retest_status: res.finding.status as Finding['retest_status'],
            severity: res.finding.severity,
            retest_note: res.finding.retest_note,
            retested_at: res.finding.retested_at ?? item.retested_at,
          }
        : item,
    )
    const [detailRes, historyCtx] = await Promise.all([
      getTask(props.taskId).catch(() => null),
      getTaskHistoryContext(props.taskId).catch(() => taskHistoryContext.value),
    ])
    if (detailRes?.task) {
      task.value = detailRes.task
    }
    if (historyCtx) {
      taskHistoryContext.value = historyCtx
    }
    feedbackMsg.value = `已将「${finding.title}」标记为${labelMap[status]}`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '处置漏洞状态失败'
  } finally {
    triagingFindingId.value = null
  }
}

async function handleRetest(finding: Finding) {
  retestingId.value = finding.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const res = await retestFinding(finding.id)
    feedbackMsg.value = res.message || `已针对「${finding.title}」发起独立复测`
    await refreshGraphAndFindings()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '发起复测失败'
  } finally {
    retestingId.value = null
  }
}

function openTrafficRecord(rec: TrafficRecord) {
  selectedTraffic.value = rec
  drawerOpen.value = true
}

async function openTrafficById(trafficId: string) {
  const found = trafficRecords.value.find((r) => r.id === trafficId)
  if (found) {
    openTrafficRecord(found)
    return
  }
  try {
    const res = await listTrafficPage({ taskId: props.taskId, search: trafficId, page: 1, pageSize: 5 })
    const remote = res.records.find((r) => r.id === trafficId)
    if (remote) {
      openTrafficRecord(remote)
      return
    }
  } catch {
    // fallback to traffic tab
  }
  activeTab.value = 'traffic'
}

onMounted(() => {
  loadAll()
  connectSSE()
  document.addEventListener('click', handleDocumentClick)
  clockTimer = setInterval(() => {
    const st = task.value?.status
    if (st === 'running' || st === 'wrapping_up' || pendingApprovalsCount.value > 0) {
      nowTs.value = Date.now()
    }
  }, 1000)
  updateTabsScrollState()
  if (typeof ResizeObserver !== 'undefined' && tabsScrollRef.value) {
    tabsResizeObserver = new ResizeObserver(() => updateTabsScrollState())
    tabsResizeObserver.observe(tabsScrollRef.value)
  }
})

watch(
  () => props.taskId,
  () => {
    clearDebounceTimers()
    selectedTaskAssetId.value = null
    selectedExecution.value = null
    if (props.initialTab) {
      activeTab.value = props.initialTab
    }
    loadAll()
    connectSSE()
  },
)

watch(
  () => props.initialTab,
  (next) => {
    if (next) {
      activeTab.value = next
    }
  },
)

onBeforeUnmount(() => {
  clearDebounceTimers()
  unsubscribeSSE?.()
  document.removeEventListener('click', handleDocumentClick)
  if (clockTimer) clearInterval(clockTimer)
  tabsResizeObserver?.disconnect()
  tabsResizeObserver = null
})
</script>

<template>
  <div class="space-y-4">
    <!-- 响应式紧凑顶栏（宽屏单行，窄屏自动折行且不裁切下拉菜单） -->
    <div
      class="flex flex-wrap items-center justify-between gap-x-2 gap-y-2 rounded-xl border border-neutral-200/90 bg-white px-3 py-2 shadow-[0_1px_2px_rgba(9,9,11,0.05)]"
    >
      <!-- 左侧：返回 + 任务名 + 目标 URL 简写 + 状态徽章 + 终止原因 -->
      <div class="flex min-w-0 flex-1 items-center gap-2">
        <Button variant="ghost" size="sm" class="shrink-0 px-2" title="返回任务列表" @click="emit('back')">
          <ArrowLeft class="h-4 w-4" />
          <span class="hidden md:inline">返回</span>
        </Button>

        <span class="h-4 w-px shrink-0 bg-neutral-200" />

        <h1 class="min-w-0 truncate text-sm font-semibold text-neutral-950 xl:max-w-[220px] 2xl:max-w-[280px]" :title="task?.name">
          {{ task?.name || '加载中...' }}
        </h1>

        <span
          v-if="shortTargetUrl"
          class="hidden max-w-[160px] truncate rounded-md border border-neutral-200 bg-neutral-50 px-2 py-0.5 font-mono-code text-xs text-neutral-700 xl:inline-block 2xl:max-w-[220px]"
          :title="task?.target_url"
        >
          {{ shortTargetUrl }}
        </span>

        <Badge
          v-if="task"
          :variant="TASK_STATUS_META[task.status]?.badge ?? 'slate'"
          class="shrink-0 whitespace-nowrap"
        >
          <span
            v-if="task.status === 'running'"
            class="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-400"
          />
          <span
            v-else-if="task.status === 'wrapping_up'"
            class="h-1.5 w-1.5 animate-pulse rounded-full bg-amber-600"
          />
          <span>{{ TASK_STATUS_META[task.status]?.label ?? task.status }}</span>
        </Badge>

        <Badge
          v-if="task?.terminal_reason"
          :variant="TERMINAL_REASON_META[task.terminal_reason]?.badge ?? 'slate'"
          class="hidden shrink-0 whitespace-nowrap text-[11px] 2xl:inline-flex"
        >
          {{ TERMINAL_REASON_META[task.terminal_reason]?.label ?? task.terminal_reason }}
        </Badge>

        <span
          class="h-2 w-2 shrink-0 rounded-full"
          :class="sseConnected ? 'bg-emerald-500 animate-pulse' : 'bg-neutral-300'"
          :title="sseConnected ? 'SSE 实时流已连接' : 'SSE 未连接'"
        />
      </div>

      <!-- 右侧：紧凑状态胶囊 + 待审批提醒 + 拦截模式快切 + 控制与合并导出菜单 -->
      <div class="ml-auto flex max-w-full flex-wrap items-center justify-end gap-1.5">
        <!-- 待审批脉冲提醒徽章（带实时倒计时） -->
        <button
          v-if="pendingApprovalsCount > 0"
          type="button"
          class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-semibold transition-colors cursor-pointer"
          :class="
            (urgentPendingRemainingSec ?? 999) <= 30
              ? 'animate-pulse border-red-500 bg-red-600 text-white shadow-xs hover:bg-red-700'
              : 'border-amber-400 bg-amber-100 text-amber-950 hover:bg-amber-200'
          "
          title="存在待人工审批的高危动作，点击立即前往「拦截审批」"
          @click="activeTab = 'approvals'"
        >
          <span
            class="h-2 w-2 rounded-full"
            :class="(urgentPendingRemainingSec ?? 999) <= 30 ? 'bg-white' : 'animate-pulse bg-red-600'"
          />
          <span>{{ pendingApprovalsCount }} 待审</span>
          <span v-if="urgentPendingClock" class="font-mono-code tabular-nums">· {{ urgentPendingClock }}</span>
        </button>

        <!-- 高危拦截模式快速切换下拉 -->
        <Select
          v-if="task"
          :model-value="interceptMode"
          :disabled="updatingIntercept"
          size="sm"
          title="快速切换高危动作拦截模式"
          class="w-[108px]"
          :options="[
            { value: 'off', label: '拦截：关闭' },
            { value: 'manual', label: '拦截：人工' },
            { value: 'custody', label: '拦截：托管' },
          ]"
          @update:model-value="(v) => handleChangeInterceptMode(v as InterceptMode)"
        />

        <div
          v-if="task"
          class="hidden items-center gap-1.5 rounded-lg border border-neutral-200 bg-neutral-50 px-2.5 py-1 font-mono-code text-xs text-neutral-700 xl:inline-flex"
        >
          <span class="font-semibold text-neutral-950" title="Worker 并发数">{{ task.worker_concurrency ?? 5 }}W</span>
          <span class="text-neutral-300">·</span>
          <span class="text-neutral-700" title="已耗时 / 超时上限">{{ elapsedLabel }}</span>
          <span class="text-neutral-300">·</span>
          <span title="已发送染色请求数">
            <template v-if="(task.max_requests ?? 0) > 0">
              <strong class="text-neutral-950">{{ task.requests_used ?? 0 }}</strong>/{{ task.max_requests }}
            </template>
            <template v-else>
              已发 <strong class="text-neutral-950">{{ task.requests_used ?? 0 }}</strong> 次
            </template>
          </span>
        </div>

        <Button variant="outline" size="sm" class="px-2" :disabled="loading" title="刷新任务数据" @click="loadAll">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
        </Button>

        <Button
          v-if="task && (task.status === 'pending' || task.status === 'failed' || task.status === 'completed' || task.status === 'stopped')"
          variant="primary"
          size="sm"
          :disabled="actionBusy"
          :title="task.status === 'completed' || task.status === 'stopped' ? '保留已有资产、图谱与发现，重新唤醒任务继续探索' : '启动自主探索任务'"
          @click="handleControl('start')"
        >
          <Play class="h-3.5 w-3.5" />
          <span>{{ task.status === 'completed' || task.status === 'stopped' ? '继续探索' : '启动' }}</span>
        </Button>
        <Button
          v-if="task?.status === 'running'"
          variant="outline"
          size="sm"
          :disabled="actionBusy"
          @click="handleControl('pause')"
        >
          <Pause class="h-3.5 w-3.5" />
          <span>暂停</span>
        </Button>
        <Button
          v-if="task?.status === 'paused'"
          variant="emerald"
          size="sm"
          :disabled="actionBusy"
          @click="handleControl('resume')"
        >
          <Play class="h-3.5 w-3.5" />
          <span>恢复</span>
        </Button>
        <Button
          v-if="task && (task.status === 'running' || task.status === 'paused' || task.status === 'wrapping_up')"
          variant="destructive"
          size="sm"
          :disabled="actionBusy"
          @click="handleControl('stop')"
        >
          <Square class="h-3.5 w-3.5" />
          <span>停止</span>
        </Button>

        <Button
          variant="outline"
          size="sm"
          title="打开旁路提问抽屉（只读实时态势，不打断探索执行）"
          @click="sideQuestionOpen = true"
        >
          <MessageCircleQuestion class="h-3.5 w-3.5" />
          <span class="hidden lg:inline">旁路提问</span>
        </Button>

        <Button
          v-if="task"
          variant="outline"
          size="sm"
          class="px-2 text-red-600 hover:border-red-300 hover:bg-red-50 hover:text-red-700"
          title="删除当前任务并选择清理范围"
          @click="deleteModalOpen = true"
        >
          <Trash2 class="h-3.5 w-3.5" />
          <span class="hidden xl:inline">删除</span>
        </Button>

        <!-- 下载报告（直接下载 + 预留格式扩展下拉） -->
        <div ref="exportMenuRef" class="relative inline-flex items-center">
          <Button
            variant="outline"
            size="sm"
            class="rounded-r-none border-r-0"
            :disabled="downloadingReport"
            title="下载当前任务 Markdown 评估报告"
            @click="handleDownloadReport(selectedReportFormat)"
          >
            <Download class="h-3.5 w-3.5" :class="downloadingReport && 'animate-bounce'" />
            <span class="hidden lg:inline">{{ downloadingReport ? '生成中...' : '下载报告' }}</span>
            <span class="lg:hidden">{{ downloadingReport ? '...' : '报告' }}</span>
          </Button>
          <Button
            variant="outline"
            size="sm"
            class="rounded-l-none px-1.5"
            :disabled="downloadingReport"
            title="选择报告导出格式"
            aria-label="选择报告导出格式"
            @click.stop="exportMenuOpen = !exportMenuOpen"
          >
            <ChevronDown class="h-3.5 w-3.5 text-neutral-500 transition-transform" :class="exportMenuOpen && 'rotate-180'" />
          </Button>
          <div
            v-if="exportMenuOpen"
            class="absolute top-full right-0 z-30 mt-1.5 w-48 overflow-hidden rounded-xl border border-neutral-200 bg-white py-1 shadow-[0_12px_32px_rgba(9,9,11,0.12)]"
          >
            <div class="px-3 py-1 text-[11px] font-medium text-neutral-400">选择报告格式</div>
            <button
              v-for="opt in REPORT_FORMAT_OPTIONS"
              :key="opt.id"
              type="button"
              class="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-xs text-neutral-800 transition-colors hover:bg-neutral-100 hover:text-neutral-950 cursor-pointer"
              @click="
                () => {
                  selectedReportFormat = opt.id
                  handleDownloadReport(opt.id)
                }
              "
            >
              <span class="flex items-center gap-2">
                <FileText class="h-3.5 w-3.5 text-neutral-600" />
                <span>{{ opt.label }}</span>
              </span>
              <span class="font-mono-code text-[11px] text-neutral-400">{{ opt.ext }}</span>
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- 全局醒目待审批 / Agent 托管转人工倒计时横幅（任意页签均可见） -->
    <div
      v-if="urgentPendingApproval && activeTab !== 'approvals'"
      class="overflow-hidden rounded-xl border-2 shadow-sm transition-colors"
      :class="
        (urgentPendingRemainingSec ?? 999) <= 30
          ? 'border-red-500 bg-red-50/90'
          : 'border-amber-400 bg-amber-50/80'
      "
    >
      <div class="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
        <div class="flex min-w-0 flex-1 items-start gap-3">
          <div
            class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl"
            :class="
              (urgentPendingRemainingSec ?? 999) <= 30
                ? 'animate-pulse bg-red-600 text-white'
                : urgentPendingApproval.mode === 'custody'
                  ? 'bg-purple-600 text-white'
                  : 'bg-amber-500 text-white'
            "
          >
            <Bot v-if="urgentPendingApproval.mode === 'custody'" class="h-5 w-5" />
            <ShieldAlert v-else class="h-5 w-5" />
          </div>

          <div class="min-w-0 flex-1 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <span
                class="text-sm font-bold"
                :class="(urgentPendingRemainingSec ?? 999) <= 30 ? 'text-red-800' : 'text-neutral-950'"
              >
                {{
                  urgentPendingApproval.mode === 'custody'
                    ? 'Agent 托管研判不确定 · 已转人工审批'
                    : '高危动作挂起 · 等待人工审批'
                }}
              </span>
              <Badge v-if="pendingApprovalsCount > 1" variant="coral" class="font-mono-code text-[11px]">
                共 {{ pendingApprovalsCount }} 项挂起
              </Badge>
              <span class="rounded border border-amber-300 bg-white px-1.5 py-0.5 font-mono-code text-xs font-semibold text-amber-950">
                {{ urgentPendingApproval.tool_name }}
              </span>
              <Badge v-if="urgentPendingApproval.worker" variant="cyan" class="font-mono-code text-[11px]">
                {{ urgentPendingApproval.worker }}
              </Badge>
            </div>
            <p class="truncate text-xs text-neutral-700" :title="urgentPendingApproval.risk_reason">
              {{ urgentPendingApproval.risk_reason }}
            </p>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <!-- 大号倒计时胶囊 -->
          <div
            v-if="urgentPendingClock"
            class="inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5"
            :class="
              (urgentPendingRemainingSec ?? 999) <= 30
                ? 'animate-pulse border-red-600 bg-red-600 text-white'
                : (urgentPendingRemainingSec ?? 999) <= 60
                  ? 'border-orange-500 bg-orange-500 text-white'
                  : 'border-amber-400 bg-amber-100 text-amber-950'
            "
          >
            <Clock class="h-4 w-4 shrink-0" />
            <span class="font-mono-code text-base font-bold leading-none tabular-nums">
              {{ urgentPendingClock }}
            </span>
            <span class="text-[11px] font-medium opacity-90">
              {{ (urgentPendingRemainingSec ?? 1) <= 0 ? '即将自动拒绝' : '后超时自动拒绝' }}
            </span>
          </div>

          <Button
            variant="emerald"
            size="sm"
            :disabled="quickDecidingApprovalId === urgentPendingApproval.id"
            @click="handleQuickApprovalDecision('approve')"
          >
            <Check class="h-3.5 w-3.5" />
            <span>放行</span>
          </Button>
          <Button
            variant="destructive"
            size="sm"
            :disabled="quickDecidingApprovalId === urgentPendingApproval.id"
            @click="handleQuickApprovalDecision('reject')"
          >
            <X class="h-3.5 w-3.5" />
            <span>拒绝</span>
          </Button>
          <Button variant="primary" size="sm" @click="activeTab = 'approvals'">
            <span>查看详情</span>
          </Button>
        </div>
      </div>

      <!-- 底部实时缩减倒计时进度条 -->
      <div v-if="urgentPendingProgressPct !== null" class="h-1.5 w-full bg-neutral-200/80">
        <div
          class="h-full transition-all duration-1000 ease-linear"
          :class="
            (urgentPendingRemainingSec ?? 999) <= 30
              ? 'bg-red-600'
              : (urgentPendingRemainingSec ?? 999) <= 60
                ? 'bg-orange-500'
                : 'bg-amber-500'
          "
          :style="{ width: `${urgentPendingProgressPct}%` }"
        />
      </div>
    </div>

    <!-- 错误 / 提示横幅 -->
    <div
      v-if="task?.error_message || errorMsg"
      class="rounded-xl border border-red-300 bg-red-50 px-4 py-2.5 text-xs text-red-700"
    >
      {{ errorMsg || task?.error_message }}
    </div>
    <div
      v-if="feedbackMsg"
      class="rounded-xl border border-emerald-300 bg-emerald-50 px-4 py-2.5 text-xs text-emerald-800"
    >
      {{ feedbackMsg }}
    </div>

    <!-- 单行可横向滚动页签导航（窄屏支持左右滑块箭头，避免折行杂乱） -->
    <div class="relative flex items-center gap-1">
      <button
        v-if="tabsCanScrollLeft"
        type="button"
        class="inline-flex h-8 w-7 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-white text-neutral-600 shadow-xs transition-colors hover:bg-neutral-50 hover:text-neutral-950 cursor-pointer"
        title="向左滚动页签"
        aria-label="向左滚动页签"
        @click="scrollTabsBy(-240)"
      >
        <ChevronLeft class="h-4 w-4" />
      </button>
      <div
        ref="tabsScrollRef"
        class="min-w-0 flex-1 overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        @scroll="updateTabsScrollState"
      >
        <Tabs
          nowrap
          :model-value="activeTab"
          :items="tabs"
          @update:model-value="(v) => (activeTab = v as WorkbenchTab)"
        />
      </div>
      <button
        v-if="tabsCanScrollRight"
        type="button"
        class="inline-flex h-8 w-7 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-white text-neutral-600 shadow-xs transition-colors hover:bg-neutral-50 hover:text-neutral-950 cursor-pointer"
        title="向右滚动页签"
        aria-label="向右滚动页签"
        @click="scrollTabsBy(240)"
      >
        <ChevronRight class="h-4 w-4" />
      </button>
    </div>

    <!-- 页签 1：播报板 -->
    <div v-if="activeTab === 'broadcast'" class="space-y-4">
      <!-- 任务收尾总结卡片 -->
      <Card
        v-if="task?.wrapup_summary"
        class="border-neutral-300 bg-white"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-2.5">
          <div class="flex items-center gap-2">
            <Sparkles class="h-4 w-4 text-neutral-700" />
            <h2 class="text-sm font-semibold text-neutral-950">任务收尾总结</h2>
            <Badge v-if="task.terminal_reason" :variant="TERMINAL_REASON_META[task.terminal_reason]?.badge ?? 'amber'">
              {{ TERMINAL_REASON_META[task.terminal_reason]?.label ?? task.terminal_reason }}
            </Badge>
          </div>
          <span v-if="task.finished_at" class="font-mono-code text-xs text-neutral-500">
            完成于 {{ formatTime(task.finished_at) }}
          </span>
        </div>
        <div class="mt-3 whitespace-pre-wrap text-xs leading-relaxed text-neutral-800">
          {{ task.wrapup_summary }}
        </div>
      </Card>

      <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
        <!-- 左侧：实时战况播报时间轴 -->
        <Card :padded="false" class="overflow-hidden lg:col-span-8">
          <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 px-5 py-3.5">
            <div class="flex items-center gap-2">
              <Radio class="h-4 w-4 text-neutral-700" />
              <h2 class="text-sm font-semibold text-neutral-950">实时战况播报流</h2>
            </div>
            <div class="flex flex-wrap items-center gap-1">
              <button
                v-for="item in [
                  { id: 'all' as const, label: '全部' },
                  { id: 'critical' as const, label: '关键发现' },
                  { id: 'success' as const, label: '里程碑' },
                  { id: 'warn' as const, label: '预警/降级' },
                  { id: 'info' as const, label: '常规进展' },
                ]"
                :key="item.id"
                type="button"
                class="rounded-md border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer"
                :class="
                  broadcastLevelFilter === item.id
                    ? 'border-neutral-950 bg-neutral-950 text-white'
                    : 'border-transparent text-neutral-600 hover:bg-neutral-100 hover:text-neutral-950'
                "
                @click="broadcastLevelFilter = item.id"
              >
                {{ item.label }}
              </button>
            </div>
          </div>

          <div class="p-4">
            <EmptyState
              v-if="!paginatedBroadcasts.length"
              title="等待实时战况播报"
              description="任务启动后，目标、意图、人工提示、关键事实与短板确认事件将按统一紧凑行展示，点击行在右侧抽屉查看完整内容。"
            >
              <template #icon>
                <Radio class="h-5 w-5" />
              </template>
            </EmptyState>

            <div v-else class="space-y-2">
              <div
                v-for="item in paginatedBroadcasts"
                :key="item.id"
                class="min-w-0 cursor-pointer overflow-hidden rounded-xl border px-3.5 py-2.5 transition-colors"
                :class="getBroadcastCardClass(item.level, selectedBroadcast?.id === item.id)"
                @click="selectedBroadcast = item"
              >
                <div class="flex items-center justify-between gap-2">
                  <div class="flex min-w-0 items-center gap-1.5">
                    <span
                      class="h-2 w-2 shrink-0 rounded-full"
                      :class="getBroadcastDotClass(item.level)"
                    />
                    <Badge :variant="BROADCAST_LEVEL_META[item.level]?.badge ?? 'cyan'" class="shrink-0">
                      {{ BROADCAST_LEVEL_META[item.level]?.label ?? item.level }}
                    </Badge>
                    <span
                      :class="`gp-kind-badge gp-kind-${broadcastCategoryToSemanticKind(item.category)} shrink-0`"
                    >
                      {{ BROADCAST_CATEGORY_META[item.category] ?? item.category }}
                    </span>
                    <Badge v-if="item.worker" variant="outline" class="shrink-0 font-mono-code">
                      {{ item.worker }}
                    </Badge>
                  </div>
                  <span class="shrink-0 font-mono-code text-xs text-neutral-500">{{ formatTime(item.created_at) }}</span>
                </div>
                <div class="mt-1.5 truncate text-xs font-semibold text-neutral-950" :title="item.title">
                  {{ item.title }}
                </div>
                <div
                  v-if="item.detail"
                  class="mt-0.5 truncate text-xs text-neutral-600"
                  :title="item.detail"
                >
                  {{ item.detail.replace(/\s+/g, ' ') }}
                </div>
              </div>
            </div>
          </div>

          <PaginationBar
            v-if="filteredBroadcasts.length > 0"
            :page="Math.min(broadcastPage, broadcastTotalPages)"
            :page-size="broadcastPageSize"
            :total="filteredBroadcasts.length"
            @update:page="(p) => (broadcastPage = p)"
          />
        </Card>

        <!-- 右侧：轻量态势栏 -->
        <div class="space-y-4 lg:col-span-4">
          <Card class="space-y-3.5">
            <h3 class="border-b border-neutral-200 pb-2.5 text-xs font-semibold text-neutral-950">任务实时态势</h3>

            <div class="grid grid-cols-2 gap-2.5">
              <div class="rounded-xl border border-neutral-200 bg-neutral-50 p-3">
                <div class="flex items-center gap-1.5 text-xs text-neutral-600">
                  <Cpu class="h-3.5 w-3.5 text-neutral-600" />
                  <span>活跃 Worker</span>
                </div>
                <div class="mt-1.5 font-mono-code text-lg font-bold text-neutral-950 tabular-nums">
                  {{ activeWorkers.length }}
                  <span class="text-xs font-normal text-neutral-500">/ {{ task?.worker_concurrency ?? 5 }}</span>
                </div>
              </div>

              <div class="rounded-xl border border-neutral-200 bg-neutral-50 p-3">
                <div class="flex items-center gap-1.5 text-xs text-neutral-600">
                  <Network class="h-3.5 w-3.5 text-neutral-600" />
                  <span>已发现资产</span>
                </div>
                <div class="mt-1.5 font-mono-code text-lg font-bold text-neutral-950 tabular-nums">
                  {{ task?.assets_count ?? graphData.anchors.length }}
                </div>
              </div>

              <div class="rounded-xl border border-neutral-200 bg-neutral-50 p-3">
                <div class="flex items-center gap-1.5 text-xs text-neutral-600">
                  <ShieldAlert class="h-3.5 w-3.5 text-red-600" />
                  <span>已确认短板</span>
                </div>
                <div
                  class="mt-1.5 font-mono-code text-lg font-bold tabular-nums"
                  :class="(findings.length || task?.findings_count || 0) > 0 ? 'text-red-700' : 'text-neutral-950'"
                >
                  {{ findings.length || task?.findings_count || 0 }}
                </div>
              </div>

              <div class="rounded-xl border border-neutral-200 bg-neutral-50 p-3">
                <div class="flex items-center gap-1.5 text-xs text-neutral-600">
                  <ListTodo class="h-3.5 w-3.5 text-neutral-600" />
                  <span>规划完成度</span>
                </div>
                <div class="mt-1.5 font-mono-code text-lg font-bold text-neutral-950 tabular-nums">
                  {{ todoProgress.percent }}%
                </div>
              </div>
            </div>

            <!-- 当前活跃 Worker 列表 -->
            <div class="space-y-1.5 border-t border-neutral-200 pt-3">
              <div class="text-xs font-medium text-neutral-600">执行中 Worker</div>
              <div v-if="activeWorkers.length" class="flex flex-wrap gap-1.5">
                <Badge v-for="w in activeWorkers" :key="w" variant="cyan" class="font-mono-code text-[11px]">
                  <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-400" />
                  <span>{{ w }}</span>
                </Badge>
              </div>
              <div v-else class="text-xs text-neutral-500">当前无在途探测 Worker</div>
            </div>

            <!-- LLM 链路状态 -->
            <div class="space-y-1.5 border-t border-neutral-200 pt-3">
              <div class="flex items-center justify-between text-xs">
                <span class="flex items-center gap-1.5 font-medium text-neutral-600">
                  <GitBranch class="h-3.5 w-3.5 text-neutral-600" />
                  <span>LLM 链路状态</span>
                </span>
                <Badge :variant="llmFailoverCount > 0 ? 'amber' : 'emerald'" class="text-[11px]">
                  {{ llmFailoverCount > 0 ? `已触发 ${llmFailoverCount} 次降级` : '主链运行正常' }}
                </Badge>
              </div>
              <div class="space-y-1.5 rounded-lg border border-neutral-200 bg-neutral-50 p-2.5 text-xs text-neutral-600">
                <div class="flex justify-between gap-2">
                  <span>Planner 模型</span>
                  <span class="truncate font-mono-code text-neutral-950">{{ task?.planner_profile_id || '跟随全局路由' }}</span>
                </div>
                <div class="flex justify-between gap-2">
                  <span>Worker 模型</span>
                  <span class="truncate font-mono-code text-neutral-950">{{ task?.worker_profile_id || '跟随全局路由' }}</span>
                </div>
                <div class="flex justify-between gap-2">
                  <span>超时上限</span>
                  <span class="font-mono-code text-neutral-950">{{ task?.timeout_minutes ?? 30 }} 分钟</span>
                </div>
              </div>
            </div>
          </Card>
        </div>
      </div>
    </div>

    <!-- 页签 2：任务总览（同目标历史基线 + LLM/Token 消耗 + 两层红队目标 + 规划进度 + 操作红线约束） -->
    <div v-if="activeTab === 'goals'" class="space-y-4">
      <!-- 继承的同目标历史上下文（主域名聚合资产 / 历史未修复漏洞，置于任务总览最上方） -->
      <Card
        v-if="taskHistoryContext?.context?.main_domain"
        :padded="false"
        class="overflow-hidden border-neutral-300 bg-white"
      >
        <div class="flex flex-wrap items-center justify-between gap-2.5 px-4 py-2.5">
          <div class="flex flex-wrap items-center gap-2 text-xs">
            <History class="h-3.5 w-3.5 text-neutral-700" />
            <span class="font-semibold text-neutral-950">同目标历史基线</span>
            <Badge variant="slate" class="font-mono-code text-[11px]">
              {{ taskHistoryContext.context.main_domain }}
            </Badge>
            <Badge variant="amber" class="text-[11px]">历史参考（非本次实测）</Badge>
            <span class="text-neutral-600">
              已知资产 <strong class="font-mono-code text-neutral-950">{{ taskHistoryContext.context.known_asset_count }}</strong> 个 ·
              历史未修复漏洞 <strong class="font-mono-code text-neutral-950">{{ taskHistoryContext.context.open_finding_count + taskHistoryContext.context.regressed_finding_count }}</strong> 条 ·
              历史任务 <strong class="font-mono-code text-neutral-950">{{ taskHistoryContext.context.historical_task_count }}</strong> 次
            </span>
          </div>
          <div class="flex items-center gap-1.5">
            <Button
              v-if="taskHistoryContext.context.has_history"
              variant="outline"
              size="sm"
              @click="historyContextExpanded = !historyContextExpanded"
            >
              <span>{{ historyContextExpanded ? '收起历史明细' : '查看历史漏洞与资产' }}</span>
              <ChevronDown
                class="h-3.5 w-3.5 transition-transform"
                :class="historyContextExpanded && 'rotate-180'"
              />
            </Button>
            <Button
              variant="outline"
              size="sm"
              @click="emit('openTarget', taskHistoryContext.context.main_domain)"
            >
              <Crosshair class="h-3.5 w-3.5" />
              <span>目标工作区</span>
            </Button>
          </div>
        </div>

        <div
          v-if="historyContextExpanded && taskHistoryContext.context.has_history"
          class="space-y-3 border-t border-neutral-200 bg-neutral-50/70 px-4 py-3 text-xs"
        >
          <div class="flex flex-wrap items-center justify-between gap-2 text-neutral-600">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="text-neutral-500">归并主机：</span>
              <Badge
                v-for="h in taskHistoryContext.context.hosts"
                :key="h"
                variant="slate"
                class="font-mono-code text-[11px]"
              >
                {{ h }}
              </Badge>
            </div>
            <button
              v-if="taskHistoryContext.context.last_task_id"
              type="button"
              class="inline-flex items-center gap-1 font-medium text-neutral-700 hover:text-neutral-950 cursor-pointer"
              @click="emit('openTask', taskHistoryContext.context.last_task_id)"
            >
              <span>上次任务 {{ taskHistoryContext.context.last_task_id }}</span>
              <ExternalLink class="h-3 w-3" />
            </button>
          </div>

          <p v-if="taskHistoryContext.context.last_summary" class="text-neutral-700">
            <span class="font-medium text-neutral-900">上次结论：</span>{{ taskHistoryContext.context.last_summary }}
          </p>

          <div class="grid gap-3 lg:grid-cols-2">
            <!-- 历史未修复漏洞 Top -->
            <div class="rounded-lg border border-neutral-200 bg-white p-3">
              <div class="mb-2 flex items-center justify-between">
                <span class="font-semibold text-neutral-900">历史未修复漏洞（Top {{ taskHistoryContext.context.top_open_findings.length }}）</span>
                <span class="text-[11px] text-neutral-400">Planner 首轮已注入摘要</span>
              </div>
              <div v-if="!taskHistoryContext.context.top_open_findings.length" class="text-neutral-400">
                暂无历史未修复漏洞
              </div>
              <ul v-else class="max-h-64 space-y-1.5 overflow-y-auto pr-1">
                <li
                  v-for="hf in taskHistoryContext.context.top_open_findings"
                  :key="hf.id"
                  class="flex items-start justify-between gap-2 rounded border border-neutral-100 bg-neutral-50/70 px-2.5 py-1.5"
                >
                  <div class="min-w-0 flex-1">
                    <div class="flex items-center gap-1.5">
                      <Badge :variant="(SEVERITY_META[hf.severity] || SEVERITY_META.info).badge" class="text-[10px]">
                        {{ (SEVERITY_META[hf.severity] || SEVERITY_META.info).label }}
                      </Badge>
                      <span class="truncate font-medium text-neutral-900">{{ hf.title }}</span>
                    </div>
                    <div class="mt-0.5 truncate font-mono-code text-[11px] text-neutral-500">
                      {{ hf.entry_point || `${hf.host}${hf.path}` }} · 在 {{ hf.verify_count }} 个任务出现
                    </div>
                  </div>
                  <button
                    v-if="hf.last_task_id || hf.source_task_id"
                    type="button"
                    class="shrink-0 text-[11px] text-neutral-500 hover:text-neutral-950 cursor-pointer"
                    @click="emit('openTask', hf.last_task_id || hf.source_task_id)"
                  >
                    溯源
                  </button>
                </li>
              </ul>
            </div>

            <!-- 历史已知资产样本 -->
            <div class="rounded-lg border border-neutral-200 bg-white p-3">
              <div class="mb-2 flex items-center justify-between">
                <span class="font-semibold text-neutral-900">
                  历史已知资产样本（{{ taskHistoryContext.context.sample_assets.length }} / 共 {{ taskHistoryContext.context.known_asset_count }}）
                </span>
                <span class="text-[11px] text-neutral-400">本轮将按任务维度重新追踪覆盖</span>
              </div>
              <div v-if="!taskHistoryContext.context.sample_assets.length" class="text-neutral-400">
                暂无历史端点资产
              </div>
              <ul v-else class="max-h-64 space-y-1 overflow-y-auto pr-1">
                <li
                  v-for="sa in taskHistoryContext.context.sample_assets"
                  :key="sa.id"
                  class="flex items-center justify-between gap-2 truncate rounded bg-neutral-50/70 px-2 py-1 font-mono-code text-[11px] text-neutral-700"
                >
                  <span class="truncate">{{ sa.url || sa.name }}</span>
                  <span class="shrink-0 text-neutral-400">{{ sa.domain }}</span>
                </li>
              </ul>
            </div>
          </div>
        </div>
      </Card>

      <TaskGoalsConstraintsPanel
        :task-id="props.taskId"
        :task="task"
        :primary-objective-fallback="task?.primary_objective"
        :goals="goals"
        :constraints="constraints"
        :intents="intents"
        :llm-profiles="llmProfiles"
        :llm-usage="llmUsage"
        @refresh="refreshGoalsAndConstraints"
        @feedback="(msg) => { errorMsg = ''; feedbackMsg = msg }"
        @error="(msg) => { feedbackMsg = ''; errorMsg = msg }"
      />
    </div>

    <!-- 页签 3：拦截审批（高危工具调用人工审批与 Agent 高危托管审计） -->
    <div v-if="activeTab === 'approvals'">
      <TaskApprovalsPanel
        :approvals="approvals"
        :intercept-mode="interceptMode"
        @refresh="refreshApprovals"
        @change-mode="handleChangeInterceptMode"
        @feedback="(msg) => { errorMsg = ''; feedbackMsg = msg }"
        @error="(msg) => { feedbackMsg = ''; errorMsg = msg }"
      />
    </div>

    <!-- 页签 4：工具执行（紧凑按行表格 + 分页 + 右侧详情抽屉，列顺序：时间/角色/工具/状态/耗时/输入/结果） -->
    <Card v-if="activeTab === 'execution'" :padded="false" class="overflow-hidden">
      <!-- 顶部筛选栏 -->
      <div class="flex flex-wrap items-center justify-between gap-2.5 border-b border-neutral-200 bg-white px-4 py-3">
        <div class="flex items-center gap-2">
          <Wrench class="h-4 w-4 text-neutral-700" />
          <h2 class="text-sm font-semibold text-neutral-950">工具执行列表</h2>
          <Badge variant="slate" class="font-mono-code text-[11px]">{{ filteredToolExecutions.length }} / {{ toolExecutionList.length }}</Badge>
        </div>

        <div class="flex flex-wrap items-center gap-2 text-xs">
          <div class="relative">
            <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
            <input
              v-model="executionSearch"
              type="text"
              placeholder="搜索工具、参数或返回..."
              class="h-8 w-48 rounded-lg border border-neutral-300 bg-white pl-8 pr-2.5 text-xs text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none"
            />
          </div>

          <Select
            v-model="workerFilter"
            size="sm"
            class="w-32"
            :options="[
              { value: 'all', label: '全部角色' },
              ...availableWorkers.map((w) => ({ value: w, label: w })),
            ]"
          />
          <Select
            v-model="toolFilter"
            size="sm"
            class="w-36"
            :options="[
              { value: 'all', label: '全部工具' },
              ...availableTools.map((t) => ({ value: t, label: t })),
            ]"
          />
          <Select
            v-model="toolStatusFilter"
            size="sm"
            class="w-28"
            :options="[
              { value: 'all', label: '全部状态' },
              { value: 'ok', label: '成功' },
              { value: 'error', label: '失败' },
            ]"
          />

          <Select
            :model-value="executionPageSize"
            size="sm"
            class="w-28 font-mono-code"
            :options="[
              { value: 25, label: '25 条/页' },
              { value: 50, label: '50 条/页' },
              { value: 100, label: '100 条/页' },
            ]"
            @update:model-value="(v) => (executionPageSize = Number(v))"
          />
        </div>
      </div>

      <!-- 空状态 -->
      <div v-if="!paginatedExecutions.length" class="p-6">
        <EmptyState
          title="暂无工具执行记录"
          description="按行紧凑展示工具执行概览，点击任意行在右侧抽屉查看完整格式化入参与返回结果。"
        >
          <template #icon>
            <Terminal class="h-5 w-5" />
          </template>
        </EmptyState>
      </div>

      <!-- 工具执行紧凑表格：时间 | 角色 | 工具 | 状态 | 耗时 | 输入参数 | 返回结果 -->
      <Table v-else class="rounded-none border-0 shadow-none">
        <thead class="border-b border-neutral-200 bg-neutral-100/80 text-xs font-semibold text-neutral-700">
          <tr>
            <th class="w-24 px-3 py-2.5 font-semibold">时间</th>
            <th class="w-24 px-3 py-2.5 font-semibold">角色</th>
            <th class="w-40 px-3 py-2.5 font-semibold">工具</th>
            <th class="w-16 px-3 py-2.5 font-semibold">状态</th>
            <th class="w-20 px-3 py-2.5 text-right font-semibold">耗时</th>
            <th class="px-3 py-2.5 font-semibold">输入参数</th>
            <th class="px-3 py-2.5 font-semibold">返回结果</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-neutral-200 bg-white text-xs">
          <tr
            v-for="act in paginatedExecutions"
            :key="act.id"
            class="cursor-pointer transition-colors hover:bg-neutral-50"
            :class="selectedExecution?.id === act.id && 'bg-neutral-100'"
            @click="openExecutionDetail(act)"
          >
            <td class="px-3 py-2.5 font-mono-code text-xs text-neutral-500">
              {{ formatTime(act.created_at) }}
            </td>
            <td class="px-3 py-2.5 font-mono-code text-xs text-neutral-800">
              {{ act.worker || act.actor || '—' }}
            </td>
            <td class="px-3 py-2.5">
              <span class="inline-block max-w-[155px] truncate rounded-md border border-neutral-300 bg-neutral-50 px-2 py-0.5 font-mono-code text-xs font-medium text-neutral-900">
                {{ getToolName(act) || 'unknown' }}
              </span>
            </td>
            <td class="px-3 py-2.5">
              <span
                class="inline-flex items-center gap-1.5 font-mono-code text-xs font-medium"
                :class="isToolOk(act) ? 'text-emerald-700' : 'text-red-700'"
              >
                <span
                  class="h-1.5 w-1.5 rounded-full"
                  :class="isToolOk(act) ? 'bg-emerald-600' : 'bg-red-600'"
                />
                {{ isToolOk(act) ? '成功' : '失败' }}
              </span>
            </td>
            <td class="px-3 py-2.5 text-right font-mono-code text-xs text-neutral-600 tabular-nums">
              {{ getToolDurationMs(act) !== null ? `${getToolDurationMs(act)} ms` : '—' }}
            </td>
            <td class="max-w-0 px-3 py-2.5">
              <div class="truncate font-mono-code text-xs text-neutral-800" :title="getToolArgsSummary(act)">
                {{ getToolArgsSummary(act) }}
              </div>
            </td>
            <td class="max-w-0 px-3 py-2.5">
              <div class="truncate font-mono-code text-xs text-neutral-600" :title="getToolResultPreview(act)">
                {{ getToolResultPreview(act).replace(/\s+/g, ' ').slice(0, 80) || '—' }}
              </div>
            </td>
          </tr>
        </tbody>
      </Table>

      <!-- 分页栏 -->
      <PaginationBar
        v-if="activeExecutionList.length > 0"
        :page="Math.min(executionPage, executionTotalPages)"
        :page-size="executionPageSize"
        :total="activeExecutionList.length"
        @update:page="(p) => (executionPage = p)"
      />
    </Card>

    <!-- 页签 4：探索链路（因果探索图 + 本任务资产图 域名 -> URL 双视图切换） -->
    <div v-if="activeTab === 'graph'" class="space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-neutral-200/90 bg-white px-3 py-2 shadow-[0_1px_2px_rgba(9,9,11,0.05)]">
        <div class="inline-flex flex-wrap items-center gap-1 rounded-lg border border-neutral-200 bg-neutral-100 p-1">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
            :class="
              graphSubView === 'causal'
                ? 'bg-neutral-950 text-white shadow-xs'
                : 'text-neutral-700 hover:bg-white/70 hover:text-neutral-950'
            "
            @click="graphSubView = 'causal'"
          >
            <GitBranch class="h-3.5 w-3.5" />
            <span>因果探索图</span>
            <span
              class="rounded px-1.5 py-0.5 font-mono-code text-[11px] leading-none tabular-nums"
              :class="
                graphSubView === 'causal'
                  ? 'bg-white/20 text-white'
                  : 'bg-white text-neutral-700'
              "
            >
              {{ graphData.nodes.length }}
            </span>
          </button>

          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
            :class="
              graphSubView === 'assets'
                ? 'bg-neutral-950 text-white shadow-xs'
                : 'text-neutral-700 hover:bg-white/70 hover:text-neutral-950'
            "
            @click="graphSubView = 'assets'"
          >
            <Network class="h-3.5 w-3.5" />
            <span>本任务资产图（域名 → URL）</span>
            <span
              class="rounded px-1.5 py-0.5 font-mono-code text-[11px] leading-none tabular-nums"
              :class="
                graphSubView === 'assets'
                  ? 'bg-white/20 text-white'
                  : 'bg-white text-neutral-700'
              "
            >
              {{ taskScopedAssets.domains.length }} / {{ taskScopedAssets.urls.length }}
            </span>
          </button>
        </div>

        <div class="flex items-center gap-2 text-xs text-neutral-500">
          <span v-if="graphSubView === 'causal'">目标 → 意图 → 事实 → 发现</span>
          <template v-else>
            <span>仅展示与当前任务作用域及锚点相关的域名与 URL 覆盖</span>
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2.5 text-xs"
              :disabled="assetGraphLoading"
              @click="refreshTaskAssetGraph"
            >
              <RefreshCw class="h-3 w-3" :class="assetGraphLoading && 'animate-spin'" />
              <span>刷新</span>
            </Button>
          </template>
        </div>
      </div>

      <TaskExplorationGraph
        v-if="graphSubView === 'causal'"
        :nodes="graphData.nodes"
        :edges="graphData.edges"
        :anchors="graphData.anchors"
        :task-status="task?.status"
        @open-traffic="openTrafficById"
      />

      <!-- 本任务资产星型网络拓扑（域名中枢 -> 辐射 URL 端点） -->
      <div v-else class="grid grid-cols-1 gap-4 lg:grid-cols-12">
        <div class="relative h-[540px] overflow-hidden rounded-xl border border-neutral-200/90 bg-white shadow-[0_1px_2px_rgba(9,9,11,0.05)] lg:col-span-8">
          <div
            v-if="!taskScopedAssets.domains.length && !taskStarUrls.length"
            class="flex h-full flex-col items-center justify-center p-8 text-center"
          >
            <Network class="mb-3 h-10 w-10 text-neutral-400" />
            <div class="text-sm font-medium text-neutral-800">暂无本任务作用域资产节点</div>
            <p class="mt-1 max-w-sm text-xs text-neutral-500">
              任务探索发现目标域名下的注册入口与接口后，将以「域名中枢 → 辐射端点」的星型网络拓扑呈现覆盖与短板分布。
            </p>
          </div>

          <TaskAssetStarGraph
            v-else
            :domains="taskScopedAssets.domains"
            :urls="taskStarUrls"
            :selected-id="selectedTaskAssetId"
            @select="(id) => (selectedTaskAssetId = id || null)"
          />
        </div>

        <!-- 右侧资产节点检查器 -->
        <div class="flex h-[540px] flex-col rounded-xl border border-neutral-200/90 bg-white p-4 shadow-[0_1px_2px_rgba(9,9,11,0.05)] lg:col-span-4">
          <div class="mb-3 flex items-center justify-between border-b border-neutral-200 pb-3">
            <div class="flex items-center gap-2 text-xs font-semibold text-neutral-950">
              <Info class="h-4 w-4 text-neutral-700" />
              <span>任务资产节点详情</span>
            </div>
            <span class="font-mono-code text-xs text-neutral-500 tabular-nums">
              {{ taskScopedAssets.domains.length }} 域名 · {{ taskScopedAssets.urls.length }} URL
            </span>
          </div>

          <div
            v-if="!selectedTaskAsset"
            class="flex flex-1 flex-col items-center justify-center text-center text-xs text-neutral-500"
          >
            点击左侧画布中的域名或 URL 节点，查看测试覆盖状态、防护组件及关联短板。
          </div>

          <!-- 域名详情 -->
          <div
            v-else-if="selectedTaskAsset.kind === 'domain'"
            class="flex-1 space-y-4 overflow-y-auto pr-1 text-xs"
          >
            <div class="space-y-2">
              <div class="flex flex-wrap items-center gap-1.5">
                <Badge variant="cyan">
                  <Globe class="h-3 w-3" />
                  <span>域名</span>
                </Badge>
                <Badge v-if="selectedTaskAsset.company" variant="slate" class="text-[11px]">
                  {{ selectedTaskAsset.company }}
                </Badge>
              </div>
              <div class="font-mono-code text-sm font-semibold text-neutral-950">
                {{ selectedTaskAsset.domain }}
              </div>
            </div>

            <div class="grid grid-cols-3 gap-2">
              <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-2.5 text-center">
                <div class="text-[11px] text-neutral-500">暴露 URL</div>
                <div class="mt-1 font-mono-code text-base font-bold text-neutral-950 tabular-nums">
                  {{ selectedTaskAsset.urlCount }}
                </div>
              </div>
              <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-2.5 text-center">
                <div class="text-[11px] text-neutral-500">已测覆盖</div>
                <div class="mt-1 font-mono-code text-base font-bold text-emerald-700 tabular-nums">
                  {{ selectedTaskAsset.testedCount }}
                </div>
              </div>
              <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-2.5 text-center">
                <div class="text-[11px] text-neutral-500">短板入口</div>
                <div class="mt-1 font-mono-code text-base font-bold text-red-700 tabular-nums">
                  {{ selectedTaskAsset.findingUrlCount }}
                </div>
              </div>
            </div>
          </div>

          <!-- URL 详情 -->
          <div v-else class="flex-1 space-y-3.5 overflow-y-auto pr-1 text-xs">
            <div class="flex flex-wrap items-center gap-1.5">
              <Badge v-if="selectedTaskAsset.method" variant="cyan" class="font-mono-code text-[11px]">
                {{ selectedTaskAsset.method }}
              </Badge>
              <Badge v-if="selectedTaskAsset.linkedFindings.length" variant="coral">
                <AlertTriangle class="h-3 w-3" />
                <span>关联 {{ selectedTaskAsset.linkedFindings.length }} 项短板</span>
              </Badge>
              <Badge v-else-if="selectedTaskAsset.tested" variant="emerald">
                <CheckCircle2 class="h-3 w-3" />
                <span>已测覆盖</span>
              </Badge>
              <Badge v-else variant="amber">
                <Clock class="h-3 w-3" />
                <span>待测</span>
              </Badge>
            </div>

            <div class="space-y-1">
              <div class="text-xs text-neutral-500">完整 URL</div>
              <div class="break-all rounded-lg border border-neutral-200 bg-neutral-50 p-2.5 font-mono-code text-xs text-neutral-900">
                {{ selectedTaskAsset.url }}
              </div>
            </div>

            <div class="grid grid-cols-2 gap-2">
              <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-2.5">
                <div class="text-[11px] text-neutral-500">所属域名</div>
                <div class="mt-0.5 truncate font-mono-code text-xs text-neutral-950">
                  {{ selectedTaskAsset.domain }}
                </div>
              </div>
              <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-2.5">
                <div class="text-[11px] text-neutral-500">验证方式</div>
                <div class="mt-0.5 truncate text-xs text-neutral-900">
                  {{ selectedTaskAsset.authMethod || '未识别' }}
                </div>
              </div>
            </div>

            <div v-if="selectedTaskAsset.defenses.length" class="space-y-1.5">
              <div class="flex items-center gap-1 text-xs text-neutral-600">
                <Shield class="h-3.5 w-3.5 text-emerald-600" />
                <span>防护组件</span>
              </div>
              <div class="flex flex-wrap gap-1.5">
                <Badge v-for="def in selectedTaskAsset.defenses" :key="def" variant="slate" class="text-[11px]">
                  {{ def }}
                </Badge>
              </div>
            </div>

            <div v-if="selectedTaskAsset.linkedFindings.length" class="space-y-2 border-t border-neutral-200 pt-3">
              <div class="flex items-center justify-between text-xs">
                <span class="flex items-center gap-1 font-medium text-red-700">
                  <Link2 class="h-3.5 w-3.5" />
                  <span>关联发现短板</span>
                </span>
                <button
                  type="button"
                  class="font-medium text-neutral-900 hover:underline cursor-pointer"
                  @click="activeTab = 'findings'"
                >
                  前往复测 →
                </button>
              </div>
              <div
                v-for="f in selectedTaskAsset.linkedFindings"
                :key="f.id"
                class="rounded-lg border border-red-200 bg-red-50/60 p-2.5"
              >
                <div class="flex items-center gap-1.5">
                  <Badge :variant="SEVERITY_META[f.severity]?.badge ?? 'coral'" class="text-[11px]">
                    {{ SEVERITY_META[f.severity]?.label ?? f.severity }}
                  </Badge>
                  <span class="truncate font-semibold text-neutral-950">{{ f.title }}</span>
                </div>
                <p class="mt-1 line-clamp-2 text-xs text-neutral-700">{{ f.summary }}</p>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 页签 5：发现与复测（产品级安全报告视图：风险分布概览 + 紧凑定高表 + 结构化详情抽屉） -->
    <div v-if="activeTab === 'findings'" class="space-y-4">
      <!-- 顶部严重度概览与快捷筛选条（统一使用 StatCard） -->
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <StatCard
          label="危急 (Critical)"
          :value="findingSeverityCounts.critical"
          :hint="findingSeverityFilter === 'critical' ? '已按危急筛选（点击取消）' : '点击按危急筛选'"
          tone="red"
          clickable
          :active="findingSeverityFilter === 'critical'"
          @click="toggleFindingSeverity('critical')"
        />
        <StatCard
          label="高危 (High)"
          :value="findingSeverityCounts.high"
          :hint="findingSeverityFilter === 'high' ? '已按高危筛选（点击取消）' : '点击按高危筛选'"
          tone="amber"
          clickable
          :active="findingSeverityFilter === 'high'"
          @click="toggleFindingSeverity('high')"
        />
        <StatCard
          label="中危 (Medium)"
          :value="findingSeverityCounts.medium"
          :hint="findingSeverityFilter === 'medium' ? '已按中危筛选（点击取消）' : '点击按中危筛选'"
          tone="blue"
          clickable
          :active="findingSeverityFilter === 'medium'"
          @click="toggleFindingSeverity('medium')"
        />
        <StatCard
          label="低危 (Low)"
          :value="findingSeverityCounts.low"
          :hint="findingSeverityFilter === 'low' ? '已按低危筛选（点击取消）' : '点击按低危筛选'"
          tone="default"
          clickable
          :active="findingSeverityFilter === 'low'"
          @click="toggleFindingSeverity('low')"
        />
      </div>

      <Card :padded="false" class="overflow-hidden">
        <!-- 表格顶部工具栏 -->
        <div class="flex flex-wrap items-center justify-between gap-3 border-b border-neutral-200 bg-white px-4 py-3">
          <div class="flex flex-wrap items-center gap-2.5">
            <ShieldAlert class="h-4 w-4 text-red-600" />
            <h2 class="text-sm font-semibold text-neutral-950">已确认防线短板</h2>
            <Badge variant="slate" class="font-mono-code text-[11px]">
              本轮 {{ findings.length }} 条，疑似重复 {{ suspectedDuplicateCount }} 条
            </Badge>
            <Badge
              v-if="filteredFindings.length !== findings.length"
              variant="outline"
              class="font-mono-code text-[11px]"
            >
              筛选 {{ filteredFindings.length }} / {{ findings.length }}
            </Badge>
            <button
              v-if="findingSeverityFilter !== 'all'"
              type="button"
              class="inline-flex items-center gap-1 rounded-md border border-neutral-300 bg-neutral-50 px-2 py-0.5 text-xs text-neutral-700 hover:border-neutral-900 hover:text-neutral-950 cursor-pointer"
              @click="findingSeverityFilter = 'all'"
            >
              <span>清除等级筛选</span>
              <X class="h-3 w-3" />
            </button>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <div class="relative w-full sm:w-64">
              <Search class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
              <input
                v-model="findingSearch"
                type="text"
                placeholder="搜索漏洞标题、业务风险或入口..."
                class="h-8 w-full rounded-lg border border-neutral-300 bg-white pr-3 pl-8 text-xs text-neutral-950 placeholder:text-neutral-400 outline-none focus:border-neutral-900"
              />
            </div>
            <Button
              variant="outline"
              size="sm"
              :disabled="downloadingReport"
              title="下载当前任务 Markdown 评估报告"
              @click="handleDownloadReport(selectedReportFormat)"
            >
              <Download class="h-3.5 w-3.5" />
              <span>{{ downloadingReport ? '生成中...' : '下载报告' }}</span>
            </Button>
          </div>
        </div>

        <div v-if="!findings.length" class="p-6">
          <EmptyState
            title="当前任务暂未发现已确认短板"
            description="随着 AI Worker 完成多入口探测与绕过验证，确认的注册防护弱点将自动汇总至此并支持一键独立复测。"
          >
            <template #icon>
              <ShieldAlert class="h-5 w-5" />
            </template>
          </EmptyState>
        </div>

        <div v-else-if="!filteredFindings.length" class="py-12 text-center text-xs text-neutral-500">
          当前筛选条件下暂无匹配的短板记录。
        </div>

        <template v-else>
          <div class="overflow-x-auto">
            <Table class="w-full table-fixed rounded-none border-0 shadow-none">
              <thead class="border-b border-neutral-200 bg-neutral-100/80 text-left text-xs font-semibold text-neutral-700">
                <tr>
                  <th class="w-24 px-4 py-2.5 font-semibold">风险等级</th>
                  <th class="w-[32%] px-3 py-2.5 font-semibold">漏洞标题 / 受影响入口</th>
                  <th class="w-[26%] px-3 py-2.5 font-semibold">业务风险影响</th>
                  <th class="w-16 px-3 py-2.5 text-center font-semibold">证据</th>
                  <th class="w-28 px-3 py-2.5 font-semibold">处置 / 复测状态</th>
                  <th class="w-44 px-4 py-2.5 text-right font-semibold">操作</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-neutral-200 bg-white text-xs">
                <tr
                  v-for="(finding, rowIdx) in paginatedFindings"
                  :key="finding.id"
                  class="h-14 cursor-pointer transition-colors hover:bg-neutral-50"
                  :class="[
                    selectedFinding?.id === finding.id && 'bg-neutral-100',
                    isFindingInactive(finding) && 'bg-neutral-50/70 opacity-55',
                  ]"
                  @click="openFindingDetail(finding)"
                >
                  <td class="px-4 py-2.5 align-middle">
                    <Badge :variant="SEVERITY_META[finding.severity]?.badge ?? 'slate'" class="whitespace-nowrap text-[11px]">
                      <AlertTriangle class="h-3 w-3" />
                      <span>{{ SEVERITY_META[finding.severity]?.label ?? finding.severity }}</span>
                    </Badge>
                  </td>
                  <td class="px-3 py-2.5 align-middle">
                    <div
                      class="truncate font-medium"
                      :class="isFindingInactive(finding) ? 'text-neutral-500 line-through' : 'text-neutral-950'"
                      :title="finding.title"
                    >
                      {{ finding.title }}
                    </div>
                    <div
                      class="mt-0.5 truncate font-mono-code text-xs text-neutral-500"
                      :title="`${finding.entry_point || '未知入口'} · ${finding.auth_method || '未分类'}`"
                    >
                      {{ finding.entry_point || '未知入口' }}
                      <span v-if="finding.auth_method" class="text-neutral-400"> · {{ finding.auth_method }}</span>
                    </div>
                  </td>
                  <td class="px-3 py-2.5 align-middle">
                    <div class="truncate font-medium text-neutral-900" :title="deriveBusinessRisk(finding).headline">
                      {{ deriveBusinessRisk(finding).headline }}
                    </div>
                    <div class="mt-0.5 truncate text-xs text-neutral-500" :title="deriveBusinessRisk(finding).impact">
                      {{ deriveBusinessRisk(finding).impact }}
                    </div>
                  </td>
                  <td class="px-3 py-2.5 text-center align-middle">
                    <span
                      v-if="finding.evidence_ids?.length"
                      class="inline-flex items-center gap-1 rounded-md border border-neutral-300 bg-neutral-100 px-2 py-0.5 font-mono-code text-xs font-medium text-neutral-800 tabular-nums"
                    >
                      {{ finding.evidence_ids.length }}
                    </span>
                    <span v-else class="text-neutral-400">0</span>
                  </td>
                  <td class="px-3 py-2.5 align-middle">
                    <div class="flex flex-wrap items-center gap-1">
                      <Badge
                        :variant="findingStatusMeta(finding).badge"
                        class="whitespace-nowrap text-[11px]"
                      >
                        {{ findingStatusMeta(finding).label }}
                      </Badge>
                      <Badge
                        v-if="isSuspectedDuplicateFinding(finding) && !isFindingInactive(finding)"
                        variant="amber"
                        class="whitespace-nowrap text-[10px]"
                      >
                        疑似重复
                      </Badge>
                    </div>
                  </td>
                  <td class="px-4 py-2.5 text-right align-middle" @click.stop>
                    <div class="flex items-center justify-end gap-1.5">
                      <Button
                        variant="ghost"
                        size="sm"
                        class="h-7 px-2 text-xs"
                        @click="openFindingDetail(finding)"
                      >
                        详情
                      </Button>
                      <Button
                        variant="outline"
                        size="sm"
                        class="h-7 px-2 text-xs"
                        :disabled="retestingId === finding.id"
                        @click="handleRetest(finding)"
                      >
                        <RotateCcw class="h-3 w-3" :class="retestingId === finding.id && 'animate-spin'" />
                        <span>复测</span>
                      </Button>
                      <div class="relative" data-triage-menu>
                        <Button
                          variant="outline"
                          size="sm"
                          class="h-7 px-2 text-xs"
                          :disabled="triagingFindingId === finding.id"
                          @click="triageMenuFindingId = triageMenuFindingId === finding.id ? null : finding.id"
                        >
                          <span>{{ triagingFindingId === finding.id ? '处置中' : '处置' }}</span>
                          <ChevronDown class="h-3 w-3" />
                        </Button>
                        <div
                          v-if="triageMenuFindingId === finding.id"
                          class="absolute right-0 z-30 w-36 rounded-lg border border-neutral-200 bg-white py-1 text-left shadow-lg"
                          :class="
                            paginatedFindings.length > 2 && rowIdx >= paginatedFindings.length - 2
                              ? 'bottom-full mb-1'
                              : 'top-full mt-1'
                          "
                        >
                          <button
                            type="button"
                            class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-800 hover:bg-neutral-100 cursor-pointer"
                            @click="handleTriageFinding(finding, 'duplicate')"
                          >
                            <span>标为重复</span>
                            <span class="font-mono-code text-[10px] text-neutral-400">duplicate</span>
                          </button>
                          <button
                            type="button"
                            class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-800 hover:bg-neutral-100 cursor-pointer"
                            @click="handleTriageFinding(finding, 'false_positive')"
                          >
                            <span>标为误报</span>
                            <span class="font-mono-code text-[10px] text-neutral-400">FP</span>
                          </button>
                          <button
                            type="button"
                            class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-emerald-700 hover:bg-emerald-50 cursor-pointer"
                            @click="handleTriageFinding(finding, 'fixed')"
                          >
                            <span>标为已修复</span>
                            <span class="font-mono-code text-[10px] text-emerald-500">fixed</span>
                          </button>
                          <div class="my-1 border-t border-neutral-100" />
                          <button
                            type="button"
                            class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-700 hover:bg-neutral-100 cursor-pointer"
                            @click="handleTriageFinding(finding, 'open')"
                          >
                            <span>恢复未修复</span>
                            <span class="font-mono-code text-[10px] text-neutral-400">open</span>
                          </button>
                        </div>
                      </div>
                    </div>
                  </td>
                </tr>
              </tbody>
            </Table>
          </div>

          <PaginationBar
            v-if="filteredFindings.length > findingPageSize"
            :page="Math.min(findingPage, findingTotalPages)"
            :page-size="findingPageSize"
            :total="filteredFindings.length"
            @update:page="(p) => (findingPage = p)"
          />
        </template>
      </Card>
    </div>

    <!-- 页签 6：流量录制（带搜索、方法筛选与服务端分页，统一使用 PaginationBar） -->
    <Card v-if="activeTab === 'traffic'" :padded="false" class="overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-2.5 border-b border-neutral-200 bg-white px-4 py-3">
        <div class="flex items-center gap-2">
          <Radio class="h-4 w-4 text-neutral-700" />
          <h2 class="text-sm font-semibold text-neutral-950">任务流量录制</h2>
          <Badge variant="slate" class="font-mono-code text-[11px]">
            {{ trafficFilteredTotal }} / {{ trafficTotal }}
          </Badge>
        </div>

        <div class="flex flex-wrap items-center gap-2 text-xs">
          <div class="relative">
            <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
            <input
              v-model="trafficSearch"
              type="text"
              placeholder="搜索 URL、状态码或正文..."
              class="h-8 w-48 rounded-lg border border-neutral-300 bg-white pl-8 pr-2.5 text-xs text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none"
            />
          </div>
          <Select
            v-model="trafficMethodFilter"
            size="sm"
            class="w-28"
            :options="[
              { value: 'all', label: '全部方法' },
              { value: 'GET', label: 'GET' },
              { value: 'POST', label: 'POST' },
              { value: 'PUT', label: 'PUT' },
              { value: 'DELETE', label: 'DELETE' },
            ]"
          />
          <Select
            :model-value="trafficPageSize"
            size="sm"
            class="w-28 font-mono-code"
            :options="[
              { value: 25, label: '25 条/页' },
              { value: 50, label: '50 条/页' },
              { value: 100, label: '100 条/页' },
            ]"
            @update:model-value="(v) => (trafficPageSize = Number(v))"
          />
        </div>
      </div>

      <div v-if="!paginatedTaskTraffic.length" class="p-6">
        <EmptyState
          :title="trafficTotal ? '未匹配到符合条件的流量记录' : '当前任务暂无录制流量'"
          description="所有经由 Worker 发出的探测请求都会自动携带染色头并脱敏记录。"
        >
          <template #icon>
            <Radio class="h-5 w-5" />
          </template>
        </EmptyState>
      </div>

      <Table v-else class="rounded-none border-0 shadow-none">
        <thead class="border-b border-neutral-200 bg-neutral-100/80 text-xs font-semibold text-neutral-700">
          <tr>
            <th class="px-3.5 py-2.5 font-semibold">时间</th>
            <th class="px-3.5 py-2.5 font-semibold">方法</th>
            <th class="px-3.5 py-2.5 font-semibold">目标 URL</th>
            <th class="px-3.5 py-2.5 font-semibold">状态码</th>
            <th class="px-3.5 py-2.5 font-semibold">耗时</th>
            <th class="px-3.5 py-2.5 font-semibold">染色标识</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-neutral-200 bg-white text-xs">
          <tr
            v-for="rec in paginatedTaskTraffic"
            :key="rec.id"
            class="cursor-pointer transition-colors hover:bg-neutral-50"
            @click="openTrafficRecord(rec)"
          >
            <td class="px-3.5 py-2.5 font-mono-code text-xs text-neutral-500">{{ formatTime(rec.created_at) }}</td>
            <td class="px-3.5 py-2.5">
              <Badge variant="cyan" class="font-mono-code text-[11px]">{{ rec.method }}</Badge>
            </td>
            <td class="max-w-md truncate px-3.5 py-2.5 font-mono-code text-neutral-900">{{ rec.url }}</td>
            <td class="px-3.5 py-2.5">
              <Badge
                :variant="rec.status_code >= 200 && rec.status_code < 300 ? 'emerald' : rec.status_code === 429 || rec.status_code === 403 ? 'amber' : 'coral'"
                class="font-mono-code text-[11px]"
              >
                {{ rec.status_code }}
              </Badge>
            </td>
            <td class="px-3.5 py-2.5 font-mono-code text-neutral-600 tabular-nums">{{ rec.latency_ms }} ms</td>
            <td class="px-3.5 py-2.5">
              <Badge variant="emerald" class="text-[11px]">
                <Tag class="h-3 w-3" />
                <span>{{ rec.dye_header || 'X-GatePilot-Dye' }}</span>
              </Badge>
            </td>
          </tr>
        </tbody>
      </Table>

      <!-- 流量服务端分页栏 -->
      <PaginationBar
        v-if="trafficFilteredTotal > 0"
        :page="Math.min(trafficPage, trafficTotalPages)"
        :page-size="trafficPageSize"
        :total="trafficFilteredTotal"
        :loading="loading"
        @update:page="(p) => (trafficPage = p)"
      />
    </Card>

    <!-- 页签：远程浏览器只读观察（切走即卸载断流，按需开启 CDP Screencast） -->
    <div v-if="activeTab === 'browser'">
      <TaskBrowserViewer :task-id="props.taskId" />
    </div>

    <!-- 页签 2：Agent 指挥台（ARTEX 风格：主控可交互 + Planner 轮次轨迹 + 各 Worker 独立轨迹） -->
    <div v-if="activeTab === 'mainagent'">
      <TaskAgentsConsole
        :task-id="props.taskId"
        :task="task"
        :chat-messages="chatMessages"
        :activities="activities"
        :intents="intents"
        :todos="todos"
        @updated="handleMainAgentUpdated"
        @open-side-question="sideQuestionOpen = true"
        @inspect-execution="openExecutionDetail"
        @feedback="(msg) => { errorMsg = ''; feedbackMsg = msg }"
        @error="(msg) => { feedbackMsg = ''; errorMsg = msg }"
      />
    </div>

    <TrafficReplayDrawer
      :open="drawerOpen"
      :record="selectedTraffic"
      @close="drawerOpen = false"
    />

    <TaskSideQuestionDrawer
      :open="sideQuestionOpen"
      :task-id="props.taskId"
      :task-name="task?.name"
      @close="sideQuestionOpen = false"
    />

    <!-- 战况播报右侧详情抽屉 -->
    <div
      v-if="selectedBroadcast"
      class="fixed inset-0 z-50 flex justify-end bg-neutral-900/35 backdrop-blur-[2px]"
      @click.self="selectedBroadcast = null"
    >
      <div class="flex h-full w-full max-w-xl flex-col border-l border-neutral-200 bg-white shadow-[-16px_0_48px_rgba(9,9,11,0.14)]">
        <div class="flex items-start justify-between gap-3 border-b border-neutral-200 bg-white px-5 py-3.5">
          <div class="min-w-0 space-y-1.5">
            <div class="flex flex-wrap items-center gap-1.5">
              <Badge :variant="BROADCAST_LEVEL_META[selectedBroadcast.level]?.badge ?? 'cyan'">
                {{ BROADCAST_LEVEL_META[selectedBroadcast.level]?.label ?? selectedBroadcast.level }}
              </Badge>
              <Badge variant="slate" class="text-[11px]">
                {{ BROADCAST_CATEGORY_META[selectedBroadcast.category] ?? selectedBroadcast.category }}
              </Badge>
              <Badge v-if="selectedBroadcast.worker" variant="outline" class="font-mono-code text-[11px]">
                {{ selectedBroadcast.worker }}
              </Badge>
            </div>
            <div class="font-mono-code text-xs text-neutral-500">
              时间：{{ formatTime(selectedBroadcast.created_at) }}
              <span v-if="selectedBroadcastIndex >= 0" class="ml-2 text-neutral-500">
                (第 {{ selectedBroadcastIndex + 1 }} / {{ filteredBroadcasts.length }} 条)
              </span>
            </div>
          </div>

          <div class="flex shrink-0 items-center gap-1">
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2"
              title="上一条"
              :disabled="selectedBroadcastIndex <= 0"
              @click="stepBroadcastDetail(-1)"
            >
              <ChevronLeft class="h-3.5 w-3.5" />
            </Button>
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2"
              title="下一条"
              :disabled="selectedBroadcastIndex < 0 || selectedBroadcastIndex >= filteredBroadcasts.length - 1"
              @click="stepBroadcastDetail(1)"
            >
              <ChevronRight class="h-3.5 w-3.5" />
            </Button>
            <Button variant="ghost" size="sm" class="h-7 w-7 p-0" title="关闭" @click="selectedBroadcast = null">
              <X class="h-4 w-4" />
            </Button>
          </div>
        </div>

        <div class="flex-1 space-y-4 overflow-y-auto bg-neutral-50/50 p-5">
          <h3 class="text-sm font-semibold leading-snug text-neutral-950">
            {{ selectedBroadcast.title }}
          </h3>
          <div
            v-if="selectedBroadcast.detail"
            class="rounded-xl border border-neutral-200 bg-white p-4"
          >
            <MarkdownContent :content="selectedBroadcast.detail" />
          </div>
          <div v-else class="text-xs text-neutral-500">暂无更多详情内容。</div>
        </div>
      </div>
    </div>

    <!-- 执行过程右侧详情抽屉（工具入参/返回结果 或 Planner 思考完整正文） -->
    <div
      v-if="selectedExecution"
      class="fixed inset-0 z-50 flex justify-end bg-neutral-900/35 backdrop-blur-[2px]"
      @click.self="selectedExecution = null"
    >
      <div class="flex h-full w-full max-w-2xl flex-col border-l border-neutral-200 bg-white shadow-[-16px_0_48px_rgba(9,9,11,0.14)]">
        <!-- 抽屉头部 -->
        <div class="flex items-start justify-between gap-3 border-b border-neutral-200 bg-white px-5 py-3.5">
          <div class="min-w-0 space-y-1.5">
            <div class="flex flex-wrap items-center gap-2">
              <Badge
                :variant="
                  selectedExecution.type === 'planner_think'
                    ? 'cyan'
                    : isToolOk(selectedExecution)
                      ? 'emerald'
                      : 'coral'
                "
              >
                {{
                  selectedExecution.type === 'planner_think'
                    ? 'Planner 思考'
                    : isToolOk(selectedExecution)
                      ? '工具执行 · 成功'
                      : '工具执行 · 失败'
                }}
              </Badge>
              <span
                v-if="getToolName(selectedExecution)"
                class="rounded-md border border-neutral-300 bg-neutral-100 px-2 py-0.5 font-mono-code text-xs font-semibold text-neutral-900"
              >
                {{ getToolName(selectedExecution) }}
              </span>
              <Badge v-if="selectedExecution.worker || selectedExecution.actor" variant="outline" class="font-mono-code text-[11px]">
                {{ selectedExecution.worker || selectedExecution.actor }}
              </Badge>
              <Badge
                v-if="selectedExecution.type === 'worker_tool_result' && getToolDurationMs(selectedExecution) !== null"
                variant="slate"
                class="font-mono-code text-[11px]"
              >
                {{ getToolDurationMs(selectedExecution) }} ms
              </Badge>
            </div>
            <div class="font-mono-code text-xs text-neutral-500">
              时间：{{ formatTime(selectedExecution.created_at) }}
              <span v-if="selectedExecutionIndex >= 0" class="ml-2 text-neutral-500">
                (第 {{ selectedExecutionIndex + 1 }} / {{ activeExecutionList.length }} 条)
              </span>
            </div>
          </div>

          <div class="flex shrink-0 items-center gap-1">
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2"
              title="上一条"
              :disabled="selectedExecutionIndex <= 0"
              @click="stepExecutionDetail(-1)"
            >
              <ChevronLeft class="h-3.5 w-3.5" />
            </Button>
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2"
              title="下一条"
              :disabled="selectedExecutionIndex < 0 || selectedExecutionIndex >= activeExecutionList.length - 1"
              @click="stepExecutionDetail(1)"
            >
              <ChevronRight class="h-3.5 w-3.5" />
            </Button>
            <Button variant="ghost" size="sm" class="h-7 w-7 p-0" title="关闭" @click="selectedExecution = null">
              <X class="h-4 w-4" />
            </Button>
          </div>
        </div>

        <!-- 抽屉内容区 -->
        <div class="flex-1 space-y-4 overflow-y-auto bg-neutral-50/50 p-5">
          <template v-if="selectedExecution.type === 'worker_tool_result'">
            <!-- 调用参数 -->
            <div class="space-y-1.5">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs font-semibold text-neutral-950">调用参数（Arguments）</span>
                <Button
                  v-if="getToolArguments(selectedExecution)"
                  variant="ghost"
                  size="sm"
                  class="h-7 px-2 text-xs text-neutral-600 hover:text-neutral-950"
                  @click="copyExecutionText('args', formatPrettyText(getToolArguments(selectedExecution)))"
                >
                  <Check v-if="copiedField === 'args'" class="h-3 w-3 text-emerald-600" />
                  <Copy v-else class="h-3 w-3" />
                  <span>{{ copiedField === 'args' ? '已复制' : '复制' }}</span>
                </Button>
              </div>
              <pre class="max-h-72 overflow-auto rounded-xl border border-neutral-200 bg-neutral-50 p-3.5 font-mono-code text-xs leading-relaxed text-neutral-900 whitespace-pre-wrap break-all">{{ formatPrettyText(getToolArguments(selectedExecution)) || '（无入参）' }}</pre>
            </div>

            <!-- 返回结果 -->
            <div class="space-y-1.5">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs font-semibold text-neutral-950">返回结果（Result）</span>
                <Button
                  v-if="getToolResultPreview(selectedExecution)"
                  variant="ghost"
                  size="sm"
                  class="h-7 px-2 text-xs text-neutral-600 hover:text-neutral-950"
                  @click="copyExecutionText('result', formatPrettyText(getToolResultPreview(selectedExecution)))"
                >
                  <Check v-if="copiedField === 'result'" class="h-3 w-3 text-emerald-600" />
                  <Copy v-else class="h-3 w-3" />
                  <span>{{ copiedField === 'result' ? '已复制' : '复制' }}</span>
                </Button>
              </div>
              <pre class="max-h-[28rem] overflow-auto rounded-xl border border-neutral-200 bg-neutral-50 p-3.5 font-mono-code text-xs leading-relaxed text-neutral-900 whitespace-pre-wrap break-all">{{ formatPrettyText(getToolResultPreview(selectedExecution)) || '（无输出内容）' }}</pre>
            </div>
          </template>

          <template v-else>
            <div class="space-y-2">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs font-semibold text-neutral-950">Planner 规划思考正文</span>
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-7 px-2 text-xs text-neutral-600 hover:text-neutral-950"
                  @click="copyExecutionText('think', selectedExecution.summary || selectedExecution.detail || selectedExecution.title)"
                >
                  <Check v-if="copiedField === 'think'" class="h-3 w-3 text-emerald-600" />
                  <Copy v-else class="h-3 w-3" />
                  <span>{{ copiedField === 'think' ? '已复制' : '复制' }}</span>
                </Button>
              </div>
              <div class="rounded-xl border border-neutral-200 bg-white p-4">
                <MarkdownContent :content="selectedExecution.summary || selectedExecution.detail || selectedExecution.title" />
              </div>
            </div>
          </template>
        </div>
      </div>
    </div>

    <!-- 发现短板右侧详情抽屉（保持 z-50 低于 Drawer.vue 的 z-[70]，确保点击流量证据可正常弹出 TrafficReplayDrawer） -->
    <div
      v-if="selectedFinding"
      class="fixed inset-0 z-50 flex justify-end bg-neutral-900/35 backdrop-blur-[2px]"
      @click.self="selectedFinding = null"
    >
      <div class="flex h-full w-full max-w-2xl flex-col border-l border-neutral-200 bg-white shadow-[-16px_0_48px_rgba(9,9,11,0.16)]">
        <!-- 抽屉顶栏 -->
        <div class="border-b border-neutral-200 bg-white px-6 py-4 space-y-3">
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0 space-y-1.5">
              <div class="flex flex-wrap items-center gap-2">
                <Badge :variant="SEVERITY_META[selectedFinding.severity]?.badge ?? 'slate'">
                  <AlertTriangle class="h-3 w-3" />
                  <span>{{ SEVERITY_META[selectedFinding.severity]?.label ?? selectedFinding.severity }}</span>
                </Badge>
                <Badge
                  v-if="selectedFinding.retest_status && selectedFinding.retest_status !== 'none'"
                  :variant="RETEST_STATUS_META[selectedFinding.retest_status]?.badge ?? 'slate'"
                >
                  复测：{{ RETEST_STATUS_META[selectedFinding.retest_status]?.label ?? selectedFinding.retest_status }}
                </Badge>
                <span v-if="selectedFindingIndex >= 0" class="font-mono-code text-xs text-neutral-500">
                  第 {{ selectedFindingIndex + 1 }} / {{ filteredFindings.length }} 条
                </span>
              </div>
              <h3 class="text-base font-semibold leading-snug text-neutral-950">{{ selectedFinding.title }}</h3>
            </div>

            <div class="flex shrink-0 items-center gap-1">
              <Button
                variant="outline"
                size="sm"
                class="h-7 px-2"
                title="上一条"
                :disabled="selectedFindingIndex <= 0"
                @click="stepFindingDetail(-1)"
              >
                <ChevronLeft class="h-3.5 w-3.5" />
              </Button>
              <Button
                variant="outline"
                size="sm"
                class="h-7 px-2"
                title="下一条"
                :disabled="selectedFindingIndex < 0 || selectedFindingIndex >= filteredFindings.length - 1"
                @click="stepFindingDetail(1)"
              >
                <ChevronRight class="h-3.5 w-3.5" />
              </Button>
              <Button variant="ghost" size="sm" class="h-7 w-7 p-0" title="关闭" @click="selectedFinding = null">
                <X class="h-4 w-4" />
              </Button>
            </div>
          </div>

          <!-- 结构化元信息条 -->
          <div class="grid grid-cols-3 gap-2 rounded-lg border border-neutral-200 bg-neutral-50 px-3 py-2 text-xs">
            <div class="min-w-0">
              <div class="text-[11px] text-neutral-500">受影响入口</div>
              <div class="mt-0.5 truncate font-mono-code font-medium text-neutral-950" :title="selectedFinding.entry_point">
                {{ selectedFinding.entry_point || '未知入口' }}
              </div>
            </div>
            <div class="min-w-0">
              <div class="text-[11px] text-neutral-500">认证 / 交互方式</div>
              <div class="mt-0.5 truncate text-neutral-800">{{ selectedFinding.auth_method || '未分类' }}</div>
            </div>
            <div class="min-w-0">
              <div class="text-[11px] text-neutral-500">短板编号</div>
              <div class="mt-0.5 truncate font-mono-code text-neutral-600">{{ selectedFinding.id }}</div>
            </div>
          </div>
        </div>

        <!-- 抽屉主体 -->
        <div class="flex-1 space-y-5 overflow-y-auto bg-neutral-50/50 px-6 py-5">
          <!-- 01. 业务风险与潜在损失 -->
          <section class="space-y-2">
            <div class="flex items-center gap-2 text-xs font-semibold tracking-wide text-neutral-950">
              <span class="font-mono-code text-[11px] text-neutral-500">01</span>
              <span>业务风险与潜在损失</span>
            </div>
            <div class="rounded-xl border border-amber-300 bg-amber-50/60 p-4 space-y-1.5">
              <div class="text-sm font-semibold text-amber-900">
                {{ deriveBusinessRisk(selectedFinding).headline }}
              </div>
              <p class="text-xs leading-relaxed text-neutral-800">
                {{ deriveBusinessRisk(selectedFinding).impact }}
              </p>
            </div>
          </section>

          <!-- 02. 技术成因分析 -->
          <section class="space-y-2">
            <div class="flex items-center gap-2 text-xs font-semibold tracking-wide text-neutral-950">
              <span class="font-mono-code text-[11px] text-neutral-500">02</span>
              <span>技术成因分析</span>
            </div>
            <div class="rounded-xl border border-neutral-200 bg-white p-4">
              <MarkdownContent :content="parsedSelectedFinding.technicalCause" />
            </div>
          </section>

          <!-- 03. 复现与验证步骤 -->
          <section v-if="parsedSelectedFinding.reproSteps.length" class="space-y-2">
            <div class="flex items-center justify-between">
              <div class="flex items-center gap-2 text-xs font-semibold tracking-wide text-neutral-950">
                <span class="font-mono-code text-[11px] text-neutral-500">03</span>
                <span>复现与验证步骤</span>
              </div>
              <span class="font-mono-code text-xs text-neutral-500">
                共 {{ parsedSelectedFinding.reproSteps.length }} 步
              </span>
            </div>
            <div class="space-y-2 rounded-xl border border-neutral-200 bg-white p-4">
              <div
                v-for="(step, idx) in parsedSelectedFinding.reproSteps"
                :key="idx"
                class="flex items-start gap-3 rounded-lg border border-neutral-200 bg-neutral-50 p-3"
              >
                <span class="mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-neutral-950 font-mono-code text-[11px] font-semibold text-white">
                  {{ idx + 1 }}
                </span>
                <div class="min-w-0 flex-1 space-y-2">
                  <p class="break-words text-xs leading-relaxed text-neutral-900">{{ step.text }}</p>
                  <div v-if="step.trafficIds.length" class="flex flex-wrap gap-1.5">
                    <button
                      v-for="tid in step.trafficIds"
                      :key="tid"
                      type="button"
                      class="inline-flex items-center gap-1 rounded-md border border-neutral-300 bg-white px-2 py-0.5 font-mono-code text-[11px] text-neutral-800 transition-colors hover:border-neutral-950 hover:bg-neutral-950 hover:text-white cursor-pointer"
                      @click="openTrafficById(tid)"
                    >
                      <ExternalLink class="h-3 w-3" />
                      <span>查看流量 {{ tid }}</span>
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </section>

          <!-- 04. 修复建议 -->
          <section class="space-y-2">
            <div class="flex items-center gap-2 text-xs font-semibold tracking-wide text-neutral-950">
              <span class="font-mono-code text-[11px] text-neutral-500">{{ parsedSelectedFinding.reproSteps.length ? '04' : '03' }}</span>
              <span>修复建议</span>
            </div>
            <div class="rounded-xl border border-emerald-300 bg-emerald-50/50 p-4">
              <MarkdownContent :content="selectedFinding.remediation || '请补充服务端频控与校验闭环。'" />
            </div>
          </section>

          <!-- 05. 关联染色流量证据与复测 -->
          <section class="space-y-2.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex items-center gap-2 text-xs font-semibold tracking-wide text-neutral-950">
                <span class="font-mono-code text-[11px] text-neutral-500">{{ parsedSelectedFinding.reproSteps.length ? '05' : '04' }}</span>
                <span>染色流量证据（{{ selectedFinding.evidence_ids?.length || 0 }} 条）</span>
              </div>
              <Button
                variant="primary"
                size="sm"
                :disabled="retestingId === selectedFinding.id"
                @click="handleRetest(selectedFinding)"
              >
                <RotateCcw class="h-3.5 w-3.5" :class="retestingId === selectedFinding.id && 'animate-spin'" />
                <span>{{ retestingId === selectedFinding.id ? '复测发起中...' : '发起一键复测' }}</span>
              </Button>
            </div>

            <div class="rounded-xl border border-neutral-200 bg-white p-4 space-y-3">
              <template v-if="selectedFinding.evidence_ids?.length">
                <div class="grid grid-cols-2 gap-2 sm:grid-cols-3">
                  <button
                    v-for="(eid, i) in (showAllEvidence ? selectedFinding.evidence_ids : selectedFinding.evidence_ids.slice(0, 6))"
                    :key="eid"
                    type="button"
                    class="flex items-center justify-between gap-1.5 rounded-lg border border-neutral-200 bg-neutral-50 px-2.5 py-2 text-left font-mono-code text-xs text-neutral-900 transition-colors hover:border-neutral-950 hover:bg-neutral-950 hover:text-white cursor-pointer"
                    :title="`点击查看完整脱敏报文：${eid}`"
                    @click="openTrafficById(eid)"
                  >
                    <span class="truncate">#{{ i + 1 }} {{ eid.slice(0, 12) }}</span>
                    <ExternalLink class="h-3 w-3 shrink-0 opacity-70" />
                  </button>
                </div>
                <button
                  v-if="selectedFinding.evidence_ids.length > 6"
                  type="button"
                  class="text-xs font-medium text-neutral-800 hover:text-neutral-950 hover:underline cursor-pointer"
                  @click="showAllEvidence = !showAllEvidence"
                >
                  {{ showAllEvidence ? '收起部分证据' : `展开全部 ${selectedFinding.evidence_ids.length} 条流量证据` }}
                </button>
              </template>
              <div v-else class="text-xs text-neutral-500">暂未关联具体录制流量 ID。</div>

              <div v-if="selectedFinding.retest_note" class="rounded-lg border border-neutral-200 bg-neutral-50 px-3 py-2 text-xs text-neutral-700">
                最近复测记录（{{ formatTime(selectedFinding.retested_at) }}）：{{ selectedFinding.retest_note }}
              </div>
            </div>
          </section>
        </div>
      </div>
    </div>

    <DeleteTaskModal
      :open="deleteModalOpen"
      :tasks="task ? [task] : []"
      @close="deleteModalOpen = false"
      @deleted="(payload) => emit('deleted', payload)"
    />
  </div>
</template>
