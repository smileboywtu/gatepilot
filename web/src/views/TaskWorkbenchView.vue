<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  ArrowLeft,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Circle,
  Download,
  ExternalLink,
  Loader2,
  MessageSquarePlus,
  Pause,
  Play,
  RefreshCw,
  RotateCcw,
  Send,
  ShieldAlert,
  Square,
  Tag,
  Terminal,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Tabs, { type TabItem } from '@/components/ui/Tabs.vue'
import Table from '@/components/ui/Table.vue'
import TaskExplorationGraph from '@/components/TaskExplorationGraph.vue'
import TrafficReplayDrawer from '@/components/TrafficReplayDrawer.vue'
import {
  getTask,
  getTaskFindings,
  getTaskGraph,
  getTaskReport,
  listTraffic,
  pauseTask,
  resumeTask,
  retestFinding,
  sendTaskHint,
  startTask,
  stopTask,
  subscribeTaskEvents,
} from '@/api/client'
import {
  EVENT_TYPE_META,
  RETEST_STATUS_META,
  SEVERITY_META,
  TASK_STATUS_META,
  TODO_STATUS_META,
  getTemplateName,
} from '@/api/fallbackData'
import { downloadTextFile, formatTime } from '@/lib/utils'
import type {
  ActivityEvent,
  Finding,
  Task,
  TaskGraphResponse,
  TestTemplate,
  TodoItem,
  TrafficRecord,
} from '@/api/types'

const props = defineProps<{
  taskId: string
  templates: TestTemplate[]
}>()

const emit = defineEmits<{
  back: []
}>()

const activeTab = ref<'execution' | 'graph' | 'findings' | 'traffic' | 'intervene'>('execution')
const loading = ref(false)
const actionBusy = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')

const task = ref<Task | null>(null)
const todos = ref<TodoItem[]>([])
const activities = ref<ActivityEvent[]>([])
const graphData = ref<TaskGraphResponse>({ nodes: [], edges: [], anchors: [] })
const findings = ref<Finding[]>([])
const trafficRecords = ref<TrafficRecord[]>([])

const sseConnected = ref(false)
const showTodoDetails = ref(true)
const workerFilter = ref('all')
const typeFilter = ref('all')

const retestingId = ref<string | null>(null)
const hintText = ref('')
const sendingHint = ref(false)

const selectedTraffic = ref<TrafficRecord | null>(null)
const drawerOpen = ref(false)

let unsubscribeSSE: (() => void) | null = null

const quickHints = [
  '重点排查 H5 活动注册页的发码频率限制与图形验证码校验',
  '尝试使用 X-Forwarded-For 与 X-Real-IP 轮换测试单 IP 限流是否可绕过',
  '检测到有邮箱注册入口，请重点验证邮箱二次校验闭环和 +alias 别名绕过',
  '跳过登录接口，聚焦注册与发送验证码接口',
]

const tabs = computed<TabItem[]>(() => [
  { id: 'execution', label: '执行过程', badge: activities.value.length },
  { id: 'graph', label: '探索链路', badge: graphData.value.nodes.length },
  { id: 'findings', label: '发现与复测', badge: findings.value.length },
  { id: 'traffic', label: '流量录制', badge: trafficRecords.value.length },
  {
    id: 'intervene',
    label: '人工介入',
    badge: activities.value.filter((a) => a.type === 'human_hint').length,
  },
])

const todoProgress = computed(() => {
  const total = todos.value.length
  if (!total) return { total: 0, done: 0, percent: 0 }
  const done = todos.value.filter((t) => t.status === 'done').length
  return { total, done, percent: Math.round((done / total) * 100) }
})

const availableWorkers = computed(() => {
  const set = new Set<string>()
  for (const act of activities.value) {
    const w = act.worker || act.actor
    if (w) set.add(w)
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
    return true
  }),
)

const hintHistory = computed(() =>
  activities.value.filter((act) => act.type === 'human_hint' || act.type === 'planner_think'),
)

async function loadAll() {
  loading.value = true
  errorMsg.value = ''
  try {
    const [detail, graph, findingList, traffic] = await Promise.all([
      getTask(props.taskId),
      getTaskGraph(props.taskId).catch(() => ({ nodes: [], edges: [], anchors: [] })),
      getTaskFindings(props.taskId).catch(() => []),
      listTraffic(props.taskId).catch(() => []),
    ])
    task.value = detail.task
    todos.value = detail.todos || []
    activities.value = detail.activities || []
    graphData.value = graph
    findings.value = findingList.length ? findingList : detail.findings || []
    trafficRecords.value = traffic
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
  } catch {
    // 忽略后台增量刷新失败
  }
}

async function refreshGraphAndFindings() {
  const [graph, findingList, traffic] = await Promise.all([
    getTaskGraph(props.taskId).catch(() => graphData.value),
    getTaskFindings(props.taskId).catch(() => findings.value),
    listTraffic(props.taskId).catch(() => trafficRecords.value),
  ])
  graphData.value = graph
  findings.value = findingList
  trafficRecords.value = traffic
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
  errorMsg.value = ''
  try {
    const content = await getTaskReport(props.taskId, format)
    const ext = format === 'markdown' ? 'md' : 'json'
    const mime = format === 'markdown' ? 'text/markdown;charset=utf-8' : 'application/json;charset=utf-8'
    downloadTextFile(`gatepilot-report-${props.taskId}.${ext}`, content, mime)
    feedbackMsg.value = `已导出 ${format.toUpperCase()} 评估报告`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '导出报告失败'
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

async function handleSendHint() {
  const content = hintText.value.trim()
  if (!content) return
  sendingHint.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    await sendTaskHint(props.taskId, content)
    hintText.value = ''
    feedbackMsg.value = '人工提示已注入 Planner，将在下一轮探索中优先采纳'
    await loadAll()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '发送人工提示失败'
  } finally {
    sendingHint.value = false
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
})

watch(
  () => props.taskId,
  () => {
    loadAll()
    connectSSE()
  },
)

onBeforeUnmount(() => {
  unsubscribeSSE?.()
})
</script>

<template>
  <div class="space-y-5">
    <!-- 顶部任务头部与状态控制条 -->
    <Card class="space-y-4">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="min-w-0 space-y-1.5">
          <div class="flex flex-wrap items-center gap-2">
            <Button variant="ghost" size="sm" class="-ml-2" @click="emit('back')">
              <ArrowLeft class="h-4 w-4" />
              <span>返回任务列表</span>
            </Button>
            <Badge v-if="task" :variant="TASK_STATUS_META[task.status]?.badge ?? 'slate'">
              <span
                v-if="task.status === 'running'"
                class="h-1.5 w-1.5 animate-pulse rounded-full bg-cyan-400"
              />
              <span>{{ TASK_STATUS_META[task.status]?.label ?? task.status }}</span>
            </Badge>
            <Badge :variant="sseConnected ? 'emerald' : 'slate'">
              <span
                class="h-1.5 w-1.5 rounded-full"
                :class="sseConnected ? 'bg-emerald-400 animate-pulse' : 'bg-slate-500'"
              />
              <span>{{ sseConnected ? 'SSE 实时连接中' : 'SSE 未连接' }}</span>
            </Badge>
          </div>

          <h1 class="text-lg font-semibold text-slate-100">
            {{ task?.name || '正在加载任务...' }}
          </h1>
          <div class="flex flex-wrap items-center gap-3 text-xs text-slate-400">
            <span class="font-mono-code text-cyan-400">{{ task?.target_url }}</span>
            <span v-if="task">
              请求预算：
              <strong class="font-mono-code text-slate-200">{{ task.requests_used ?? 0 }}</strong>
              / {{ task.max_requests ?? 80 }}
            </span>
            <span v-if="task?.dye_header" class="font-mono-code text-emerald-400">
              染色头：{{ task.dye_header }}
            </span>
          </div>
          <div v-if="task?.template_ids?.length" class="flex flex-wrap gap-1.5 pt-1">
            <Badge v-for="tplId in task.template_ids" :key="tplId" variant="slate" class="text-[10px]">
              {{ getTemplateName(tplId, templates) }}
            </Badge>
          </div>
        </div>

        <!-- 状态控制按钮组 -->
        <div class="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" :disabled="loading" @click="loadAll">
            <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
            <span>刷新</span>
          </Button>
          <Button
            v-if="task && (task.status === 'pending' || task.status === 'failed')"
            variant="primary"
            size="sm"
            :disabled="actionBusy"
            @click="handleControl('start')"
          >
            <Play class="h-3.5 w-3.5" />
            <span>启动探索</span>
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
            v-if="task && (task.status === 'running' || task.status === 'paused')"
            variant="destructive"
            size="sm"
            :disabled="actionBusy"
            @click="handleControl('stop')"
          >
            <Square class="h-3.5 w-3.5" />
            <span>停止</span>
          </Button>
          <Button variant="cyan" size="sm" @click="handleExport('markdown')">
            <Download class="h-3.5 w-3.5" />
            <span>导出 Markdown</span>
          </Button>
          <Button variant="outline" size="sm" @click="handleExport('json')">
            <Download class="h-3.5 w-3.5" />
            <span>导出 JSON</span>
          </Button>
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

      <!-- AI 共享规划清单（TodoList 进度条） -->
      <div class="rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2.5">
            <span class="text-xs font-semibold text-slate-200">AI 共享规划清单（TodoList）</span>
            <Badge variant="cyan" class="font-mono-code">
              {{ todoProgress.done }} / {{ todoProgress.total }}（{{ todoProgress.percent }}%）
            </Badge>
          </div>
          <button
            type="button"
            class="inline-flex items-center gap-1 text-xs text-slate-400 hover:text-slate-200 cursor-pointer"
            @click="showTodoDetails = !showTodoDetails"
          >
            <span>{{ showTodoDetails ? '收起清单' : '展开清单' }}</span>
            <ChevronUp v-if="showTodoDetails" class="h-3.5 w-3.5" />
            <ChevronDown v-else class="h-3.5 w-3.5" />
          </button>
        </div>

        <div class="mt-2.5 h-1.5 overflow-hidden rounded-full bg-[#1E293B]">
          <div
            class="h-full rounded-full bg-gradient-to-r from-[#06B6D4] to-[#10B981] transition-all duration-300"
            :style="{ width: `${todoProgress.percent}%` }"
          />
        </div>

        <div v-if="showTodoDetails" class="mt-3">
          <div v-if="!todos.length" class="text-xs text-slate-500">
            Planner 启动后将自动拆解跨轮共享规划清单。
          </div>
          <div v-else class="grid grid-cols-1 gap-2 md:grid-cols-2 xl:grid-cols-3">
            <div
              v-for="todo in todos"
              :key="todo.id"
              class="flex items-start gap-2 rounded-lg border border-[#1E293B] bg-[#0F172A]/70 px-3 py-2 text-xs"
            >
              <CheckCircle2
                v-if="todo.status === 'done'"
                class="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-400"
              />
              <Loader2
                v-else-if="todo.status === 'in_progress'"
                class="mt-0.5 h-3.5 w-3.5 shrink-0 animate-spin text-cyan-400"
              />
              <Circle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0 text-slate-500" />
              <div class="min-w-0 flex-1">
                <div class="flex items-center justify-between gap-2">
                  <span
                    class="truncate font-medium"
                    :class="todo.status === 'done' ? 'text-slate-400 line-through' : 'text-slate-200'"
                  >
                    {{ todo.title }}
                  </span>
                  <Badge :variant="TODO_STATUS_META[todo.status]?.badge ?? 'slate'" class="shrink-0 text-[10px]">
                    {{ TODO_STATUS_META[todo.status]?.label ?? todo.status }}
                  </Badge>
                </div>
                <p v-if="todo.note" class="mt-0.5 truncate text-[11px] text-slate-500">{{ todo.note }}</p>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Card>

    <!-- 5 个页签导航 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <Tabs
        :model-value="activeTab"
        :items="tabs"
        @update:model-value="(v) => (activeTab = v as typeof activeTab)"
      />
    </div>

    <!-- 页签 1：执行过程（SSE 实时流） -->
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
                ? 'bg-cyan-500/15 text-cyan-300 border border-cyan-500/40'
                : 'text-slate-400 hover:bg-[#1E293B] hover:text-slate-200 border border-transparent'
            "
            @click="typeFilter = item.id"
          >
            {{ item.label }}
          </button>
        </div>

        <div class="flex items-center gap-2 text-xs">
          <span class="text-slate-500">执行角色：</span>
          <select
            v-model="workerFilter"
            class="rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1 text-xs text-slate-200 focus:border-cyan-500/60 focus:outline-none"
          >
            <option value="all">全部角色</option>
            <option v-for="w in availableWorkers" :key="w" :value="w">{{ w }}</option>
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
                class="rounded bg-amber-500/12 px-2 py-0.5 font-mono-code text-[11px] text-amber-300 border border-amber-500/30"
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

    <!-- 页签 2：探索链路（Vue Flow 因果图） -->
    <div v-if="activeTab === 'graph'">
      <TaskExplorationGraph
        :nodes="graphData.nodes"
        :edges="graphData.edges"
        :anchors="graphData.anchors"
        @open-traffic="openTrafficById"
      />
    </div>

    <!-- 页签 3：发现与复测 -->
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

    <!-- 页签 4：流量录制 -->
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
            class="transition-colors hover:bg-[#0F172A]/80 cursor-pointer"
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

    <!-- 页签 5：人工介入（人在环路） -->
    <Card v-if="activeTab === 'intervene'" class="space-y-4">
      <div class="flex items-center gap-2 border-b border-[#1E293B] pb-3">
        <MessageSquarePlus class="h-4 w-4 text-amber-400" />
        <div>
          <h2 class="text-sm font-semibold text-slate-100">人在环路 · 实时人工介入</h2>
          <p class="text-[11px] text-slate-400">
            任务运行中可随时发送新线索、测试账号或策略调整指令，系统将立即注入 Planner 下一轮规划。
          </p>
        </div>
      </div>

      <!-- 历史介入与响应流 -->
      <div class="max-h-80 space-y-2.5 overflow-y-auto rounded-xl border border-[#1E293B] bg-[#020617]/80 p-4">
        <div v-if="!hintHistory.length" class="py-8 text-center text-xs text-slate-500">
          暂无人工提示记录。您可以在下方输入提示，随时引导 AI 调整探索方向。
        </div>
        <div
          v-for="item in hintHistory"
          :key="item.id"
          class="rounded-xl border p-3 text-xs"
          :class="
            item.type === 'human_hint'
              ? 'border-amber-500/40 bg-amber-500/10 text-amber-100'
              : 'border-[#1E293B] bg-[#0F172A]/80 text-slate-300'
          "
        >
          <div class="mb-1 flex items-center justify-between gap-2">
            <Badge :variant="item.type === 'human_hint' ? 'amber' : 'cyan'">
              {{ item.type === 'human_hint' ? '人工提示' : 'Planner 响应' }}
            </Badge>
            <span class="font-mono-code text-[10px] text-slate-400">{{ formatTime(item.created_at) }}</span>
          </div>
          <div class="font-medium">{{ item.title }}</div>
          <p v-if="item.summary || item.detail" class="mt-1 whitespace-pre-wrap text-slate-300">
            {{ item.summary || item.detail }}
          </p>
        </div>
      </div>

      <!-- 快捷提示 -->
      <div class="flex flex-wrap gap-1.5">
        <button
          v-for="sample in quickHints"
          :key="sample"
          type="button"
          class="rounded-md border border-[#1E293B] bg-[#020617] px-2.5 py-1 text-[11px] text-slate-400 transition-colors hover:border-amber-500/40 hover:text-amber-300 cursor-pointer"
          @click="hintText = sample"
        >
          + {{ sample }}
        </button>
      </div>

      <!-- 输入框 -->
      <div class="flex flex-col gap-2.5 sm:flex-row">
        <textarea
          v-model="hintText"
          rows="2"
          placeholder="输入给 AI Planner 的新线索或探索指导（如：新增 H5 入口地址、邀请码、重点关注的绕过点）..."
          class="flex-1 rounded-xl border border-[#1E293B] bg-[#020617] px-3.5 py-2.5 text-sm text-slate-100 placeholder:text-slate-500 focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20"
          @keydown.ctrl.enter="handleSendHint"
        />
        <Button
          variant="primary"
          class="sm:self-end"
          :disabled="sendingHint || !hintText.trim()"
          @click="handleSendHint"
        >
          <Send class="h-4 w-4" />
          <span>{{ sendingHint ? '正在注入...' : '发送提示' }}</span>
        </Button>
      </div>
    </Card>

    <TrafficReplayDrawer
      :open="drawerOpen"
      :record="selectedTraffic"
      @close="drawerOpen = false"
    />
  </div>
</template>
