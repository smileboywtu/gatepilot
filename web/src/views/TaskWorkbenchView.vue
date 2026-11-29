<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { VueFlow, type Edge as FlowEdge, type Node as FlowNode } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import {
  AlertTriangle,
  ArrowLeft,
  CheckCircle2,
  ChevronDown,
  Circle,
  Clock,
  Cpu,
  Download,
  ExternalLink,
  FileJson,
  FileText,
  GitBranch,
  Globe,
  Info,
  Link2,
  ListTodo,
  Loader2,
  MessageCircleQuestion,
  Network,
  Pause,
  Play,
  Radio,
  RefreshCw,
  RotateCcw,
  Shield,
  ShieldAlert,
  Sparkles,
  Square,
  Tag,
  Target,
  Terminal,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Tabs, { type TabItem } from '@/components/ui/Tabs.vue'
import Table from '@/components/ui/Table.vue'
import TaskExplorationGraph from '@/components/TaskExplorationGraph.vue'
import TrafficReplayDrawer from '@/components/TrafficReplayDrawer.vue'
import TaskSideQuestionDrawer from '@/components/TaskSideQuestionDrawer.vue'
import TaskGoalsConstraintsPanel from '@/components/TaskGoalsConstraintsPanel.vue'
import TaskApprovalsPanel from '@/components/TaskApprovalsPanel.vue'
import TaskMainAgentChat from '@/components/TaskMainAgentChat.vue'
import {
  getAssetGraph,
  getTask,
  getTaskFindings,
  getTaskGoals,
  getTaskGraph,
  getTaskReport,
  listTaskApprovals,
  listTaskChat,
  listTraffic,
  pauseTask,
  resumeTask,
  retestFinding,
  startTask,
  stopTask,
  subscribeTaskEvents,
  updateTaskInterceptMode,
} from '@/api/client'
import {
  BROADCAST_CATEGORY_META,
  BROADCAST_LEVEL_META,
  EVENT_TYPE_META,
  INTERCEPT_MODE_META,
  RETEST_STATUS_META,
  SEVERITY_META,
  TASK_STATUS_META,
  TERMINAL_REASON_META,
  TODO_STATUS_META,
} from '@/api/fallbackData'
import { downloadTextFile, formatTime } from '@/lib/utils'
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
  Task,
  TaskGraphResponse,
  TestTemplate,
  TodoItem,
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

const props = defineProps<{
  taskId: string
  templates: TestTemplate[]
  initialTab?: WorkbenchTab
}>()

const emit = defineEmits<{
  back: []
}>()

const activeTab = ref<WorkbenchTab>(props.initialTab || 'mainagent')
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
const trafficRecords = ref<TrafficRecord[]>([])

// 两层目标与红线约束、高危拦截审批、MainAgent 主控对话
const goals = ref<GoalItem[]>([])
const constraints = ref<ConstraintItem[]>([])
const approvals = ref<ApprovalRecord[]>([])
const interceptMode = ref<InterceptMode>('off')
const updatingIntercept = ref(false)
const chatMessages = ref<ChatMessage[]>([])

const sseConnected = ref(false)
const workerFilter = ref('all')
const typeFilter = ref('all')
const toolFilter = ref('all')
const broadcastLevelFilter = ref<'all' | BroadcastLevel>('all')

const retestingId = ref<string | null>(null)

const selectedTraffic = ref<TrafficRecord | null>(null)
const drawerOpen = ref(false)
const sideQuestionOpen = ref(false)
const exportMenuOpen = ref(false)
const exportMenuRef = ref<HTMLElement | null>(null)

const nowTs = ref(Date.now())
let clockTimer: ReturnType<typeof setInterval> | null = null
let unsubscribeSSE: (() => void) | null = null

const pendingApprovalsCount = computed(
  () => approvals.value.filter((a) => a.status === 'pending').length,
)

const todoProgress = computed(() => {
  const total = todos.value.length
  if (!total) return { total: 0, done: 0, inProgress: 0, pending: 0, blocked: 0, percent: 0 }
  const done = todos.value.filter((t) => t.status === 'done').length
  const inProgress = todos.value.filter((t) => t.status === 'in_progress').length
  const blocked = todos.value.filter((t) => t.status === 'blocked').length
  const pending = total - done - inProgress - blocked
  return { total, done, inProgress, pending, blocked, percent: Math.round((done / total) * 100) }
})

const tabs = computed<TabItem[]>(() => [
  {
    id: 'mainagent',
    label: '主控指挥',
    badge: chatMessages.value.length,
  },
  { id: 'broadcast', label: '播报板', badge: broadcasts.value.length },
  { id: 'goals', label: '目标约束', badge: goals.value.length + constraints.value.length },
  {
    id: 'approvals',
    label: '拦截审批',
    badge: pendingApprovalsCount.value > 0 ? pendingApprovalsCount.value : approvals.value.length,
    badgeAlert: pendingApprovalsCount.value > 0,
  },
  { id: 'execution', label: '执行过程', badge: activities.value.length },
  {
    id: 'todos',
    label: '规划清单',
    badge: todoProgress.value.total ? `${todoProgress.value.done}/${todoProgress.value.total}` : 0,
  },
  { id: 'graph', label: '探索链路', badge: graphData.value.nodes.length },
  { id: 'findings', label: '发现复测', badge: findings.value.length },
  { id: 'traffic', label: '流量录制', badge: trafficRecords.value.length },
])

const primaryObjectiveText = computed(() => {
  const primaryGoal = goals.value.find((g) => g.is_primary)
  return primaryGoal?.text || task.value?.primary_objective || '围绕目标系统注册入口开展木桶短板串联突破评估'
})

const recentBroadcasts = computed(() => broadcasts.value.slice(0, 5))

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
  return `${elapsedStr}/${t.timeout_minutes ?? 30}m`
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
  if (broadcastLevelFilter.value === 'all') return broadcasts.value
  return broadcasts.value.filter((b) => b.level === broadcastLevelFilter.value)
})

const availableWorkers = computed(() => {
  const set = new Set<string>()
  for (const act of activities.value) {
    const w = act.worker || act.actor
    if (w) set.add(w)
  }
  return Array.from(set)
})

const availableTools = computed(() => {
  const set = new Set<string>()
  for (const act of activities.value) {
    if (act.tool_name) set.add(act.tool_name)
  }
  return Array.from(set)
})

const filteredActivities = computed(() =>
  activities.value.filter((act) => {
    if (typeFilter.value !== 'all' && act.type !== typeFilter.value) return false
    if (workerFilter.value !== 'all') {
      const w = act.worker || act.actor || ''
      if (w !== workerFilter.value) return false
    }
    if (toolFilter.value !== 'all' && act.tool_name !== toolFilter.value) return false
    return true
  }),
)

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

const taskAssetFlowNodes = computed<FlowNode[]>(() => {
  const { domains, urls } = taskScopedAssets.value
  const flowList: FlowNode[] = []

  // 左列：域名节点
  domains.forEach((dom, idx) => {
    const isSelected = selectedTaskAssetId.value === dom.id
    flowList.push({
      id: dom.id,
      position: { x: 44, y: idx * 108 + 44 },
      data: {
        label: `[域名] ${dom.domain} (${dom.testedCount}/${dom.urlCount})`,
      },
      style: {
        background: 'rgba(6, 182, 212, 0.14)',
        border: `${isSelected ? '2px' : '1px'} solid #06B6D4`,
        borderRadius: '12px',
        color: '#F1F5F9',
        fontSize: '12px',
        padding: '10px 14px',
        width: '240px',
        boxShadow: isSelected
          ? '0 0 0 3px rgba(6, 182, 212, 0.35), 0 10px 22px rgba(2,6,23,0.75)'
          : '0 8px 20px rgba(2,6,23,0.6)',
      },
    })
  })

  // 右列：URL 节点（发现短板 coral > 已测 emerald > 待测 amber）
  urls.forEach((u, idx) => {
    const isSelected = selectedTaskAssetId.value === u.id
    const hasFinding = u.linkedFindings.length > 0
    const borderColor = hasFinding ? '#EF4444' : u.tested ? '#10B981' : '#F59E0B'
    const bgColor = hasFinding
      ? 'rgba(239, 68, 68, 0.18)'
      : u.tested
        ? 'rgba(16, 185, 129, 0.16)'
        : 'rgba(245, 158, 11, 0.12)'
    const statusTag = hasFinding ? '短板' : u.tested ? '已测' : '待测'
    const methodPrefix = u.method ? `${u.method} ` : ''
    const displayText = u.url.replace(/^https?:\/\/[^/]+/i, '') || u.url

    flowList.push({
      id: u.id,
      position: { x: 390, y: idx * 96 + 44 },
      data: {
        label: `[${statusTag}] ${methodPrefix}${displayText}`,
      },
      style: {
        background: bgColor,
        border: `${isSelected || hasFinding || u.tested ? '2px' : '1px'} solid ${borderColor}`,
        borderRadius: '12px',
        color: '#F1F5F9',
        fontSize: '12px',
        padding: '10px 14px',
        width: '280px',
        boxShadow: isSelected
          ? `0 0 0 3px ${borderColor}55, 0 12px 24px rgba(2,6,23,0.8)`
          : hasFinding
            ? '0 0 18px rgba(239, 68, 68, 0.25)'
            : u.tested
              ? '0 0 16px rgba(16, 185, 129, 0.18)'
              : '0 8px 20px rgba(2,6,23,0.6)',
      },
    })
  })

  return flowList
})

const taskAssetFlowEdges = computed<FlowEdge[]>(() =>
  taskScopedAssets.value.urls.map((u) => {
    const hasFinding = u.linkedFindings.length > 0
    return {
      id: `edge-${u.domainNodeId}-${u.id}`,
      source: u.domainNodeId,
      target: u.id,
      label: hasFinding ? '短板入口' : '暴露',
      animated: hasFinding,
      style: {
        stroke: hasFinding ? '#EF4444' : u.tested ? '#10B981' : '#475569',
        strokeWidth: hasFinding ? 2 : 1.5,
      },
    }
  }),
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
    const [detail, graph, findingList, traffic, goalsRes, approvalsRes, chatList, globalAssets] = await Promise.all([
      getTask(props.taskId),
      getTaskGraph(props.taskId).catch(() => ({ nodes: [], edges: [], anchors: [] })),
      getTaskFindings(props.taskId).catch(() => []),
      listTraffic(props.taskId).catch(() => []),
      getTaskGoals(props.taskId).catch(() => ({ goals: [], constraints: [] })),
      listTaskApprovals(props.taskId).catch(() => ({ approvals: [], intercept_mode: 'off' as InterceptMode })),
      listTaskChat(props.taskId).catch(() => []),
      getAssetGraph().catch(() => ({ nodes: [], edges: [] })),
    ])
    task.value = detail.task
    todos.value = detail.todos || []
    intents.value = detail.intents || []
    activities.value = detail.activities || []
    broadcasts.value = [...(detail.broadcasts || [])].sort(
      (a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime(),
    )
    graphData.value = graph
    findings.value = findingList.length ? findingList : detail.findings || []
    trafficRecords.value = traffic
    goals.value = goalsRes.goals
    constraints.value = goalsRes.constraints
    approvals.value = approvalsRes.approvals
    interceptMode.value = (detail.task?.intercept_mode || approvalsRes.intercept_mode || 'off') as InterceptMode
    chatMessages.value = chatList
    assetGraphNodes.value = globalAssets.nodes
    assetGraphEdges.value = globalAssets.edges
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载任务详情失败'
  } finally {
    loading.value = false
  }
}

async function refreshTaskSummary() {
  try {
    const detail = await getTask(props.taskId)
    task.value = detail.task
    todos.value = detail.todos || todos.value
    intents.value = detail.intents || intents.value
    if (detail.broadcasts?.length) {
      broadcasts.value = [...detail.broadcasts].sort(
        (a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime(),
      )
    }
  } catch {
    // 忽略后台增量刷新失败
  }
}

async function refreshGraphAndFindings() {
  const [graph, findingList, traffic, globalAssets] = await Promise.all([
    getTaskGraph(props.taskId).catch(() => graphData.value),
    getTaskFindings(props.taskId).catch(() => findings.value),
    listTraffic(props.taskId).catch(() => trafficRecords.value),
    getAssetGraph().catch(() => ({ nodes: assetGraphNodes.value, edges: assetGraphEdges.value })),
  ])
  graphData.value = graph
  findings.value = findingList
  trafficRecords.value = traffic
  assetGraphNodes.value = globalAssets.nodes
  assetGraphEdges.value = globalAssets.edges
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
          refreshTaskSummary()
        }
      }
      if (!activities.value.some((a) => a.id === event.id)) {
        activities.value = [event, ...activities.value].slice(0, 300)
      }
      if (event.type === 'todo_updated' || event.type === 'task_status') {
        refreshTaskSummary()
      }
      if (
        event.type === 'graph_updated' ||
        event.type === 'finding_created' ||
        event.type === 'worker_tool_result'
      ) {
        refreshGraphAndFindings()
      }
      if (event.type === 'approval_required' || event.type === 'approval_decided') {
        refreshApprovals()
      }
      if (event.type === 'goal_updated' || event.type === 'constraint_updated') {
        refreshGoalsAndConstraints()
      }
      if (event.type === 'mainagent_chat') {
        refreshChat()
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
    await loadAll()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '执行任务控制操作失败'
  } finally {
    actionBusy.value = false
  }
}

async function handleExport(format: 'markdown' | 'json') {
  exportMenuOpen.value = false
  errorMsg.value = ''
  try {
    const content = await getTaskReport(props.taskId, format)
    const ext = format === 'markdown' ? 'md' : 'json'
    const mime = format === 'markdown' ? 'text/markdown;charset=utf-8' : 'application/json;charset=utf-8'
    downloadTextFile(`gatepilot-report-${props.taskId}.${ext}`, content, mime)
    feedbackMsg.value = `已导出 ${format === 'markdown' ? 'Markdown' : 'JSON'} 评估报告`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '导出报告失败'
  }
}

function handleDocumentClick(e: MouseEvent) {
  if (!exportMenuOpen.value) return
  if (exportMenuRef.value && !exportMenuRef.value.contains(e.target as Node)) {
    exportMenuOpen.value = false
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

function openTrafficById(trafficId: string) {
  const found = trafficRecords.value.find((r) => r.id === trafficId)
  if (found) {
    openTrafficRecord(found)
  } else {
    activeTab.value = 'traffic'
  }
}

onMounted(() => {
  loadAll()
  connectSSE()
  document.addEventListener('click', handleDocumentClick)
  clockTimer = setInterval(() => {
    nowTs.value = Date.now()
  }, 1000)
})

watch(
  () => props.taskId,
  () => {
    selectedTaskAssetId.value = null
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
  unsubscribeSSE?.()
  document.removeEventListener('click', handleDocumentClick)
  if (clockTimer) clearInterval(clockTimer)
})
</script>

<template>
  <div class="space-y-4">
    <!-- 严格单行紧凑顶栏（1280px+ 无需横向滚动） -->
    <div
      class="flex items-center justify-between gap-2 rounded-xl border border-[#1E293B] bg-[#0F172A]/90 px-3 py-2"
    >
      <!-- 左侧：返回 + 任务名 + 目标 URL 简写 + 状态徽章 + 终止原因 -->
      <div class="flex min-w-0 flex-1 items-center gap-2">
        <Button variant="ghost" size="sm" class="shrink-0 px-2" title="返回任务列表" @click="emit('back')">
          <ArrowLeft class="h-4 w-4" />
          <span class="hidden md:inline">返回</span>
        </Button>

        <span class="h-4 w-px shrink-0 bg-[#1E293B]" />

        <h1 class="max-w-[160px] shrink-0 truncate text-sm font-semibold text-slate-100 xl:max-w-[210px] 2xl:max-w-[260px]" :title="task?.name">
          {{ task?.name || '加载中...' }}
        </h1>

        <span
          v-if="shortTargetUrl"
          class="hidden max-w-[160px] truncate rounded bg-[#020617] px-2 py-0.5 font-mono-code text-[11px] text-cyan-400 xl:inline-block 2xl:max-w-[220px]"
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
            class="h-1.5 w-1.5 animate-pulse rounded-full bg-cyan-400"
          />
          <span
            v-else-if="task.status === 'wrapping_up'"
            class="h-1.5 w-1.5 animate-pulse rounded-full bg-amber-400"
          />
          <span>{{ TASK_STATUS_META[task.status]?.label ?? task.status }}</span>
        </Badge>

        <Badge
          v-if="task?.terminal_reason"
          :variant="TERMINAL_REASON_META[task.terminal_reason]?.badge ?? 'slate'"
          class="hidden shrink-0 whitespace-nowrap text-[10px] 2xl:inline-flex"
        >
          {{ TERMINAL_REASON_META[task.terminal_reason]?.label ?? task.terminal_reason }}
        </Badge>

        <span
          class="h-2 w-2 shrink-0 rounded-full"
          :class="sseConnected ? 'bg-emerald-400 animate-pulse' : 'bg-slate-600'"
          :title="sseConnected ? 'SSE 实时流已连接' : 'SSE 未连接'"
        />
      </div>

      <!-- 右侧：紧凑状态胶囊 + 待审批提醒 + 拦截模式快切 + 控制与合并导出菜单 -->
      <div class="flex shrink-0 items-center gap-1.5">
        <!-- 待审批脉冲提醒徽章 -->
        <button
          v-if="pendingApprovalsCount > 0"
          type="button"
          class="inline-flex animate-pulse items-center gap-1.5 rounded-full border border-red-500/60 bg-red-500/20 px-2 py-1 text-[11px] font-semibold text-red-200 transition-colors hover:bg-red-500/30 cursor-pointer"
          title="存在待人工审批的高危动作，点击立即前往「拦截审批」"
          @click="activeTab = 'approvals'"
        >
          <span class="h-1.5 w-1.5 rounded-full bg-red-400" />
          <span>{{ pendingApprovalsCount }} 待审批</span>
        </button>

        <!-- 高危拦截模式快速切换下拉 -->
        <select
          v-if="task"
          :value="interceptMode"
          :disabled="updatingIntercept"
          title="快速切换高危动作拦截模式"
          class="h-7 rounded-lg border border-[#1E293B] bg-[#020617]/90 px-2 text-[11px] font-medium text-slate-200 focus:border-amber-500/60 focus:outline-none cursor-pointer"
          @change="handleChangeInterceptMode(($event.target as HTMLSelectElement).value as InterceptMode)"
        >
          <option value="off">拦截：关闭</option>
          <option value="manual">拦截：人工</option>
          <option value="custody">拦截：托管</option>
        </select>

        <div
          v-if="task"
          class="hidden items-center gap-1.5 rounded-lg border border-[#1E293B] bg-[#020617]/85 px-2 py-1 font-mono-code text-[11px] text-slate-300 xl:inline-flex"
        >
          <span class="text-cyan-300" title="Worker 并发数">{{ task.worker_concurrency ?? 5 }}W</span>
          <span class="text-slate-600">·</span>
          <span class="text-amber-300" title="已耗时 / 超时上限">{{ elapsedLabel }}</span>
          <span class="text-slate-600">·</span>
          <span title="已用请求 / 请求预算">
            <strong class="text-slate-100">{{ task.requests_used ?? 0 }}</strong>/{{ task.max_requests ?? 80 }}
          </span>
        </div>

        <Button variant="outline" size="sm" class="px-2" :disabled="loading" title="刷新任务数据" @click="loadAll">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
        </Button>

        <Button
          v-if="task && (task.status === 'pending' || task.status === 'failed')"
          variant="primary"
          size="sm"
          :disabled="actionBusy"
          @click="handleControl('start')"
        >
          <Play class="h-3.5 w-3.5" />
          <span>启动</span>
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
          variant="cyan"
          size="sm"
          class="border-purple-500/50 bg-purple-500/15 text-purple-200 hover:bg-purple-500/25"
          title="打开旁路提问抽屉（只读实时态势，不打断探索执行）"
          @click="sideQuestionOpen = true"
        >
          <MessageCircleQuestion class="h-3.5 w-3.5" />
          <span class="hidden sm:inline">旁路提问</span>
        </Button>

        <!-- 合并导出下拉菜单 -->
        <div ref="exportMenuRef" class="relative">
          <Button
            variant="outline"
            size="sm"
            title="导出评估报告或结构化数据"
            @click.stop="exportMenuOpen = !exportMenuOpen"
          >
            <Download class="h-3.5 w-3.5" />
            <span>导出</span>
            <ChevronDown class="h-3 w-3 text-slate-400 transition-transform" :class="exportMenuOpen && 'rotate-180'" />
          </Button>
          <div
            v-if="exportMenuOpen"
            class="absolute right-0 z-30 mt-1.5 w-44 overflow-hidden rounded-xl border border-[#1E293B] bg-[#0F172A] py-1 shadow-[0_16px_48px_rgba(2,6,23,0.9)]"
          >
            <button
              type="button"
              class="flex w-full items-center gap-2 px-3 py-2 text-left text-xs text-slate-200 transition-colors hover:bg-cyan-500/12 hover:text-cyan-300 cursor-pointer"
              @click="handleExport('markdown')"
            >
              <FileText class="h-3.5 w-3.5 text-cyan-400" />
              <span>导出 Markdown 报告</span>
            </button>
            <button
              type="button"
              class="flex w-full items-center gap-2 px-3 py-2 text-left text-xs text-slate-200 transition-colors hover:bg-cyan-500/12 hover:text-cyan-300 cursor-pointer"
              @click="handleExport('json')"
            >
              <FileJson class="h-3.5 w-3.5 text-emerald-400" />
              <span>导出 JSON 数据</span>
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- 错误 / 提示横幅 -->
    <div
      v-if="task?.error_message || errorMsg"
      class="rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-2.5 text-xs text-red-300"
    >
      {{ errorMsg || task?.error_message }}
    </div>
    <div
      v-if="feedbackMsg"
      class="rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-2.5 text-xs text-emerald-300"
    >
      {{ feedbackMsg }}
    </div>

    <!-- 9 个清晰页签导航 -->
    <div class="overflow-x-auto">
      <Tabs
        :model-value="activeTab"
        :items="tabs"
        @update:model-value="(v) => (activeTab = v as WorkbenchTab)"
      />
    </div>

    <!-- 页签 1：播报板（默认首 Tab） -->
    <div v-if="activeTab === 'broadcast'" class="space-y-4">
      <!-- 任务收尾总结卡片 -->
      <Card
        v-if="task?.wrapup_summary"
        class="border-amber-500/40 bg-gradient-to-r from-amber-500/10 via-[#0F172A] to-emerald-500/10"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-amber-500/20 pb-2.5">
          <div class="flex items-center gap-2">
            <Sparkles class="h-4 w-4 text-amber-400" />
            <h2 class="text-sm font-semibold text-amber-200">任务收尾总结</h2>
            <Badge v-if="task.terminal_reason" :variant="TERMINAL_REASON_META[task.terminal_reason]?.badge ?? 'amber'">
              {{ TERMINAL_REASON_META[task.terminal_reason]?.label ?? task.terminal_reason }}
            </Badge>
          </div>
          <span v-if="task.finished_at" class="font-mono-code text-[11px] text-slate-400">
            完成于 {{ formatTime(task.finished_at) }}
          </span>
        </div>
        <div class="mt-3 whitespace-pre-wrap text-xs leading-relaxed text-slate-200">
          {{ task.wrapup_summary }}
        </div>
      </Card>

      <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
        <!-- 左侧：实时战况播报时间轴 -->
        <Card class="space-y-4 lg:col-span-8">
          <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
            <div class="flex items-center gap-2">
              <Radio class="h-4 w-4 text-cyan-400" />
              <h2 class="text-sm font-semibold text-slate-100">实时战况播报流</h2>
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
                class="rounded-md px-2.5 py-1 text-[11px] transition-colors cursor-pointer"
                :class="
                  broadcastLevelFilter === item.id
                    ? 'border border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
                    : 'border border-transparent text-slate-400 hover:bg-[#1E293B] hover:text-slate-200'
                "
                @click="broadcastLevelFilter = item.id"
              >
                {{ item.label }}
              </button>
            </div>
          </div>

          <div
            v-if="!filteredBroadcasts.length"
            class="flex flex-col items-center justify-center py-14 text-center"
          >
            <Radio class="mb-3 h-9 w-9 text-slate-600" />
            <div class="text-sm font-medium text-slate-300">等待实时战况播报</div>
            <p class="mt-1 max-w-md text-xs text-slate-500">
              任务启动后，资产发现、关键短板确认、LLM 自动降级及超时优雅收尾事件将实时推送至播报板。
            </p>
          </div>

          <div v-else class="relative space-y-3 pl-4 before:absolute before:top-2 before:bottom-2 before:left-1.5 before:w-px before:bg-[#1E293B]">
            <div
              v-for="item in filteredBroadcasts"
              :key="item.id"
              class="relative rounded-xl border p-3.5 transition-colors"
              :class="[
                BROADCAST_LEVEL_META[item.level]?.border ?? 'border-[#1E293B]',
                BROADCAST_LEVEL_META[item.level]?.bg ?? 'bg-[#020617]/75',
              ]"
            >
              <span
                class="absolute top-4 -left-[15px] h-2.5 w-2.5 rounded-full ring-4 ring-[#0F172A]"
                :class="BROADCAST_LEVEL_META[item.level]?.dot ?? 'bg-cyan-400'"
              />
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-1.5">
                  <Badge :variant="BROADCAST_LEVEL_META[item.level]?.badge ?? 'cyan'" class="text-[10px]">
                    {{ BROADCAST_LEVEL_META[item.level]?.label ?? item.level }}
                  </Badge>
                  <Badge variant="slate" class="text-[10px]">
                    {{ BROADCAST_CATEGORY_META[item.category] ?? item.category }}
                  </Badge>
                  <Badge v-if="item.worker" variant="outline" class="font-mono-code text-[10px]">
                    {{ item.worker }}
                  </Badge>
                </div>
                <span class="font-mono-code text-[11px] text-slate-400">{{ formatTime(item.created_at) }}</span>
              </div>
              <div class="mt-2 text-xs font-semibold text-slate-100">{{ item.title }}</div>
              <p v-if="item.detail" class="mt-1 whitespace-pre-wrap text-xs leading-relaxed text-slate-300">
                {{ item.detail }}
              </p>
            </div>
          </div>
        </Card>

        <!-- 右侧：轻量态势栏 -->
        <div class="space-y-4 lg:col-span-4">
          <Card class="space-y-3.5">
            <h3 class="border-b border-[#1E293B] pb-2.5 text-xs font-semibold text-slate-200">任务实时态势</h3>

            <div class="grid grid-cols-2 gap-2.5">
              <div class="rounded-xl border border-[#1E293B] bg-[#020617]/80 p-3">
                <div class="flex items-center gap-1.5 text-[11px] text-slate-400">
                  <Cpu class="h-3.5 w-3.5 text-cyan-400" />
                  <span>活跃 Worker</span>
                </div>
                <div class="mt-1.5 font-mono-code text-lg font-bold text-cyan-300">
                  {{ activeWorkers.length }}
                  <span class="text-xs font-normal text-slate-500">/ {{ task?.worker_concurrency ?? 5 }}</span>
                </div>
              </div>

              <div class="rounded-xl border border-[#1E293B] bg-[#020617]/80 p-3">
                <div class="flex items-center gap-1.5 text-[11px] text-slate-400">
                  <Network class="h-3.5 w-3.5 text-emerald-400" />
                  <span>已发现资产</span>
                </div>
                <div class="mt-1.5 font-mono-code text-lg font-bold text-emerald-300">
                  {{ task?.assets_count ?? graphData.anchors.length }}
                </div>
              </div>

              <div class="rounded-xl border border-[#1E293B] bg-[#020617]/80 p-3">
                <div class="flex items-center gap-1.5 text-[11px] text-slate-400">
                  <ShieldAlert class="h-3.5 w-3.5 text-red-400" />
                  <span>已确认短板</span>
                </div>
                <div class="mt-1.5 font-mono-code text-lg font-bold text-red-300">
                  {{ findings.length || task?.findings_count || 0 }}
                </div>
              </div>

              <div class="rounded-xl border border-[#1E293B] bg-[#020617]/80 p-3">
                <div class="flex items-center gap-1.5 text-[11px] text-slate-400">
                  <ListTodo class="h-3.5 w-3.5 text-amber-400" />
                  <span>规划完成度</span>
                </div>
                <div class="mt-1.5 font-mono-code text-lg font-bold text-amber-300">
                  {{ todoProgress.percent }}%
                </div>
              </div>
            </div>

            <!-- 当前活跃 Worker 列表 -->
            <div class="space-y-1.5 border-t border-[#1E293B] pt-3">
              <div class="text-[11px] font-medium text-slate-400">执行中 Worker</div>
              <div v-if="activeWorkers.length" class="flex flex-wrap gap-1.5">
                <Badge v-for="w in activeWorkers" :key="w" variant="cyan" class="font-mono-code text-[10px]">
                  <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-cyan-400" />
                  <span>{{ w }}</span>
                </Badge>
              </div>
              <div v-else class="text-[11px] text-slate-500">当前无在途探测 Worker</div>
            </div>

            <!-- LLM 链路状态 -->
            <div class="space-y-1.5 border-t border-[#1E293B] pt-3">
              <div class="flex items-center justify-between text-[11px]">
                <span class="flex items-center gap-1.5 font-medium text-slate-400">
                  <GitBranch class="h-3.5 w-3.5 text-purple-400" />
                  <span>LLM 链路状态</span>
                </span>
                <Badge :variant="llmFailoverCount > 0 ? 'amber' : 'emerald'" class="text-[10px]">
                  {{ llmFailoverCount > 0 ? `已触发 ${llmFailoverCount} 次降级` : '主链运行正常' }}
                </Badge>
              </div>
              <div class="space-y-1 rounded-lg border border-[#1E293B] bg-[#020617]/75 p-2.5 text-[11px] text-slate-400">
                <div class="flex justify-between">
                  <span>Planner 模型</span>
                  <span class="font-mono-code text-slate-200">{{ task?.planner_profile_id || '跟随全局路由' }}</span>
                </div>
                <div class="flex justify-between">
                  <span>Worker 模型</span>
                  <span class="font-mono-code text-slate-200">{{ task?.worker_profile_id || '跟随全局路由' }}</span>
                </div>
                <div class="flex justify-between">
                  <span>超时上限</span>
                  <span class="font-mono-code text-amber-300">{{ task?.timeout_minutes ?? 30 }} 分钟</span>
                </div>
              </div>
            </div>
          </Card>
        </div>
      </div>
    </div>

    <!-- 页签 2：目标与约束（两层红队目标 + 操作红线约束） -->
    <div v-if="activeTab === 'goals'">
      <TaskGoalsConstraintsPanel
        :task-id="props.taskId"
        :primary-objective-fallback="task?.primary_objective"
        :goals="goals"
        :constraints="constraints"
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

    <!-- 页签 4：执行过程（底层 Planner 思考与 Worker 工具明细流） -->
    <Card v-if="activeTab === 'execution'" class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-[#1E293B] pb-3">
        <div class="flex flex-wrap items-center gap-1.5">
          <button
            v-for="item in [
              { id: 'all', label: '全部事件' },
              { id: 'planner_think', label: 'Planner 思考' },
              { id: 'todo_updated', label: '清单变更' },
              { id: 'intent_dispatched', label: '意图派发' },
              { id: 'worker_tool_call', label: '工具调用' },
              { id: 'worker_tool_result', label: '工具返回' },
              { id: 'finding_created', label: '发现短板' },
              { id: 'human_hint', label: '人工介入' },
            ]"
            :key="item.id"
            type="button"
            class="rounded-md px-2.5 py-1 text-xs transition-colors cursor-pointer"
            :class="
              typeFilter === item.id
                ? 'border border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
                : 'border border-transparent text-slate-400 hover:bg-[#1E293B] hover:text-slate-200'
            "
            @click="typeFilter = item.id"
          >
            {{ item.label }}
          </button>
        </div>

        <div class="flex flex-wrap items-center gap-2 text-xs">
          <select
            v-model="workerFilter"
            class="rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1 text-xs text-slate-200 focus:border-cyan-500/60 focus:outline-none"
          >
            <option value="all">全部角色</option>
            <option v-for="w in availableWorkers" :key="w" :value="w">{{ w }}</option>
          </select>
          <select
            v-model="toolFilter"
            class="rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1 text-xs text-slate-200 focus:border-cyan-500/60 focus:outline-none"
          >
            <option value="all">全部工具</option>
            <option v-for="t in availableTools" :key="t" :value="t">{{ t }}</option>
          </select>
        </div>
      </div>

      <div v-if="!filteredActivities.length" class="flex flex-col items-center justify-center py-14 text-center">
        <Terminal class="mb-3 h-9 w-9 text-slate-600" />
        <div class="text-sm font-medium text-slate-300">等待实时执行事件</div>
        <p class="mt-1 max-w-md text-xs text-slate-500">
          任务运行期间，Planner 规划思考、Intent 派发、Worker 工具调用（如 fetch_page_and_js / http_probe / mail_wait_code）将按时间流实时推送到此处。
        </p>
      </div>

      <div v-else class="space-y-2.5">
        <div
          v-for="act in filteredActivities"
          :key="act.id"
          class="rounded-xl border border-[#1E293B] bg-[#020617]/80 p-3.5 transition-colors hover:border-slate-700"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-2">
              <Badge :variant="EVENT_TYPE_META[act.type]?.badge ?? 'slate'">
                {{ EVENT_TYPE_META[act.type]?.label ?? act.type }}
              </Badge>
              <Badge v-if="act.worker || act.actor" variant="outline" class="font-mono-code text-[10px]">
                {{ act.worker || act.actor }}
              </Badge>
              <span
                v-if="act.tool_name"
                class="rounded border border-amber-500/30 bg-amber-500/12 px-2 py-0.5 font-mono-code text-[11px] text-amber-300"
              >
                {{ act.tool_name }}
              </span>
              <span class="text-xs font-semibold text-slate-100">{{ act.title }}</span>
            </div>
            <span class="font-mono-code text-[11px] text-slate-500">{{ formatTime(act.created_at) }}</span>
          </div>
          <p v-if="act.summary || act.detail" class="mt-2 whitespace-pre-wrap text-xs leading-relaxed text-slate-300">
            {{ act.summary || act.detail }}
          </p>
        </div>
      </div>
    </Card>

    <!-- 页签 3：规划清单（独立 TodoList Tab） -->
    <Card v-if="activeTab === 'todos'" class="space-y-5">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-[#1E293B] pb-3.5">
        <div class="flex items-center gap-2.5">
          <ListTodo class="h-4 w-4 text-cyan-400" />
          <div>
            <h2 class="text-sm font-semibold text-slate-100">AI 跨轮共享规划清单（TodoList）</h2>
            <p class="text-[11px] text-slate-400">
              Planner 自动维护的全局探索待办与依赖关系，所有并发 Worker 共享最新状态
            </p>
          </div>
        </div>
        <div class="flex flex-wrap items-center gap-2 text-xs">
          <Badge variant="emerald">已完成 {{ todoProgress.done }}</Badge>
          <Badge variant="cyan">探索中 {{ todoProgress.inProgress }}</Badge>
          <Badge variant="slate">待执行 {{ todoProgress.pending }}</Badge>
          <Badge v-if="todoProgress.blocked > 0" variant="amber">受阻 {{ todoProgress.blocked }}</Badge>
          <Badge variant="outline" class="font-mono-code">{{ todoProgress.percent }}%</Badge>
        </div>
      </div>

      <!-- 总进度条 -->
      <div class="h-2 overflow-hidden rounded-full bg-[#1E293B]">
        <div
          class="h-full rounded-full bg-gradient-to-r from-[#06B6D4] to-[#10B981] transition-all duration-300"
          :style="{ width: `${todoProgress.percent}%` }"
        />
      </div>

      <div v-if="!todos.length" class="py-12 text-center text-xs text-slate-500">
        Planner 启动后将自动拆解跨轮共享规划清单并实时同步进度。
      </div>

      <div v-else class="space-y-2.5">
        <div
          v-for="(todo, idx) in todos"
          :key="todo.id"
          class="flex flex-wrap items-start justify-between gap-3 rounded-xl border border-[#1E293B] bg-[#020617]/80 px-4 py-3.5 transition-colors hover:border-slate-700"
        >
          <div class="flex min-w-0 flex-1 items-start gap-3">
            <CheckCircle2
              v-if="todo.status === 'done'"
              class="mt-0.5 h-4 w-4 shrink-0 text-emerald-400"
            />
            <Loader2
              v-else-if="todo.status === 'in_progress'"
              class="mt-0.5 h-4 w-4 shrink-0 animate-spin text-cyan-400"
            />
            <AlertTriangle
              v-else-if="todo.status === 'blocked'"
              class="mt-0.5 h-4 w-4 shrink-0 text-amber-400"
            />
            <Circle v-else class="mt-0.5 h-4 w-4 shrink-0 text-slate-500" />

            <div class="min-w-0 flex-1 space-y-1.5">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-mono-code text-[11px] text-slate-500">#{{ idx + 1 }}</span>
                <span
                  class="text-xs font-semibold"
                  :class="todo.status === 'done' ? 'text-slate-400 line-through' : 'text-slate-100'"
                >
                  {{ todo.title }}
                </span>
                <Badge :variant="TODO_STATUS_META[todo.status]?.badge ?? 'slate'" class="text-[10px]">
                  {{ TODO_STATUS_META[todo.status]?.label ?? todo.status }}
                </Badge>
                <Badge v-if="todo.priority !== undefined" variant="slate" class="font-mono-code text-[10px]">
                  P{{ todo.priority }}
                </Badge>
              </div>

              <p v-if="todo.note" class="text-xs leading-relaxed text-slate-400">{{ todo.note }}</p>

              <div class="flex flex-wrap items-center gap-2 text-[11px] text-slate-500">
                <span v-if="todo.worker" class="rounded bg-[#0F172A] px-2 py-0.5 font-mono-code text-cyan-300">
                  执行者：{{ todo.worker }}
                </span>
                <span v-if="todo.intent_id" class="rounded bg-[#0F172A] px-2 py-0.5 font-mono-code text-slate-300">
                  关联意图：{{ todo.intent_id }}
                </span>
                <span v-if="todo.depends_on?.length" class="rounded bg-[#0F172A] px-2 py-0.5 font-mono-code text-amber-300">
                  依赖：{{ todo.depends_on.join(', ') }}
                </span>
              </div>
            </div>
          </div>

          <span v-if="todo.updated_at" class="shrink-0 font-mono-code text-[11px] text-slate-500">
            <Clock class="mr-1 inline h-3 w-3" />
            {{ formatTime(todo.updated_at) }}
          </span>
        </div>
      </div>
    </Card>

    <!-- 页签 4：探索链路（因果探索图 + 本任务资产图 域名 -> URL 双视图切换） -->
    <div v-if="activeTab === 'graph'" class="space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[#1E293B] bg-[#0F172A]/85 px-3 py-2">
        <div class="inline-flex flex-wrap items-center gap-1 rounded-lg border border-[#1E293B] bg-[#020617] p-1">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
            :class="
              graphSubView === 'causal'
                ? 'bg-[#1E293B] text-cyan-300 shadow-sm'
                : 'text-slate-400 hover:text-slate-200'
            "
            @click="graphSubView = 'causal'"
          >
            <GitBranch class="h-3.5 w-3.5" />
            <span>因果探索图</span>
            <span
              class="rounded-full px-1.5 py-0.5 font-mono-code text-[10px] tabular-nums"
              :class="
                graphSubView === 'causal'
                  ? 'bg-cyan-500/20 text-cyan-200'
                  : 'bg-[#0F172A] text-slate-400'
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
                ? 'bg-[#1E293B] text-cyan-300 shadow-sm'
                : 'text-slate-400 hover:text-slate-200'
            "
            @click="graphSubView = 'assets'"
          >
            <Network class="h-3.5 w-3.5" />
            <span>本任务资产图（域名 → URL）</span>
            <span
              class="rounded-full px-1.5 py-0.5 font-mono-code text-[10px] tabular-nums"
              :class="
                graphSubView === 'assets'
                  ? 'bg-cyan-500/20 text-cyan-200'
                  : 'bg-[#0F172A] text-slate-400'
              "
            >
              {{ taskScopedAssets.domains.length }} / {{ taskScopedAssets.urls.length }}
            </span>
          </button>
        </div>

        <div class="flex items-center gap-2 text-[11px] text-slate-400">
          <span v-if="graphSubView === 'causal'">目标 → 意图 → 事实 → 发现</span>
          <template v-else>
            <span>仅展示与当前任务作用域及锚点相关的域名与 URL 覆盖</span>
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2 text-[11px]"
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
        @open-traffic="openTrafficById"
      />

      <!-- 本任务资产图（域名 -> URL） -->
      <div v-else class="grid grid-cols-1 gap-4 lg:grid-cols-12">
        <div class="relative h-[540px] overflow-hidden rounded-xl border border-[#1E293B] bg-[#020617] lg:col-span-8">
          <!-- 图例 -->
          <div
            class="pointer-events-none absolute top-3 left-3 z-10 flex flex-wrap items-center gap-2.5 rounded-lg border border-[#1E293B] bg-[#0F172A]/90 px-3 py-1.5 backdrop-blur"
          >
            <span class="flex items-center gap-1.5 text-[11px] text-cyan-300">
              <span class="h-2 w-2 rounded-full bg-[#06B6D4]" />域名
            </span>
            <span class="text-[11px] text-slate-600">→</span>
            <span class="flex items-center gap-1.5 text-[11px] text-emerald-300">
              <span class="h-2 w-2 rounded-full bg-[#10B981]" />已测 URL
            </span>
            <span class="flex items-center gap-1.5 text-[11px] text-red-300">
              <span class="h-2 w-2 rounded-full bg-[#EF4444]" />关联短板 URL
            </span>
            <span class="flex items-center gap-1.5 text-[11px] text-amber-300">
              <span class="h-2 w-2 rounded-full bg-[#F59E0B]" />待测 URL
            </span>
          </div>

          <div
            v-if="!taskAssetFlowNodes.length"
            class="flex h-full flex-col items-center justify-center p-8 text-center"
          >
            <Network class="mb-3 h-10 w-10 text-slate-600" />
            <div class="text-sm font-medium text-slate-300">暂无本任务作用域资产节点</div>
            <p class="mt-1 max-w-sm text-xs text-slate-500">
              任务探索发现目标域名下的注册入口与接口后，将在此按「域名 → URL」两列清晰呈现覆盖与短板分布。
            </p>
          </div>

          <VueFlow
            v-else
            :nodes="taskAssetFlowNodes"
            :edges="taskAssetFlowEdges"
            :fit-view-on-init="true"
            :min-zoom="0.3"
            :max-zoom="1.8"
            @node-click="(p) => (selectedTaskAssetId = p.node.id)"
          >
            <Background pattern-color="#1E293B" :gap="22" />
            <Controls position="bottom-left" />
          </VueFlow>
        </div>

        <!-- 右侧资产节点检查器 -->
        <div class="flex h-[540px] flex-col rounded-xl border border-[#1E293B] bg-[#0F172A]/90 p-4 lg:col-span-4">
          <div class="mb-3 flex items-center justify-between border-b border-[#1E293B] pb-3">
            <div class="flex items-center gap-2 text-xs font-semibold text-slate-200">
              <Info class="h-4 w-4 text-cyan-400" />
              <span>任务资产节点详情</span>
            </div>
            <span class="font-mono-code text-[11px] text-slate-500 tabular-nums">
              {{ taskScopedAssets.domains.length }} 域名 · {{ taskScopedAssets.urls.length }} URL
            </span>
          </div>

          <div
            v-if="!selectedTaskAsset"
            class="flex flex-1 flex-col items-center justify-center text-center text-xs text-slate-500"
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
                <Badge v-if="selectedTaskAsset.company" variant="purple" class="text-[10px]">
                  {{ selectedTaskAsset.company }}
                </Badge>
              </div>
              <div class="font-mono-code text-sm font-semibold text-cyan-300">
                {{ selectedTaskAsset.domain }}
              </div>
            </div>

            <div class="grid grid-cols-3 gap-2">
              <div class="rounded-lg border border-[#1E293B] bg-[#020617]/80 p-2.5 text-center">
                <div class="text-[10px] text-slate-400">暴露 URL</div>
                <div class="mt-1 font-mono-code text-base font-bold text-slate-100 tabular-nums">
                  {{ selectedTaskAsset.urlCount }}
                </div>
              </div>
              <div class="rounded-lg border border-[#1E293B] bg-[#020617]/80 p-2.5 text-center">
                <div class="text-[10px] text-slate-400">已测覆盖</div>
                <div class="mt-1 font-mono-code text-base font-bold text-emerald-300 tabular-nums">
                  {{ selectedTaskAsset.testedCount }}
                </div>
              </div>
              <div class="rounded-lg border border-[#1E293B] bg-[#020617]/80 p-2.5 text-center">
                <div class="text-[10px] text-slate-400">短板入口</div>
                <div class="mt-1 font-mono-code text-base font-bold text-red-300 tabular-nums">
                  {{ selectedTaskAsset.findingUrlCount }}
                </div>
              </div>
            </div>
          </div>

          <!-- URL 详情 -->
          <div v-else class="flex-1 space-y-3.5 overflow-y-auto pr-1 text-xs">
            <div class="flex flex-wrap items-center gap-1.5">
              <Badge v-if="selectedTaskAsset.method" variant="cyan" class="font-mono-code text-[10px]">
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
              <div class="text-[11px] text-slate-500">完整 URL</div>
              <div class="break-all rounded-lg border border-[#1E293B] bg-[#020617] p-2.5 font-mono-code text-[11px] text-emerald-300">
                {{ selectedTaskAsset.url }}
              </div>
            </div>

            <div class="grid grid-cols-2 gap-2">
              <div class="rounded-lg border border-[#1E293B] bg-[#020617]/75 p-2.5">
                <div class="text-[10px] text-slate-500">所属域名</div>
                <div class="mt-0.5 truncate font-mono-code text-[11px] text-cyan-300">
                  {{ selectedTaskAsset.domain }}
                </div>
              </div>
              <div class="rounded-lg border border-[#1E293B] bg-[#020617]/75 p-2.5">
                <div class="text-[10px] text-slate-500">验证方式</div>
                <div class="mt-0.5 truncate text-[11px] text-slate-200">
                  {{ selectedTaskAsset.authMethod || '未识别' }}
                </div>
              </div>
            </div>

            <div v-if="selectedTaskAsset.defenses.length" class="space-y-1.5">
              <div class="flex items-center gap-1 text-[11px] text-slate-400">
                <Shield class="h-3.5 w-3.5 text-emerald-400" />
                <span>防护组件</span>
              </div>
              <div class="flex flex-wrap gap-1.5">
                <Badge v-for="def in selectedTaskAsset.defenses" :key="def" variant="slate" class="text-[10px]">
                  {{ def }}
                </Badge>
              </div>
            </div>

            <div v-if="selectedTaskAsset.linkedFindings.length" class="space-y-2 border-t border-[#1E293B] pt-3">
              <div class="flex items-center justify-between text-[11px]">
                <span class="flex items-center gap-1 font-medium text-red-300">
                  <Link2 class="h-3.5 w-3.5" />
                  <span>关联发现短板</span>
                </span>
                <button
                  type="button"
                  class="text-cyan-400 hover:text-cyan-300 hover:underline cursor-pointer"
                  @click="activeTab = 'findings'"
                >
                  前往复测 →
                </button>
              </div>
              <div
                v-for="f in selectedTaskAsset.linkedFindings"
                :key="f.id"
                class="rounded-lg border border-red-500/30 bg-red-500/10 p-2.5"
              >
                <div class="flex items-center gap-1.5">
                  <Badge :variant="SEVERITY_META[f.severity]?.badge ?? 'coral'" class="text-[10px]">
                    {{ SEVERITY_META[f.severity]?.label ?? f.severity }}
                  </Badge>
                  <span class="truncate font-semibold text-slate-100">{{ f.title }}</span>
                </div>
                <p class="mt-1 line-clamp-2 text-[11px] text-slate-300">{{ f.summary }}</p>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 页签 5：发现与复测 -->
    <div v-if="activeTab === 'findings'" class="space-y-3">
      <Card v-if="!findings.length" class="py-14 text-center">
        <ShieldAlert class="mx-auto mb-3 h-10 w-10 text-slate-600" />
        <div class="text-sm font-medium text-slate-300">当前任务暂未发现已确认短板</div>
        <p class="mt-1 text-xs text-slate-500">
          随着 AI Worker 完成多入口探测与绕过验证，确认的注册防护弱点将自动汇总至此并支持一键独立复测。
        </p>
      </Card>

      <Card v-for="finding in findings" :key="finding.id" class="space-y-3.5">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="space-y-1.5">
            <div class="flex flex-wrap items-center gap-2">
              <Badge :variant="SEVERITY_META[finding.severity]?.badge ?? 'slate'">
                <AlertTriangle class="h-3 w-3" />
                <span>{{ SEVERITY_META[finding.severity]?.label ?? finding.severity }}</span>
              </Badge>
              <Badge
                v-if="finding.retest_status && finding.retest_status !== 'none'"
                :variant="RETEST_STATUS_META[finding.retest_status]?.badge ?? 'slate'"
              >
                复测状态：{{ RETEST_STATUS_META[finding.retest_status]?.label ?? finding.retest_status }}
              </Badge>
              <Badge variant="slate" class="font-mono-code text-[10px]">
                入口：{{ finding.entry_point || '未知入口' }}
              </Badge>
              <Badge variant="slate" class="font-mono-code text-[10px]">
                方式：{{ finding.auth_method || '未分类' }}
              </Badge>
            </div>
            <h3 class="text-sm font-semibold text-slate-100">{{ finding.title }}</h3>
          </div>

          <div class="flex items-center gap-2">
            <Button
              v-if="finding.evidence_ids?.length"
              variant="outline"
              size="sm"
              @click="openTrafficById(finding.evidence_ids[0])"
            >
              <ExternalLink class="h-3.5 w-3.5" />
              <span>流量证据（{{ finding.evidence_ids.length }}）</span>
            </Button>
            <Button
              variant="cyan"
              size="sm"
              :disabled="retestingId === finding.id"
              @click="handleRetest(finding)"
            >
              <RotateCcw class="h-3.5 w-3.5" :class="retestingId === finding.id && 'animate-spin'" />
              <span>{{ retestingId === finding.id ? '复测发起中...' : '发起复测' }}</span>
            </Button>
          </div>
        </div>

        <p class="text-xs leading-relaxed text-slate-300">{{ finding.summary }}</p>

        <div class="rounded-xl border border-emerald-500/25 bg-emerald-500/6 p-3 text-xs">
          <div class="mb-1 font-semibold text-emerald-300">修复建议</div>
          <p class="leading-relaxed text-slate-300">{{ finding.remediation || '请补充服务端频控与校验闭环。' }}</p>
        </div>

        <div v-if="finding.retest_note" class="text-[11px] text-slate-400">
          最近复测记录（{{ formatTime(finding.retested_at) }}）：{{ finding.retest_note }}
        </div>
      </Card>
    </div>

    <!-- 页签 6：流量录制 -->
    <div v-if="activeTab === 'traffic'">
      <Card v-if="!trafficRecords.length" class="py-14 text-center">
        <div class="text-sm font-medium text-slate-300">当前任务暂无录制流量</div>
        <p class="mt-1 text-xs text-slate-500">所有经由 Worker 发出的探测请求都会自动携带染色头并脱敏记录。</p>
      </Card>

      <Table v-else>
        <thead class="bg-[#0F172A] text-xs text-slate-400">
          <tr class="border-b border-[#1E293B]">
            <th class="px-4 py-3 font-medium">时间</th>
            <th class="px-4 py-3 font-medium">方法</th>
            <th class="px-4 py-3 font-medium">目标 URL</th>
            <th class="px-4 py-3 font-medium">状态码</th>
            <th class="px-4 py-3 font-medium">耗时</th>
            <th class="px-4 py-3 font-medium">染色标识</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-[#1E293B] bg-[#020617]/70 text-xs">
          <tr
            v-for="rec in trafficRecords"
            :key="rec.id"
            class="cursor-pointer transition-colors hover:bg-[#0F172A]/80"
            @click="openTrafficRecord(rec)"
          >
            <td class="px-4 py-3 font-mono-code text-[11px] text-slate-400">{{ formatTime(rec.created_at) }}</td>
            <td class="px-4 py-3">
              <Badge variant="cyan" class="font-mono-code">{{ rec.method }}</Badge>
            </td>
            <td class="max-w-md truncate px-4 py-3 font-mono-code text-slate-200">{{ rec.url }}</td>
            <td class="px-4 py-3">
              <Badge
                :variant="rec.status_code >= 200 && rec.status_code < 300 ? 'emerald' : rec.status_code === 429 || rec.status_code === 403 ? 'amber' : 'coral'"
                class="font-mono-code"
              >
                {{ rec.status_code }}
              </Badge>
            </td>
            <td class="px-4 py-3 font-mono-code text-slate-400">{{ rec.latency_ms }} ms</td>
            <td class="px-4 py-3">
              <Badge variant="emerald" class="text-[10px]">
                <Tag class="h-3 w-3" />
                <span>{{ rec.dye_header || 'X-GatePilot-Dye' }}</span>
              </Badge>
            </td>
          </tr>
        </tbody>
      </Table>
    </div>

    <!-- 页签 1：主控指挥（默认首 Tab：左侧指挥台 + 右侧 320px 实时态势栏） -->
    <div v-if="activeTab === 'mainagent'" class="grid grid-cols-1 gap-4 xl:grid-cols-[1fr_320px]">
      <TaskMainAgentChat
        :task-id="props.taskId"
        :messages="chatMessages"
        @updated="handleMainAgentUpdated"
        @open-side-question="sideQuestionOpen = true"
        @feedback="(msg) => { errorMsg = ''; feedbackMsg = msg }"
        @error="(msg) => { feedbackMsg = ''; errorMsg = msg }"
      />

      <!-- 右侧 320px 紧凑实时态势栏 -->
      <div class="space-y-3">
        <!-- 红队主目标 -->
        <Card class="space-y-2.5 p-3.5">
          <div class="flex items-center justify-between gap-2">
            <span class="flex items-center gap-1.5 text-xs font-semibold text-slate-100">
              <Target class="h-3.5 w-3.5 text-cyan-400" />
              <span>红队主目标</span>
            </span>
            <button
              type="button"
              class="text-[11px] text-cyan-400 transition-colors hover:text-cyan-300 hover:underline cursor-pointer"
              @click="activeTab = 'goals'"
            >
              目标约束 →
            </button>
          </div>
          <p class="rounded-lg border border-cyan-500/20 bg-cyan-500/[0.06] px-2.5 py-2 text-[11px] leading-relaxed text-slate-200">
            {{ primaryObjectiveText }}
          </p>

          <!-- 核心实时指标 -->
          <div class="grid grid-cols-2 gap-2 pt-1">
            <div class="rounded-lg border border-[#1E293B] bg-[#020617]/80 px-2.5 py-2">
              <div class="flex items-center gap-1 text-[10px] text-slate-400">
                <Cpu class="h-3 w-3 text-cyan-400" />
                <span>活跃 Worker</span>
              </div>
              <div class="mt-1 font-mono-code text-base font-bold text-cyan-300 tabular-nums">
                {{ activeWorkers.length }}
                <span class="text-[11px] font-normal text-slate-500">/ {{ task?.worker_concurrency ?? 5 }}</span>
              </div>
            </div>
            <button
              type="button"
              class="rounded-lg border border-[#1E293B] bg-[#020617]/80 px-2.5 py-2 text-left transition-colors hover:border-red-500/40 cursor-pointer"
              @click="activeTab = 'findings'"
            >
              <div class="flex items-center gap-1 text-[10px] text-slate-400">
                <ShieldAlert class="h-3 w-3 text-red-400" />
                <span>已确认短板</span>
              </div>
              <div class="mt-1 font-mono-code text-base font-bold text-red-300 tabular-nums">
                {{ findings.length || task?.findings_count || 0 }}
              </div>
            </button>
          </div>

          <div v-if="activeWorkers.length" class="flex flex-wrap gap-1 pt-0.5">
            <Badge v-for="w in activeWorkers" :key="w" variant="cyan" class="font-mono-code text-[10px]">
              <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-cyan-400" />
              <span>{{ w }}</span>
            </Badge>
          </div>
        </Card>

        <!-- 最近 5 条战况播报 -->
        <Card class="space-y-2.5 p-3.5">
          <div class="flex items-center justify-between gap-2 border-b border-[#1E293B] pb-2">
            <span class="flex items-center gap-1.5 text-xs font-semibold text-slate-100">
              <Radio class="h-3.5 w-3.5 text-cyan-400" />
              <span>最近播报</span>
              <Badge variant="slate" class="font-mono-code text-[10px]">{{ broadcasts.length }}</Badge>
            </span>
            <button
              type="button"
              class="text-[11px] text-cyan-400 transition-colors hover:text-cyan-300 hover:underline cursor-pointer"
              @click="activeTab = 'broadcast'"
            >
              查看全部 →
            </button>
          </div>

          <div v-if="!recentBroadcasts.length" class="py-6 text-center text-[11px] text-slate-500">
            任务运行后，最新战况播报将实时推送至此。
          </div>

          <div v-else class="space-y-2">
            <div
              v-for="item in recentBroadcasts"
              :key="item.id"
              class="rounded-lg border px-2.5 py-2 transition-colors"
              :class="[
                BROADCAST_LEVEL_META[item.level]?.border ?? 'border-[#1E293B]',
                BROADCAST_LEVEL_META[item.level]?.bg ?? 'bg-[#020617]/75',
              ]"
            >
              <div class="flex items-center justify-between gap-1.5">
                <div class="flex min-w-0 items-center gap-1.5">
                  <span
                    class="h-1.5 w-1.5 shrink-0 rounded-full"
                    :class="BROADCAST_LEVEL_META[item.level]?.dot ?? 'bg-cyan-400'"
                  />
                  <span class="truncate text-[10px] font-medium text-slate-400">
                    {{ BROADCAST_CATEGORY_META[item.category] ?? item.category }}
                  </span>
                </div>
                <span class="shrink-0 font-mono-code text-[10px] text-slate-500">{{ formatTime(item.created_at) }}</span>
              </div>
              <div class="mt-1 line-clamp-2 text-[11px] font-medium leading-snug text-slate-100">
                {{ item.title }}
              </div>
              <p v-if="item.detail" class="mt-0.5 line-clamp-2 text-[10px] leading-relaxed text-slate-400">
                {{ item.detail }}
              </p>
            </div>
          </div>
        </Card>
      </div>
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
  </div>
</template>
