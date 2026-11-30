<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  AlertCircle,
  Bot,
  Brain,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Cpu,
  ListChecks,
  MessageSquare,
  RefreshCw,
  Wrench,
  XCircle,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import TaskMainAgentChat from '@/components/TaskMainAgentChat.vue'
import { listTaskAgentTraces } from '@/api/client'
import { TODO_STATUS_META } from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import type { ActivityEvent, AgentTraceRecord, ChatMessage, Intent, Task, TodoItem } from '@/api/types'

const props = defineProps<{
  taskId: string
  task: Task | null
  chatMessages: ChatMessage[]
  activities: ActivityEvent[]
  intents: Intent[]
  todos?: TodoItem[]
}>()

const showPlannerTodos = ref(false)
const plannerTodoList = computed(() => props.todos || [])
const plannerTodoDone = computed(() => plannerTodoList.value.filter((t) => t.status === 'done').length)

const emit = defineEmits<{
  updated: []
  openSideQuestion: []
  inspectExecution: [act: ActivityEvent]
  feedback: [message: string]
  error: [message: string]
}>()

// 左侧当前选中的 Agent：'mainagent' | 'planner' | 'worker-1' | ...
const selectedAgentId = ref<string>('mainagent')
const plannerTraces = ref<AgentTraceRecord[]>([])
const loadingPlannerTraces = ref(false)
const expandedPlannerRounds = ref<Record<string, boolean>>({})
let plannerTraceTimer: ReturnType<typeof setTimeout> | null = null

async function loadPlannerTraces() {
  if (!props.taskId) return
  loadingPlannerTraces.value = true
  try {
    const res = await listTaskAgentTraces(props.taskId, {
      role: 'planner',
      includeDetail: true,
      limit: 500,
    })
    plannerTraces.value = res.traces
  } catch {
    // 兼容旧版后端或离线模式：静默回退到 activities
  } finally {
    loadingPlannerTraces.value = false
  }
}

function scheduleLoadPlannerTraces() {
  if (plannerTraceTimer) clearTimeout(plannerTraceTimer)
  plannerTraceTimer = setTimeout(() => {
    plannerTraceTimer = null
    loadPlannerTraces()
  }, 400)
}

onMounted(() => {
  loadPlannerTraces()
})

onBeforeUnmount(() => {
  if (plannerTraceTimer) {
    clearTimeout(plannerTraceTimer)
    plannerTraceTimer = null
  }
})

watch(
  () => props.taskId,
  () => {
    plannerTraces.value = []
    expandedPlannerRounds.value = {}
    loadPlannerTraces()
  },
)

watch(
  () => [selectedAgentId.value, props.activities.length],
  ([agentId]) => {
    if (agentId === 'planner') {
      scheduleLoadPlannerTraces()
    }
  },
)

function stripWakeupPrefix(text: string): { wakeup: string; body: string } {
  const trimmed = text.trim()
  const m = trimmed.match(/^【唤醒：([^】]+)】\s*([\s\S]*)$/)
  if (m) {
    return { wakeup: m[1].trim(), body: (m[2] || '').trim() }
  }
  return { wakeup: '', body: trimmed }
}

function parseRoundNumber(runRef?: string): number | null {
  if (!runRef) return null
  const m = runRef.match(/round_(\d+)/i)
  return m ? Number(m[1]) : null
}

function togglePlannerRound(key: string) {
  expandedPlannerRounds.value = {
    ...expandedPlannerRounds.value,
    [key]: !expandedPlannerRounds.value[key],
  }
}

interface PlannerRoundGroup {
  key: string
  roundNum: number
  triggerReason: string
  createdAt: string
  thinkings: string[]
  tools: Array<{
    stepId: string
    toolName: string
    isError: boolean
    arguments: string
    summary: string
    detail: string
    createdAt: string
  }>
  errors: string[]
  toolSummaryBadges: Array<{ name: string; count: number; hasError: boolean }>
  primaryAct: ActivityEvent | null
}

// Planner 按真实轮次聚合（合并 agent_traces 工具调用 + planner_think，兼容无 trace 的旧历史任务）
const plannerRounds = computed<PlannerRoundGroup[]>(() => {
  const groupMap = new Map<string, PlannerRoundGroup>()

  const ensureGroup = (roundNum: number, createdAt: string): PlannerRoundGroup => {
    const key = `round_${roundNum}`
    let g = groupMap.get(key)
    if (!g) {
      g = {
        key,
        roundNum,
        triggerReason: '',
        createdAt,
        thinkings: [],
        tools: [],
        errors: [],
        toolSummaryBadges: [],
        primaryAct: null,
      }
      groupMap.set(key, g)
    }
    if (createdAt && (!g.createdAt || createdAt > g.createdAt)) {
      g.createdAt = createdAt
    }
    return g
  }

  // 1. 先聚合 PG 持久化的结构化 agent_traces（含纯工具调用轮次 & 错误）
  for (const tr of plannerTraces.value) {
    const rNum = parseRoundNumber(tr.run_ref) ?? 0
    const g = ensureGroup(rNum, tr.created_at)
    if (tr.kind === 'thinking') {
      const raw = (tr.detail || tr.summary || '').trim()
      if (raw) {
        const { wakeup, body } = stripWakeupPrefix(raw)
        if (wakeup && !g.triggerReason) g.triggerReason = wakeup
        if (body && !g.thinkings.includes(body)) g.thinkings.push(body)
      }
    } else if (tr.kind === 'tool_result') {
      g.tools.push({
        stepId: tr.step_id,
        toolName: tr.tool_name || 'tool',
        isError: Boolean(tr.is_error),
        arguments: tr.arguments || '',
        summary: tr.summary || '',
        detail: tr.detail || '',
        createdAt: tr.created_at,
      })
    } else if (tr.kind === 'error') {
      const msg = (tr.detail || tr.summary || '').trim()
      if (msg) g.errors.push(msg)
    }
  }

  // 2. 合并实时活动流中的 planner_think（补充 trigger_reason 及兼容无 agent_traces 的旧任务）
  const thinkActs = props.activities
    .filter((a) => a.type === 'planner_think')
    .slice()
    .sort((a, b) => new Date(a.created_at).getTime() - new Date(b.created_at).getTime())

  for (let idx = 0; idx < thinkActs.length; idx++) {
    const act = thinkActs[idx]
    const meta = act.metadata || {}
    const rNum = typeof meta.round === 'number' ? meta.round : idx + 1
    const g = ensureGroup(rNum, act.created_at)
    if (!g.primaryAct) g.primaryAct = act
    const metaTrigger = typeof meta.trigger_reason === 'string' ? meta.trigger_reason.trim() : ''
    const raw = (act.summary || act.detail || act.title || '').trim()
    const { wakeup, body } = stripWakeupPrefix(raw)
    if (!g.triggerReason) {
      g.triggerReason = metaTrigger || wakeup
    }
    if (body && !g.thinkings.some((t) => t === body || t.startsWith(body.slice(0, 40)))) {
      g.thinkings.push(body)
    }
  }

  // 3. 按时间正序重编严格单调递增的展示轮次号（避免旧任务重试/缺失 round 元数据时出现 5 -> 2 跳动），再倒序展示
  const chronological = Array.from(groupMap.values())
    .map((g) => {
      const counts = new Map<string, { count: number; hasError: boolean }>()
      for (const tool of g.tools) {
        const cur = counts.get(tool.toolName) || { count: 0, hasError: false }
        cur.count++
        if (tool.isError) cur.hasError = true
        counts.set(tool.toolName, cur)
      }
      g.toolSummaryBadges = Array.from(counts.entries()).map(([name, info]) => ({
        name,
        count: info.count,
        hasError: info.hasError,
      }))
      return g
    })
    .sort((a, b) => new Date(a.createdAt).getTime() - new Date(b.createdAt).getTime() || a.roundNum - b.roundNum)

  return chronological
    .map((g, idx) => ({
      ...g,
      roundNum: idx + 1,
    }))
    .reverse()
})

// 按不同 Worker 独立分组（只读，各自展示自己的工具执行输入输出轨迹）
const workerGroups = computed(() => {
  const map = new Map<
    string,
    {
      id: string
      runningIntent: Intent | null
      totalIntents: number
      tools: ActivityEvent[]
      lastActiveAt: string
    }
  >()

  const ensureWorker = (id: string) => {
    let g = map.get(id)
    if (!g) {
      g = { id, runningIntent: null, totalIntents: 0, tools: [], lastActiveAt: '' }
      map.set(id, g)
    }
    return g
  }

  for (const intent of props.intents) {
    const w = intent.worker?.trim()
    if (!w) continue
    const g = ensureWorker(w)
    g.totalIntents++
    if (intent.status === 'running') {
      g.runningIntent = intent
    }
    if (intent.updated_at && intent.updated_at > g.lastActiveAt) {
      g.lastActiveAt = intent.updated_at
    }
  }

  for (const act of props.activities) {
    if (act.type !== 'worker_tool_result') continue
    const w = (act.worker || act.actor || '').trim()
    if (!w || w === 'planner' || w === 'engine') continue
    const g = ensureWorker(w)
    g.tools.push(act)
    if (act.created_at > g.lastActiveAt) {
      g.lastActiveAt = act.created_at
    }
  }

  return Array.from(map.values())
    .map((g) => ({
      ...g,
      tools: g.tools.sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime()),
    }))
    .sort((a, b) => a.id.localeCompare(b.id, undefined, { numeric: true }))
})

const selectedWorker = computed(() => workerGroups.value.find((w) => w.id === selectedAgentId.value) ?? null)

function getToolName(act: ActivityEvent): string {
  return act.tool_name || (typeof act.metadata?.tool === 'string' ? act.metadata.tool : 'tool')
}

function getToolOk(act: ActivityEvent): boolean {
  if (typeof act.metadata?.ok === 'boolean') return act.metadata.ok
  return true
}

function getToolDuration(act: ActivityEvent): number | null {
  const v = act.metadata?.duration_ms
  return typeof v === 'number' && v >= 0 ? v : null
}

function compactText(raw: unknown, maxLen = 140): string {
  if (!raw) return '—'
  const str = (typeof raw === 'string' ? raw : JSON.stringify(raw)).replace(/\s+/g, ' ').trim()
  if (!str) return '—'
  return str.length > maxLen ? `${str.slice(0, maxLen)}…` : str
}
</script>

<template>
  <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
    <!-- 左侧：统一 Agent 角色列表（主控 / Planner / 各 Worker） -->
    <div class="lg:col-span-3">
      <Card :padded="false" class="p-3 space-y-3">
        <div class="px-1.5 pt-0.5">
          <div class="text-xs font-semibold text-neutral-950">运行 Agent 列表</div>
          <div class="mt-0.5 text-xs text-neutral-500">主控可实时交互，Planner 与各 Worker 为只读轨迹视图</div>
        </div>

        <!-- 主控与规划器 -->
        <div class="space-y-1">
          <button
            type="button"
            class="flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-2 text-left transition-colors cursor-pointer"
            :class="
              selectedAgentId === 'mainagent'
                ? 'border-neutral-950 bg-neutral-950 text-white'
                : 'border-transparent bg-neutral-50 text-neutral-800 hover:border-neutral-300 hover:bg-neutral-100'
            "
            @click="selectedAgentId = 'mainagent'"
          >
            <div class="flex min-w-0 items-center gap-2">
              <MessageSquare
                class="h-3.5 w-3.5 shrink-0"
                :class="selectedAgentId === 'mainagent' ? 'text-white' : 'text-neutral-700'"
              />
              <div class="min-w-0">
                <div class="truncate text-xs font-semibold">MainAgent 主控</div>
                <div
                  class="text-[11px]"
                  :class="selectedAgentId === 'mainagent' ? 'text-neutral-300' : 'text-neutral-500'"
                >
                  可对话下发指令
                </div>
              </div>
            </div>
            <span
              class="shrink-0 rounded-md border px-2 py-0.5 text-[11px] font-medium"
              :class="
                selectedAgentId === 'mainagent'
                  ? 'border-white/25 bg-white/15 text-white'
                  : 'border-neutral-300 bg-white text-neutral-700'
              "
            >
              交互
            </span>
          </button>

          <button
            type="button"
            class="flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-2 text-left transition-colors cursor-pointer"
            :class="
              selectedAgentId === 'planner'
                ? 'border-neutral-950 bg-neutral-950 text-white'
                : 'border-transparent bg-neutral-50 text-neutral-800 hover:border-neutral-300 hover:bg-neutral-100'
            "
            @click="selectedAgentId = 'planner'"
          >
            <div class="flex min-w-0 items-center gap-2">
              <Brain
                class="h-3.5 w-3.5 shrink-0"
                :class="selectedAgentId === 'planner' ? 'text-white' : 'text-neutral-700'"
              />
              <div class="min-w-0">
                <div class="truncate text-xs font-semibold">Planner 规划器</div>
                <div
                  class="text-[11px]"
                  :class="selectedAgentId === 'planner' ? 'text-neutral-300' : 'text-neutral-500'"
                >
                  按轮次汇总规划轨迹
                </div>
              </div>
            </div>
            <span
              class="shrink-0 rounded-md border px-2 py-0.5 font-mono-code text-[11px] tabular-nums"
              :class="
                selectedAgentId === 'planner'
                  ? 'border-white/25 bg-white/15 text-white'
                  : 'border-neutral-200 bg-white text-neutral-700'
              "
            >
              {{ plannerRounds.length }} 轮
            </span>
          </button>
        </div>

        <!-- 独立区分的 Worker 列表 -->
        <div class="space-y-1.5 border-t border-neutral-200 pt-2.5">
          <div class="flex items-center justify-between px-1.5 text-[11px] font-semibold uppercase tracking-wider text-neutral-500">
            <span>执行 Worker</span>
            <span class="font-mono-code tabular-nums">{{ workerGroups.length }} 个</span>
          </div>

          <div v-if="!workerGroups.length" class="px-2 py-3 text-center text-xs text-neutral-500">
            任务派发意图后将按 Worker 独立列出
          </div>

          <div v-else class="max-h-[420px] space-y-1 overflow-y-auto pr-0.5">
            <button
              v-for="w in workerGroups"
              :key="w.id"
              type="button"
              class="flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-2 text-left transition-colors cursor-pointer"
              :class="
                selectedAgentId === w.id
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-transparent bg-neutral-50 text-neutral-800 hover:border-neutral-300 hover:bg-neutral-100'
              "
              @click="selectedAgentId = w.id"
            >
              <div class="flex min-w-0 items-center gap-2">
                <span
                  class="h-2 w-2 shrink-0 rounded-full"
                  :class="w.runningIntent ? 'bg-emerald-500 animate-pulse' : 'bg-neutral-400'"
                />
                <div class="min-w-0">
                  <div class="truncate font-mono-code text-xs font-medium">{{ w.id }}</div>
                  <div
                    class="truncate text-[11px]"
                    :class="selectedAgentId === w.id ? 'text-neutral-300' : 'text-neutral-500'"
                  >
                    {{ w.runningIntent ? w.runningIntent.title : `已执行 ${w.tools.length} 次工具` }}
                  </div>
                </div>
              </div>
              <span
                class="shrink-0 rounded-md border px-2 py-0.5 font-mono-code text-[11px] tabular-nums"
                :class="
                  selectedAgentId === w.id
                    ? 'border-white/25 bg-white/15 text-white'
                    : 'border-neutral-200 bg-white text-neutral-700'
                "
              >
                {{ w.tools.length }}
              </span>
            </button>
          </div>
        </div>
      </Card>
    </div>

    <!-- 右侧：选中 Agent 的主视图 -->
    <div class="lg:col-span-9">
      <!-- 1. MainAgent 可交互主控台 -->
      <TaskMainAgentChat
        v-if="selectedAgentId === 'mainagent'"
        :task-id="props.taskId"
        :messages="props.chatMessages"
        @updated="emit('updated')"
        @open-side-question="emit('openSideQuestion')"
        @feedback="(msg) => emit('feedback', msg)"
        @error="(msg) => emit('error', msg)"
      />

      <!-- 2. Planner 只读轮次轨迹（汇总所有轮次在一个视图内） -->
      <Card
        v-else-if="selectedAgentId === 'planner'"
        class="space-y-3"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
          <div class="flex items-center gap-2">
            <Brain class="h-4 w-4 text-neutral-700" />
            <div>
              <h3 class="text-sm font-semibold text-neutral-950">Planner 规划器轨迹（只读）</h3>
              <p class="mt-0.5 text-xs text-neutral-500">
                按唤醒轮次汇总 Planner 的全局态势判断与意图派发决策；如需干预请切至「MainAgent 主控」
              </p>
            </div>
          </div>
          <div class="flex items-center gap-2">
            <Button
              variant="ghost"
              size="sm"
              class="h-8 px-2 text-xs"
              :disabled="loadingPlannerTraces"
              title="刷新 Planner 持久化执行轨迹"
              @click="loadPlannerTraces"
            >
              <RefreshCw class="h-3.5 w-3.5" :class="loadingPlannerTraces && 'animate-spin'" />
            </Button>
            <Button
              variant="outline"
              size="sm"
              class="h-8 px-2.5 text-xs"
              @click="showPlannerTodos = !showPlannerTodos"
            >
              <ListChecks class="h-3.5 w-3.5 text-neutral-700" />
              <span>{{ showPlannerTodos ? '收起规划待办' : '查看规划待办' }}</span>
              <Badge variant="slate" class="font-mono-code text-[11px]">
                {{ plannerTodoDone }}/{{ plannerTodoList.length }}
              </Badge>
            </Button>
            <Badge variant="default" class="font-mono-code text-[11px]">共 {{ plannerRounds.length }} 轮</Badge>
          </div>
        </div>

        <!-- Planner 内部规划待办（按需展开查询，不干扰总览目标进度） -->
        <div
          v-if="showPlannerTodos"
          class="rounded-xl border border-neutral-200 bg-neutral-50 p-3 space-y-2"
        >
          <div class="flex items-center justify-between text-xs">
            <span class="font-semibold text-neutral-900">Planner 内部规划待办（TodoList）</span>
            <span class="font-mono-code text-neutral-500 tabular-nums">
              已完成 {{ plannerTodoDone }} / {{ plannerTodoList.length }}
            </span>
          </div>
          <div v-if="!plannerTodoList.length" class="py-3 text-center text-xs text-neutral-500">
            Planner 暂未创建内部待办项。
          </div>
          <div v-else class="max-h-52 space-y-1.5 overflow-y-auto pr-1">
            <div
              v-for="todo in plannerTodoList"
              :key="todo.id"
              class="flex items-start justify-between gap-2 rounded-lg border border-neutral-200 bg-white px-3 py-2 text-xs"
            >
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-1.5">
                  <Badge :variant="TODO_STATUS_META[todo.status]?.badge ?? 'slate'" class="text-[11px]">
                    {{ TODO_STATUS_META[todo.status]?.label ?? todo.status }}
                  </Badge>
                  <span class="font-medium text-neutral-950">{{ todo.title }}</span>
                  <Badge v-if="todo.worker" variant="outline" class="font-mono-code text-[11px]">
                    {{ todo.worker }}
                  </Badge>
                </div>
                <p v-if="todo.note" class="mt-1 text-xs text-neutral-600">{{ todo.note }}</p>
              </div>
            </div>
          </div>
        </div>

        <div v-if="!plannerRounds.length" class="py-12 text-center text-xs text-neutral-500">
          暂无 Planner 轮次思考记录，启动任务后将按轮次实时沉淀于此。
        </div>

        <div v-else class="max-h-[600px] space-y-2.5 overflow-y-auto pr-1">
          <div
            v-for="item in plannerRounds"
            :key="item.key"
            class="rounded-xl border border-neutral-200 bg-neutral-50/70 p-3.5 transition-colors hover:border-neutral-300 hover:bg-white"
          >
            <!-- 轮次头部：Round #N + 唤醒原因（不重复）+ 工具调用胶囊 + 展开切换 -->
            <div
              class="flex flex-wrap items-start justify-between gap-2 cursor-pointer"
              @click="togglePlannerRound(item.key)"
            >
              <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                <Badge variant="default" class="font-mono-code text-[11px]">
                  Round #{{ item.roundNum }}
                </Badge>
                <span v-if="item.triggerReason" class="text-xs font-medium text-neutral-700">
                  {{ item.triggerReason }}
                </span>
                <Badge
                  v-for="tb in item.toolSummaryBadges"
                  :key="tb.name"
                  :variant="tb.hasError ? 'coral' : 'cyan'"
                  class="font-mono-code text-[11px]"
                >
                  <Wrench class="h-3 w-3" />
                  <span>{{ tb.name }}</span>
                  <span v-if="tb.count > 1" class="opacity-80">×{{ tb.count }}</span>
                </Badge>
                <Badge v-if="item.errors.length" variant="coral" class="text-[11px]">
                  <AlertCircle class="h-3 w-3" />
                  <span>错误 ×{{ item.errors.length }}</span>
                </Badge>
              </div>
              <div class="flex shrink-0 items-center gap-2">
                <span class="font-mono-code text-xs text-neutral-500">{{ formatTime(item.createdAt) }}</span>
                <ChevronUp v-if="expandedPlannerRounds[item.key]" class="h-4 w-4 text-neutral-500" />
                <ChevronDown v-else class="h-4 w-4 text-neutral-500" />
              </div>
            </div>

            <!-- 思考内容（折叠时显示精简 3 行，展开时显示当轮全部子回合完整思考） -->
            <div v-if="item.thinkings.length" class="mt-2 space-y-2">
              <p
                v-if="!expandedPlannerRounds[item.key]"
                class="line-clamp-3 whitespace-pre-wrap text-xs leading-relaxed text-neutral-800 cursor-pointer"
                @click="togglePlannerRound(item.key)"
              >
                {{ item.thinkings[0] }}
              </p>
              <template v-else>
                <div
                  v-for="(th, idx) in item.thinkings"
                  :key="`${item.key}_th_${idx}`"
                  class="rounded-lg border border-neutral-200/80 bg-white px-3 py-2 text-xs leading-relaxed text-neutral-800 whitespace-pre-wrap"
                >
                  <div v-if="item.thinkings.length > 1" class="mb-1 font-mono-code text-[10px] font-semibold text-neutral-400">
                    子回合思考 #{{ idx + 1 }}
                  </div>
                  {{ th }}
                </div>
              </template>
            </div>
            <p
              v-else-if="item.tools.length"
              class="mt-2 text-xs italic text-neutral-500"
            >
              本轮仅执行工具调用（无额外文本思考），点击展开查看 {{ item.tools.length }} 次工具调用明细。
            </p>

            <!-- 错误摘要 -->
            <div
              v-if="item.errors.length"
              class="mt-2 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700"
            >
              {{ item.errors[0] }}
            </div>

            <!-- 展开态：当轮所有工具调用入参 & 返回明细 -->
            <div
              v-if="expandedPlannerRounds[item.key] && item.tools.length"
              class="mt-2.5 space-y-1.5 border-t border-neutral-200 pt-2.5"
            >
              <div class="text-[11px] font-semibold text-neutral-500">
                本轮工具执行明细（{{ item.tools.length }} 次）
              </div>
              <div
                v-for="tool in item.tools"
                :key="tool.stepId"
                class="rounded-lg border border-neutral-200 bg-white px-3 py-2 text-xs"
              >
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="flex items-center gap-1.5">
                    <CheckCircle2 v-if="!tool.isError" class="h-3.5 w-3.5 text-emerald-600" />
                    <XCircle v-else class="h-3.5 w-3.5 text-red-600" />
                    <span class="font-mono-code font-semibold text-neutral-950">{{ tool.toolName }}</span>
                  </div>
                  <span class="font-mono-code text-[11px] text-neutral-400">{{ formatTime(tool.createdAt) }}</span>
                </div>
                <div v-if="tool.arguments" class="mt-1 truncate font-mono-code text-[11px] text-neutral-500" :title="tool.arguments">
                  入参：{{ compactText(tool.arguments, 180) }}
                </div>
                <div v-if="tool.detail || tool.summary" class="mt-1 whitespace-pre-wrap break-all font-mono-code text-[11px] text-neutral-700">
                  返回：{{ compactText(tool.detail || tool.summary, 320) }}
                </div>
              </div>
            </div>
          </div>
        </div>
      </Card>

      <!-- 3. 单个 Worker 只读执行轨迹（精简工具输入输出判断，点击可看右侧抽屉完整详情） -->
      <Card
        v-else-if="selectedWorker"
        class="space-y-3"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
          <div class="flex items-center gap-2">
            <Cpu class="h-4 w-4 text-neutral-700" />
            <div>
              <div class="flex items-center gap-2">
                <h3 class="font-mono-code text-sm font-semibold text-neutral-950">{{ selectedWorker.id }}</h3>
                <Badge :variant="selectedWorker.runningIntent ? 'emerald' : 'slate'" class="text-[11px]">
                  {{ selectedWorker.runningIntent ? '执行中' : '空闲 / 已完成' }}
                </Badge>
              </div>
              <p class="mt-0.5 text-xs text-neutral-500">
                {{
                  selectedWorker.runningIntent
                    ? `当前意图：${selectedWorker.runningIntent.title}`
                    : '只读轨迹视图：展示该 Worker 的工具调用精简输入输出，点击任意记录查看完整详情'
                }}
              </p>
            </div>
          </div>
          <Badge variant="slate" class="font-mono-code text-[11px]">
            {{ selectedWorker.tools.length }} 次工具调用
          </Badge>
        </div>

        <div v-if="!selectedWorker.tools.length" class="py-12 text-center text-xs text-neutral-500">
          该 Worker 暂未产生工具调用记录。
        </div>

        <div v-else class="max-h-[600px] space-y-2 overflow-y-auto pr-1">
          <div
            v-for="act in selectedWorker.tools"
            :key="act.id"
            class="rounded-xl border border-neutral-200 bg-neutral-50/70 p-3 transition-colors hover:border-neutral-400 hover:bg-white cursor-pointer"
            @click="emit('inspectExecution', act)"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2">
                <CheckCircle2 v-if="getToolOk(act)" class="h-3.5 w-3.5 text-emerald-600" />
                <XCircle v-else class="h-3.5 w-3.5 text-red-600" />
                <span class="inline-flex items-center gap-1 rounded-md border border-neutral-300 bg-white px-2 py-0.5 font-mono-code text-xs font-medium text-neutral-900">
                  <Wrench class="h-3 w-3 text-neutral-600" />
                  {{ getToolName(act) }}
                </span>
                <span
                  v-if="getToolDuration(act) !== null"
                  class="font-mono-code text-xs text-neutral-500 tabular-nums"
                >
                  {{ getToolDuration(act) }} ms
                </span>
              </div>
              <span class="font-mono-code text-xs text-neutral-500">{{ formatTime(act.created_at) }}</span>
            </div>

            <div class="mt-2 grid grid-cols-1 gap-1.5 text-xs font-mono-code">
              <div class="flex items-baseline gap-2 truncate text-neutral-800">
                <span class="shrink-0 text-[11px] font-semibold text-neutral-500">入参</span>
                <span class="truncate">{{ compactText(act.metadata?.arguments, 130) }}</span>
              </div>
              <div class="flex items-baseline gap-2 truncate text-neutral-600">
                <span class="shrink-0 text-[11px] font-semibold text-neutral-500">返回</span>
                <span class="truncate">{{ compactText(act.metadata?.result_preview || act.summary || act.detail, 130) }}</span>
              </div>
            </div>
          </div>
        </div>
      </Card>

      <Card v-else class="p-12 text-center text-xs text-neutral-500">
        <Bot class="mx-auto mb-2 h-8 w-8 text-neutral-400" />
        请在左侧选择要查看的 Agent
      </Card>
    </div>
  </div>
</template>
