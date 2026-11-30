<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  ArrowRight,
  Clock,
  Copy,
  Cpu,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Search,
  Square,
} from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import FilterBar from '@/components/ui/FilterBar.vue'
import Input from '@/components/ui/Input.vue'
import PageHeader from '@/components/ui/PageHeader.vue'
import Table from '@/components/ui/Table.vue'
import { listTasks, pauseTask, resumeTask, startTask, stopTask } from '@/api/client'
import { TASK_STATUS_META } from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import type { Task, TaskStatus, TestTemplate } from '@/api/types'

defineProps<{
  templates: TestTemplate[]
}>()

const emit = defineEmits<{
  openCreateTask: []
  openTask: [taskId: string]
  cloneTask: [task: Task]
}>()

const tasks = ref<Task[]>([])
const loading = ref(false)
const keyword = ref('')
const statusFilter = ref<'all' | TaskStatus>('all')
const busyTaskId = ref<string | null>(null)
const errorMsg = ref('')
const nowTs = ref(Date.now())
let pollTimer: ReturnType<typeof setInterval> | null = null
let clockTimer: ReturnType<typeof setInterval> | null = null

function formatDuration(task: Task): string {
  const startRaw = task.started_at || (task.status !== 'pending' ? task.created_at : '')
  if (!startRaw) return '—'
  const startMs = new Date(startRaw).getTime()
  if (Number.isNaN(startMs)) return '—'
  const endMs = task.finished_at
    ? new Date(task.finished_at).getTime()
    : task.status === 'running' || task.status === 'wrapping_up'
      ? nowTs.value
      : task.updated_at
        ? new Date(task.updated_at).getTime()
        : nowTs.value
  const diffSec = Math.max(0, Math.floor((endMs - startMs) / 1000))
  if (diffSec < 60) return `${diffSec}s`
  const mins = Math.floor(diffSec / 60)
  const secs = diffSec % 60
  if (mins < 60) return `${mins}m ${String(secs).padStart(2, '0')}s`
  const hrs = Math.floor(mins / 60)
  const remMins = mins % 60
  return `${hrs}h ${String(remMins).padStart(2, '0')}m`
}

function formatTokens(n?: number): string {
  const v = n ?? 0
  if (v <= 0) return '0'
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(2)}M`
  if (v >= 1_000) return `${(v / 1_000).toFixed(1)}K`
  return String(v)
}

const hasActiveTasks = computed(() =>
  tasks.value.some((t) => t.status === 'running' || t.status === 'wrapping_up'),
)

async function loadTasks(silent = false) {
  if (!silent) {
    loading.value = true
    errorMsg.value = ''
  }
  try {
    tasks.value = await listTasks()
  } catch (err) {
    if (!silent) {
      errorMsg.value = err instanceof Error ? err.message : '拉取任务列表失败'
    }
  } finally {
    if (!silent) {
      loading.value = false
    }
  }
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  if (clockTimer) {
    clearInterval(clockTimer)
    clockTimer = null
  }
}

watch(hasActiveTasks, (active) => {
  if (active) {
    if (!pollTimer) {
      pollTimer = setInterval(() => {
        loadTasks(true)
      }, 5000)
    }
    if (!clockTimer) {
      clockTimer = setInterval(() => {
        nowTs.value = Date.now()
      }, 1000)
    }
  } else {
    stopPolling()
  }
})

const filteredTasks = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return tasks.value.filter((t) => {
    if (statusFilter.value !== 'all' && t.status !== statusFilter.value) return false
    if (!kw) return true
    return (
      t.name.toLowerCase().includes(kw) ||
      t.target_url.toLowerCase().includes(kw) ||
      t.id.toLowerCase().includes(kw)
    )
  })
})

async function handleAction(task: Task, action: 'start' | 'pause' | 'resume' | 'stop') {
  busyTaskId.value = task.id
  errorMsg.value = ''
  try {
    if (action === 'start') await startTask(task.id)
    if (action === 'pause') await pauseTask(task.id)
    if (action === 'resume') await resumeTask(task.id)
    if (action === 'stop') await stopTask(task.id)
    await loadTasks()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '操作任务失败'
  } finally {
    busyTaskId.value = null
  }
}

onMounted(() => {
  loadTasks()
})

onBeforeUnmount(() => {
  stopPolling()
})

defineExpose({ refresh: () => loadTasks(false) })
</script>

<template>
  <div class="space-y-5">
    <PageHeader
      title="评估任务"
      subtitle="通过测试模板下发 AI 自主探索任务，实时跟踪执行过程、探索链路与发现短板"
    >
      <template #badge>
        <Badge v-if="hasActiveTasks" variant="cyan">
          <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-blue-600" />
          <span>每 5s 自动同步</span>
        </Badge>
      </template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadTasks(false)">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="emit('openCreateTask')">
          <Plus class="h-4 w-4" />
          <span>新建评估任务</span>
        </Button>
      </template>
    </PageHeader>

    <div
      v-if="errorMsg"
      class="rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-xs text-red-700"
    >
      {{ errorMsg }}
    </div>

    <!-- 统一筛选栏 -->
    <FilterBar>
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          v-for="item in [
            { id: 'all' as const, label: '全部' },
            { id: 'running' as const, label: '运行中' },
            { id: 'wrapping_up' as const, label: '收尾中' },
            { id: 'paused' as const, label: '已暂停' },
            { id: 'completed' as const, label: '已完成' },
            { id: 'stopped' as const, label: '已停止' },
            { id: 'failed' as const, label: '执行失败' },
          ]"
          :key="item.id"
          type="button"
          class="rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
          :class="
            statusFilter === item.id
              ? 'border-neutral-950 bg-neutral-950 text-white'
              : 'border-transparent text-neutral-700 hover:bg-neutral-100 hover:text-neutral-950'
          "
          @click="statusFilter = item.id"
        >
          {{ item.label }}
        </button>
      </div>

      <template #actions>
        <div class="relative w-64">
          <Search class="pointer-events-none absolute top-2.5 left-3 h-4 w-4 text-slate-400" />
          <Input v-model="keyword" placeholder="搜索任务名称或目标 URL..." class="pl-9" />
        </div>
      </template>
    </FilterBar>

    <!-- 任务列表 -->
    <EmptyState
      v-if="!filteredTasks.length"
      :title="tasks.length ? '没有匹配筛选条件的任务' : '还没有评估任务'"
      description="点击「新建评估任务」，勾选测试模板即可一键启动自主注册防护红队评估。"
    >
      <template #action>
        <Button variant="primary" size="sm" @click="emit('openCreateTask')">
          <Plus class="h-4 w-4" />
          <span>新建评估任务</span>
        </Button>
      </template>
    </EmptyState>

    <Table v-else>
      <thead class="border-b border-neutral-200 bg-neutral-100/80 text-xs text-neutral-700">
        <tr>
          <th class="px-4 py-3 font-semibold">任务名称 / 目标 URL</th>
          <th class="px-4 py-3 font-semibold">状态</th>
          <th class="px-4 py-3 font-semibold">持续时间</th>
          <th class="px-4 py-3 font-semibold">总 LLM 消耗</th>
          <th class="px-4 py-3 font-semibold">发现数</th>
          <th class="px-4 py-3 font-semibold">请求消耗</th>
          <th class="px-4 py-3 text-right font-semibold">快捷控制</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-neutral-200 bg-white text-xs">
        <tr
          v-for="task in filteredTasks"
          :key="task.id"
          class="h-14 transition-colors hover:bg-neutral-50 cursor-pointer"
          @click="emit('openTask', task.id)"
        >
          <td class="max-w-xs px-4 py-2 align-middle">
            <div class="truncate font-semibold text-neutral-950" :title="task.name">{{ task.name }}</div>
            <div class="mt-0.5 flex min-w-0 items-center gap-1.5">
              <span class="truncate font-mono-code text-xs text-neutral-600" :title="task.target_url">
                {{ task.target_url }}
              </span>
              <span
                v-if="task.error_message"
                class="shrink-0 rounded border border-red-300 bg-red-50 px-1.5 py-0.5 text-[11px] text-red-700"
                :title="task.error_message"
              >
                异常
              </span>
            </div>
          </td>
          <td class="px-4 py-2 align-middle">
            <Badge :variant="TASK_STATUS_META[task.status]?.badge ?? 'slate'" class="whitespace-nowrap">
              <span
                v-if="task.status === 'running'"
                class="h-1.5 w-1.5 animate-pulse rounded-full bg-white"
              />
              <span
                v-else-if="task.status === 'wrapping_up'"
                class="h-1.5 w-1.5 animate-pulse rounded-full bg-amber-600"
              />
              <span>{{ TASK_STATUS_META[task.status]?.label ?? task.status }}</span>
            </Badge>
          </td>
          <td class="px-4 py-2 align-middle">
            <div
              class="inline-flex items-center gap-1.5 font-mono-code text-xs tabular-nums"
              :class="task.status === 'running' || task.status === 'wrapping_up' ? 'font-semibold text-neutral-950' : 'text-neutral-700'"
              :title="`创建于 ${formatTime(task.created_at)}`"
            >
              <Clock class="h-3.5 w-3.5 shrink-0 text-neutral-400" />
              <span>{{ formatDuration(task) }}</span>
            </div>
          </td>
          <td class="px-4 py-2 align-middle">
            <div
              class="inline-flex items-center gap-1.5 font-mono-code text-xs font-medium text-neutral-900 tabular-nums"
              :title="`LLM 调用 ${task.llm_requests ?? 0} 次 · 共 ${(task.llm_total_tokens ?? 0).toLocaleString()} Tokens`"
            >
              <Cpu class="h-3.5 w-3.5 shrink-0 text-neutral-500" />
              <span>{{ formatTokens(task.llm_total_tokens) }}</span>
              <span v-if="(task.llm_requests ?? 0) > 0" class="text-xs text-neutral-500">
                ({{ task.llm_requests }}次)
              </span>
            </div>
          </td>
          <td class="px-4 py-2 align-middle font-mono-code tabular-nums">
            <span :class="(task.findings_count ?? 0) > 0 ? 'font-bold text-red-700' : 'text-neutral-400'">
              {{ task.findings_count ?? 0 }}
            </span>
          </td>
          <td class="px-4 py-2 align-middle">
            <div v-if="(task.max_requests ?? 0) > 0" class="w-24 space-y-1">
              <div class="flex justify-between font-mono-code text-xs text-neutral-800 tabular-nums">
                <span>{{ task.requests_used ?? 0 }}</span>
                <span class="text-neutral-500">/ {{ task.max_requests }}</span>
              </div>
              <div class="h-1.5 overflow-hidden rounded-full bg-neutral-200">
                <div
                  class="h-full rounded-full bg-neutral-900"
                  :style="{
                    width: `${Math.min(100, Math.round(((task.requests_used ?? 0) / Math.max(1, task.max_requests)) * 100))}%`,
                  }"
                />
              </div>
            </div>
            <div v-else class="flex items-center gap-1 font-mono-code text-xs text-neutral-800 tabular-nums">
              <span>{{ task.requests_used ?? 0 }}</span>
              <span class="text-xs text-neutral-500">次</span>
            </div>
          </td>
          <td class="px-4 py-2 text-right align-middle" @click.stop>
            <div class="inline-flex items-center gap-1">
              <Button
                v-if="task.status === 'pending' || task.status === 'failed'"
                variant="primary"
                size="sm"
                class="h-7 px-2 text-xs"
                :disabled="busyTaskId === task.id"
                @click="handleAction(task, 'start')"
              >
                <Play class="h-3 w-3" />
                <span>启动</span>
              </Button>
              <Button
                v-if="task.status === 'running'"
                variant="outline"
                size="sm"
                class="h-7 px-2 text-xs"
                title="暂停任务"
                :disabled="busyTaskId === task.id"
                @click="handleAction(task, 'pause')"
              >
                <Pause class="h-3 w-3" />
                <span>暂停</span>
              </Button>
              <Button
                v-if="task.status === 'paused'"
                variant="emerald"
                size="sm"
                class="h-7 px-2 text-xs"
                title="恢复任务"
                :disabled="busyTaskId === task.id"
                @click="handleAction(task, 'resume')"
              >
                <Play class="h-3 w-3" />
                <span>恢复</span>
              </Button>
              <Button
                v-if="task.status === 'running' || task.status === 'paused'"
                variant="destructive"
                size="sm"
                class="h-7 px-2 text-xs"
                title="停止任务"
                :disabled="busyTaskId === task.id"
                @click="handleAction(task, 'stop')"
              >
                <Square class="h-3 w-3" />
              </Button>
              <Button
                variant="outline"
                size="sm"
                class="h-7 px-2 text-xs"
                title="复制此任务配置并打开新建弹窗"
                @click="emit('cloneTask', task)"
              >
                <Copy class="h-3 w-3" />
                <span>复制</span>
              </Button>
              <Button
                variant="ghost"
                size="sm"
                class="h-7 px-2 text-xs font-medium text-neutral-900 hover:bg-neutral-200/70"
                title="进入任务控制台"
                @click="emit('openTask', task.id)"
              >
                <span>控制台</span>
                <ArrowRight class="h-3 w-3" />
              </Button>
            </div>
          </td>
        </tr>
      </tbody>
    </Table>
  </div>
</template>
