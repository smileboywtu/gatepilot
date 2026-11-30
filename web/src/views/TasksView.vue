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
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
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
    <!-- 顶部栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">评估任务</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          通过测试模板下发 AI 自主探索任务，实时跟踪执行过程、探索链路与发现短板
        </p>
      </div>
      <div class="flex items-center gap-2">
        <Badge v-if="hasActiveTasks" variant="cyan" class="text-[10px]">
          <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-cyan-400" />
          <span>每 5s 自动同步</span>
        </Badge>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadTasks(false)">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="emit('openCreateTask')">
          <Plus class="h-4 w-4" />
          <span>新建评估任务</span>
        </Button>
      </div>
    </div>

    <div
      v-if="errorMsg"
      class="rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-3 text-xs text-red-300"
    >
      {{ errorMsg }}
    </div>

    <!-- 筛选栏 -->
    <Card :padded="false" class="p-3.5">
      <div class="flex flex-wrap items-center justify-between gap-3">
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
            class="rounded-lg px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
            :class="
              statusFilter === item.id
                ? 'bg-cyan-500/15 text-cyan-300 border border-cyan-500/40'
                : 'text-slate-400 hover:bg-[#1E293B]/60 hover:text-slate-200 border border-transparent'
            "
            @click="statusFilter = item.id"
          >
            {{ item.label }}
          </button>
        </div>

        <div class="relative w-full sm:w-72">
          <Search class="pointer-events-none absolute top-2.5 left-3 h-4 w-4 text-slate-500" />
          <Input v-model="keyword" placeholder="搜索任务名称或目标 URL..." class="pl-9" />
        </div>
      </div>
    </Card>

    <!-- 任务列表 -->
    <div v-if="!filteredTasks.length" class="rounded-2xl border border-dashed border-[#1E293B] bg-[#0F172A]/40 py-16 text-center">
      <div class="text-sm font-medium text-slate-300">
        {{ tasks.length ? '没有匹配筛选条件的任务' : '还没有评估任务' }}
      </div>
      <p class="mt-1 text-xs text-slate-500">
        点击「新建评估任务」，勾选测试模板即可一键启动自主注册防护红队评估。
      </p>
      <Button variant="primary" size="sm" class="mt-4" @click="emit('openCreateTask')">
        <Plus class="h-4 w-4" />
        <span>新建评估任务</span>
      </Button>
    </div>

    <Table v-else>
      <thead class="bg-[#0F172A] text-xs text-slate-400">
        <tr class="border-b border-[#1E293B]">
          <th class="px-4 py-3 font-medium">任务名称 / 目标 URL</th>
          <th class="px-4 py-3 font-medium">状态</th>
          <th class="px-4 py-3 font-medium">持续时间</th>
          <th class="px-4 py-3 font-medium">总 LLM 消耗</th>
          <th class="px-4 py-3 font-medium">发现数</th>
          <th class="px-4 py-3 font-medium">请求消耗</th>
          <th class="px-4 py-3 text-right font-medium">快捷控制</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-[#1E293B] bg-[#020617]/70 text-xs">
        <tr
          v-for="task in filteredTasks"
          :key="task.id"
          class="h-14 transition-colors hover:bg-[#0F172A]/70 cursor-pointer"
          @click="emit('openTask', task.id)"
        >
          <td class="max-w-xs px-4 py-2 align-middle">
            <div class="truncate font-medium text-slate-100" :title="task.name">{{ task.name }}</div>
            <div class="mt-0.5 flex items-center gap-1.5 min-w-0">
              <span class="truncate font-mono-code text-[11px] text-cyan-400" :title="task.target_url">
                {{ task.target_url }}
              </span>
              <span
                v-if="task.error_message"
                class="shrink-0 rounded bg-red-500/15 px-1.5 py-0.5 text-[10px] text-red-300"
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
                class="h-1.5 w-1.5 animate-pulse rounded-full bg-cyan-400"
              />
              <span
                v-else-if="task.status === 'wrapping_up'"
                class="h-1.5 w-1.5 animate-pulse rounded-full bg-amber-400"
              />
              <span>{{ TASK_STATUS_META[task.status]?.label ?? task.status }}</span>
            </Badge>
          </td>
          <td class="px-4 py-2 align-middle">
            <div
              class="inline-flex items-center gap-1.5 font-mono-code text-xs tabular-nums"
              :class="task.status === 'running' || task.status === 'wrapping_up' ? 'text-cyan-300' : 'text-slate-300'"
              :title="`创建于 ${formatTime(task.created_at)}`"
            >
              <Clock class="h-3.5 w-3.5 shrink-0 text-slate-500" />
              <span>{{ formatDuration(task) }}</span>
            </div>
          </td>
          <td class="px-4 py-2 align-middle">
            <div
              class="inline-flex items-center gap-1.5 font-mono-code text-xs text-slate-200 tabular-nums"
              :title="`LLM 调用 ${task.llm_requests ?? 0} 次 · 共 ${(task.llm_total_tokens ?? 0).toLocaleString()} Tokens`"
            >
              <Cpu class="h-3.5 w-3.5 shrink-0 text-purple-400" />
              <span>{{ formatTokens(task.llm_total_tokens) }}</span>
              <span v-if="(task.llm_requests ?? 0) > 0" class="text-[10px] text-slate-500">
                ({{ task.llm_requests }}次)
              </span>
            </div>
          </td>
          <td class="px-4 py-2 align-middle font-mono-code">
            <span :class="(task.findings_count ?? 0) > 0 ? 'font-semibold text-red-300' : 'text-slate-400'">
              {{ task.findings_count ?? 0 }}
            </span>
          </td>
          <td class="px-4 py-2 align-middle">
            <div v-if="(task.max_requests ?? 0) > 0" class="w-24 space-y-1">
              <div class="flex justify-between font-mono-code text-[11px] text-slate-300">
                <span>{{ task.requests_used ?? 0 }}</span>
                <span class="text-slate-500">/ {{ task.max_requests }}</span>
              </div>
              <div class="h-1.5 overflow-hidden rounded-full bg-[#1E293B]">
                <div
                  class="h-full rounded-full bg-gradient-to-r from-[#06B6D4] to-[#10B981]"
                  :style="{
                    width: `${Math.min(100, Math.round(((task.requests_used ?? 0) / Math.max(1, task.max_requests)) * 100))}%`,
                  }"
                />
              </div>
            </div>
            <div v-else class="flex items-center gap-1 font-mono-code text-xs text-slate-200 tabular-nums">
              <span>{{ task.requests_used ?? 0 }}</span>
              <span class="text-[10px] text-slate-500">次</span>
            </div>
          </td>
          <td class="px-4 py-2 text-right align-middle" @click.stop>
            <div class="inline-flex items-center gap-1">
              <Button
                v-if="task.status === 'pending' || task.status === 'failed'"
                variant="cyan"
                size="sm"
                class="h-7 px-2 text-[11px]"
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
                class="h-7 px-2 text-[11px]"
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
                class="h-7 px-2 text-[11px]"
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
                class="h-7 px-2 text-[11px]"
                title="停止任务"
                :disabled="busyTaskId === task.id"
                @click="handleAction(task, 'stop')"
              >
                <Square class="h-3 w-3" />
              </Button>
              <Button
                variant="outline"
                size="sm"
                class="h-7 px-2 text-[11px]"
                title="复制此任务配置并打开新建弹窗"
                @click="emit('cloneTask', task)"
              >
                <Copy class="h-3 w-3" />
                <span>复制</span>
              </Button>
              <Button
                variant="ghost"
                size="sm"
                class="h-7 px-2 text-[11px] text-cyan-300 hover:text-cyan-200"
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
