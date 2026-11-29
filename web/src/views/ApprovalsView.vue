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
  RefreshCw,
  Search,
  ShieldAlert,
  ShieldCheck,
  ShieldOff,
  UserCheck,
  X,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import { decideApproval, listGlobalApprovals, listTasks } from '@/api/client'
import { APPROVAL_STATUS_META, INTERCEPT_MODE_META } from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import type { ApprovalDecision, ApprovalRecord, InterceptMode, Task } from '@/api/types'

const emit = defineEmits<{
  openTask: [taskId: string]
  pendingCountChange: [count: number]
}>()

type StatusFilter = 'all' | 'pending' | 'approved' | 'rejected' | 'custody'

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

let pollTimer: ReturnType<typeof setInterval> | null = null

function isCustodyDecision(rec: ApprovalRecord): boolean {
  return (
    rec.decision_by === 'custody_agent' ||
    rec.status === 'auto_approved' ||
    rec.status === 'auto_rejected'
  )
}

// 顶部 KPI 汇总（基于全局记录）
const kpiStats = computed(() => {
  let pending = 0
  let humanApproved = 0
  let custodyApproved = 0
  let humanRejected = 0
  let custodyRejected = 0

  for (const item of approvals.value) {
    if (item.status === 'pending') pending++
    else if (item.status === 'approved') humanApproved++
    else if (item.status === 'auto_approved') custodyApproved++
    else if (item.status === 'rejected') humanRejected++
    else if (item.status === 'auto_rejected') custodyRejected++
  }

  return {
    total: approvals.value.length,
    pending,
    humanApproved,
    custodyApproved,
    rejectedTotal: humanRejected + custodyRejected,
    humanRejected,
    custodyRejected,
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
      return rec.status === 'rejected' || rec.status === 'auto_rejected'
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

onMounted(() => {
  loadAll()
  pollTimer = setInterval(() => {
    loadAll(true)
  }, 8000)
})

onBeforeUnmount(() => {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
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
        </div>
        <p class="mt-0.5 text-xs text-slate-400">
          全局汇聚所有评估任务的高危工具调用拦截队列、人工放行决策与 Agent 高危托管研判审计日志
        </p>
      </div>
      <div class="flex items-center gap-2">
        <Button variant="outline" size="sm" :disabled="loading" @click="loadAll(false)">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>一键刷新</span>
        </Button>
      </div>
    </div>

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
          人工拒绝 {{ kpiStats.humanRejected }} · 托管拦截 {{ kpiStats.custodyRejected }}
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
          当任务开启「人工审批」或「Agent 托管」模式并命中高频压测、敏感路径或外部 MCP 调用时，待审卡片将自动置顶展示。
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
              <Badge :variant="isCustodyDecision(item) ? 'purple' : 'amber'" class="text-[10px]">
                <Bot v-if="isCustodyDecision(item)" class="h-3 w-3" />
                <UserCheck v-else class="h-3 w-3" />
                <span>{{ isCustodyDecision(item) ? 'Agent 高危托管' : '人工审批' }}</span>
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
              <span v-if="item.decision_by && !isCustodyDecision(item)" class="text-slate-400">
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
              isCustodyDecision(item)
                ? 'border-purple-500/25 bg-purple-500/[0.07] text-purple-100'
                : 'border-[#1E293B] bg-[#0F172A]/70 text-slate-200'
            "
          >
            <span
              class="font-medium"
              :class="isCustodyDecision(item) ? 'text-purple-300' : 'text-slate-400'"
            >
              {{ isCustodyDecision(item) ? 'Agent 托管研判理由：' : '人工审批备注：' }}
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
  </div>
</template>
