<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  AlertTriangle,
  ArrowRight,
  ChevronLeft,
  ChevronRight,
  Cpu,
  ExternalLink,
  Network,
  Play,
  Plus,
  Radio,
  RefreshCw,
  Sparkles,
  X,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import MarkdownContent from '@/components/ui/MarkdownContent.vue'
import SeverityChart from '@/components/SeverityChart.vue'
import LLMUsageChart from '@/components/LLMUsageChart.vue'
import {
  getAssetGraph,
  getLLMUsage,
  getTaskFindings,
  listBroadcasts,
  listTasks,
  listTrafficPage,
} from '@/api/client'
import {
  BROADCAST_CATEGORY_META,
  BROADCAST_LEVEL_META,
  TASK_STATUS_META,
  getTemplateName,
} from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import type { BroadcastItem, Finding, LLMUsageResponse, Task, TestTemplate } from '@/api/types'

defineProps<{
  templates: TestTemplate[]
}>()

const emit = defineEmits<{
  openCreateTask: []
  openTask: [taskId: string]
  navigate: [view: 'dashboard' | 'tasks' | 'assets' | 'traffic' | 'agents' | 'tools' | 'skills' | 'llm' | 'mail']
}>()

const loading = ref(false)
const tasks = ref<Task[]>([])
const allFindings = ref<Finding[]>([])
const assetsCount = ref(0)
const trafficCount = ref(0)
const broadcasts = ref<BroadcastItem[]>([])
const selectedBroadcast = ref<BroadcastItem | null>(null)
const selectedBroadcastIndex = computed(() => {
  if (!selectedBroadcast.value) return -1
  return broadcasts.value.findIndex((b) => b.id === selectedBroadcast.value?.id)
})
function stepBroadcast(delta: -1 | 1) {
  const idx = selectedBroadcastIndex.value
  if (idx < 0) return
  const next = broadcasts.value[idx + delta]
  if (next) selectedBroadcast.value = next
}
const llmUsage = ref<LLMUsageResponse>({
  total: {
    requests: 0,
    failed_requests: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    total_tokens: 0,
  },
  by_model: [],
  by_role: [],
})

function formatNumber(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return String(n)
}

async function loadDashboard() {
  loading.value = true
  try {
    const [taskList, assetGraph, trafficPage, broadcastList, usageRes] = await Promise.all([
      listTasks().catch(() => []),
      getAssetGraph().catch(() => ({ nodes: [], edges: [] })),
      listTrafficPage({ page: 1, pageSize: 1 }).catch(() => ({ records: [], total: 0, limit: 1, offset: 0 })),
      listBroadcasts(30).catch(() => []),
      getLLMUsage().catch(() => ({
        total: { requests: 0, failed_requests: 0, prompt_tokens: 0, completion_tokens: 0, total_tokens: 0 },
        by_model: [],
        by_role: [],
      })),
    ])
    tasks.value = taskList
    assetsCount.value = assetGraph.nodes.length
    trafficCount.value = trafficPage.total
    broadcasts.value = broadcastList
    llmUsage.value = usageRes

    // 拉取最近 5 个任务的发现明细以统计严重度分布
    const topTasks = taskList.slice(0, 5)
    const findingsLists = await Promise.all(
      topTasks.map((t) => getTaskFindings(t.id).catch(() => [])),
    )
    allFindings.value = findingsLists.flat()
  } finally {
    loading.value = false
  }
}

const runningTasksCount = computed(
  () => tasks.value.filter((t) => t.status === 'running' || t.status === 'wrapping_up').length,
)

const severityCounts = computed(() => {
  if (allFindings.value.length > 0) {
    return {
      critical: allFindings.value.filter((f) => f.severity === 'critical').length,
      high: allFindings.value.filter((f) => f.severity === 'high').length,
      medium: allFindings.value.filter((f) => f.severity === 'medium').length,
      low: allFindings.value.filter((f) => f.severity === 'low').length,
    }
  }
  return tasks.value.reduce(
    (acc, t) => ({
      critical: acc.critical + (t.critical_count ?? 0),
      high: acc.high + (t.high_count ?? 0),
      medium: acc.medium + (t.medium_count ?? 0),
      low: acc.low + (t.low_count ?? 0),
    }),
    { critical: 0, high: 0, medium: 0, low: 0 },
  )
})

const totalFindingsCount = computed(() => {
  const fromSeverity =
    severityCounts.value.critical +
    severityCounts.value.high +
    severityCounts.value.medium +
    severityCounts.value.low
  if (fromSeverity > 0) return fromSeverity
  return tasks.value.reduce((sum, t) => sum + (t.findings_count || 0), 0)
})

function getTaskNameById(taskId: string, fallback?: string): string {
  if (fallback) return fallback
  const found = tasks.value.find((t) => t.id === taskId)
  return found ? found.name : taskId
}

onMounted(() => {
  loadDashboard()
})

defineExpose({ refresh: loadDashboard })
</script>

<template>
  <div class="space-y-6">
    <!-- 顶部标题栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">仪表盘</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          全局掌握注册防护 AI 自主探索任务、木桶短板分布、资产覆盖、LLM Token 消耗与实时战况播报
        </p>
      </div>
      <div class="flex items-center gap-2">
        <Button variant="outline" size="sm" :disabled="loading" @click="loadDashboard">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新数据</span>
        </Button>
        <Button variant="primary" size="sm" @click="emit('openCreateTask')">
          <Plus class="h-4 w-4" />
          <span>新建评估任务</span>
        </Button>
      </div>
    </div>

    <!-- 5 个核心 KPI 卡片 -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-5">
      <Card class="relative overflow-hidden">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">运行中任务</div>
            <div class="mt-2 font-mono-code text-2xl font-bold text-cyan-300">{{ runningTasksCount }}</div>
            <div class="mt-1.5 text-[11px] text-slate-500">累计任务 {{ tasks.length }} 个</div>
          </div>
          <div class="flex h-9 w-9 items-center justify-center rounded-xl border border-cyan-500/30 bg-cyan-500/10">
            <Play class="h-4 w-4 text-cyan-400" />
          </div>
        </div>
      </Card>

      <Card class="relative overflow-hidden">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">累计发现短板</div>
            <div class="mt-2 font-mono-code text-2xl font-bold text-red-300">{{ totalFindingsCount }}</div>
            <div class="mt-1.5 flex items-center gap-1.5 text-[11px] text-slate-400">
              <span class="text-red-400">危 {{ severityCounts.critical }}</span>
              <span class="text-amber-400">高 {{ severityCounts.high }}</span>
              <span class="text-cyan-400">中 {{ severityCounts.medium }}</span>
            </div>
          </div>
          <div class="flex h-9 w-9 items-center justify-center rounded-xl border border-red-500/30 bg-red-500/10">
            <AlertTriangle class="h-4 w-4 text-red-400" />
          </div>
        </div>
      </Card>

      <Card class="relative overflow-hidden">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">注册资产节点</div>
            <div class="mt-2 font-mono-code text-2xl font-bold text-emerald-300">{{ assetsCount }}</div>
            <div class="mt-1.5 text-[11px] text-slate-500">公司 / 域名 / URL / 防护</div>
          </div>
          <div class="flex h-9 w-9 items-center justify-center rounded-xl border border-emerald-500/30 bg-emerald-500/10">
            <Network class="h-4 w-4 text-emerald-400" />
          </div>
        </div>
      </Card>

      <Card class="relative overflow-hidden">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">累计染色请求</div>
            <div class="mt-2 font-mono-code text-2xl font-bold text-amber-300">{{ trafficCount }}</div>
            <div class="mt-1.5 text-[11px] text-slate-500">全程护栏限速与脱敏</div>
          </div>
          <div class="flex h-9 w-9 items-center justify-center rounded-xl border border-amber-500/30 bg-amber-500/10">
            <Radio class="h-4 w-4 text-amber-400" />
          </div>
        </div>
      </Card>

      <Card class="relative overflow-hidden cursor-pointer hover:border-purple-500/40" @click="emit('navigate', 'llm')">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">LLM 总 Token 消耗</div>
            <div class="mt-2 font-mono-code text-2xl font-bold text-purple-300">
              {{ formatNumber(llmUsage.total.total_tokens) }}
            </div>
            <div class="mt-1.5 text-[11px] text-slate-500">
              调用 {{ llmUsage.total.requests }} 次 · 失败 {{ llmUsage.total.failed_requests }}
            </div>
          </div>
          <div class="flex h-9 w-9 items-center justify-center rounded-xl border border-purple-500/30 bg-purple-500/10">
            <Cpu class="h-4 w-4 text-purple-400" />
          </div>
        </div>
      </Card>
    </div>

    <!-- 中间两栏：短板严重度 + 按模型 Token 消耗图表 -->
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <Card class="lg:col-span-5">
        <div class="mb-2 flex items-center justify-between">
          <div>
            <h2 class="text-sm font-semibold text-slate-100">短板严重度分布</h2>
            <p class="text-[11px] text-slate-400">按危急 / 高危 / 中危 / 低危统计</p>
          </div>
        </div>
        <SeverityChart
          :critical="severityCounts.critical"
          :high="severityCounts.high"
          :medium="severityCounts.medium"
          :low="severityCounts.low"
        />
      </Card>

      <Card class="lg:col-span-7">
        <div class="mb-2 flex items-center justify-between">
          <div>
            <h2 class="text-sm font-semibold text-slate-100">LLM 模型 Token 消耗统计</h2>
            <p class="text-[11px] text-slate-400">
              按模型分类统计输入/输出 Token（总计输入 {{ formatNumber(llmUsage.total.prompt_tokens) }} / 输出 {{ formatNumber(llmUsage.total.completion_tokens) }}）
            </p>
          </div>
          <Button variant="ghost" size="sm" @click="emit('navigate', 'llm')">
            <span>用量明细</span>
            <ArrowRight class="h-3.5 w-3.5" />
          </Button>
        </div>
        <LLMUsageChart :items="llmUsage.by_model" />
      </Card>
    </div>

    <!-- 下半部分：最近评估任务 + 全局实时播报板 -->
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <!-- 最近评估任务 -->
      <Card class="lg:col-span-6">
        <div class="mb-4 flex items-center justify-between">
          <div>
            <h2 class="text-sm font-semibold text-slate-100">最近评估任务</h2>
            <p class="text-[11px] text-slate-400">点击任意任务直接进入自主探索工作台</p>
          </div>
          <Button variant="ghost" size="sm" @click="emit('navigate', 'tasks')">
            <span>查看全部</span>
            <ArrowRight class="h-3.5 w-3.5" />
          </Button>
        </div>

        <div
          v-if="!tasks.length"
          class="flex flex-col items-center justify-center rounded-xl border border-dashed border-[#1E293B] py-12 text-center"
        >
          <div class="text-sm font-medium text-slate-300">尚未创建任何评估任务</div>
          <p class="mt-1 max-w-sm text-xs text-slate-500">
            点击右上角「新建评估任务」，只需填写目标 URL 并勾选测试模板，AI 引擎即可自动开始测绘与短板探测。
          </p>
          <Button variant="cyan" size="sm" class="mt-4" @click="emit('openCreateTask')">
            <Plus class="h-3.5 w-3.5" />
            <span>立即新建评估任务</span>
          </Button>
        </div>

        <div v-else class="space-y-2.5">
          <div
            v-for="task in tasks.slice(0, 6)"
            :key="task.id"
            class="group flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#1E293B] bg-[#020617]/70 px-3.5 py-3 transition-all hover:border-cyan-500/40 cursor-pointer"
            @click="emit('openTask', task.id)"
          >
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2">
                <span class="truncate text-xs font-semibold text-slate-100 group-hover:text-cyan-300">
                  {{ task.name }}
                </span>
                <Badge :variant="TASK_STATUS_META[task.status]?.badge ?? 'slate'" class="text-[10px]">
                  {{ TASK_STATUS_META[task.status]?.label ?? task.status }}
                </Badge>
              </div>
              <div class="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-slate-400">
                <span class="max-w-[200px] truncate font-mono-code text-cyan-400/90">{{ task.target_url }}</span>
                <span>·</span>
                <span class="truncate">{{ (task.template_ids || []).slice(0, 2).map((id) => getTemplateName(id, templates)).join('、') }}</span>
              </div>
            </div>
            <div class="flex items-center gap-3 text-xs">
              <div class="text-right">
                <div class="font-mono-code text-slate-200">{{ task.findings_count ?? 0 }} 条发现</div>
                <div class="font-mono-code text-[11px] text-slate-500">
                  {{ task.requests_used ?? 0 }}/{{ task.max_requests ?? 80 }}
                </div>
              </div>
              <ArrowRight class="h-4 w-4 text-slate-500 transition-transform group-hover:translate-x-0.5 group-hover:text-cyan-400" />
            </div>
          </div>
        </div>
      </Card>

      <!-- 全局实时播报板 -->
      <Card class="lg:col-span-6">
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <Sparkles class="h-4 w-4 text-cyan-400" />
            <div>
              <h2 class="text-sm font-semibold text-slate-100">全局实时播报板</h2>
              <p class="text-[11px] text-slate-400">汇聚各评估任务的关键进展、短板发现、LLM 降级与收尾总结</p>
            </div>
          </div>
          <Badge variant="cyan" class="font-mono-code text-[10px]">{{ broadcasts.length }} 条</Badge>
        </div>

        <div
          v-if="!broadcasts.length"
          class="rounded-xl border border-dashed border-[#1E293B] py-12 text-center text-xs text-slate-500"
        >
          暂无全局战况播报，启动探索任务后将实时汇总关键进展与发现。
        </div>

        <div v-else class="max-h-[420px] divide-y divide-[#1E293B]/75 overflow-y-auto rounded-xl border border-[#1E293B] bg-[#020617]/70">
          <div
            v-for="item in broadcasts"
            :key="item.id"
            class="flex h-11 items-center justify-between gap-2.5 px-3 text-xs transition-colors hover:bg-[#0F172A]/85 cursor-pointer"
            :class="selectedBroadcast?.id === item.id ? 'bg-cyan-500/10' : ''"
            @click="selectedBroadcast = item"
          >
            <div class="flex min-w-0 flex-1 items-center gap-2">
              <Badge :variant="BROADCAST_LEVEL_META[item.level]?.badge ?? 'cyan'" class="shrink-0 text-[10px]">
                {{ BROADCAST_LEVEL_META[item.level]?.label ?? item.level }}
              </Badge>
              <Badge variant="slate" class="shrink-0 text-[10px]">
                {{ BROADCAST_CATEGORY_META[item.category] ?? item.category }}
              </Badge>
              <span class="truncate font-medium text-slate-100" :title="item.title">
                {{ item.title }}
              </span>
            </div>
            <div class="flex shrink-0 items-center gap-2">
              <span
                v-if="item.task_id"
                class="hidden max-w-[110px] truncate text-[10px] text-slate-500 sm:inline"
                :title="getTaskNameById(item.task_id, item.task_name)"
              >
                {{ getTaskNameById(item.task_id, item.task_name) }}
              </span>
              <span class="font-mono-code text-[10px] text-slate-400 tabular-nums">
                {{ formatTime(item.created_at) }}
              </span>
            </div>
          </div>
        </div>
      </Card>
    </div>

    <!-- 全局播报右侧详情抽屉 -->
    <div
      v-if="selectedBroadcast"
      class="fixed inset-0 z-50 flex justify-end bg-black/60 backdrop-blur-[2px]"
      @click.self="selectedBroadcast = null"
    >
      <div class="flex h-full w-full max-w-xl flex-col border-l border-[#1E293B] bg-[#020617] shadow-2xl">
        <div class="flex items-start justify-between gap-3 border-b border-[#1E293B] px-5 py-4">
          <div class="min-w-0 space-y-1.5">
            <div class="flex flex-wrap items-center gap-2">
              <Badge :variant="BROADCAST_LEVEL_META[selectedBroadcast.level]?.badge ?? 'cyan'" class="text-[10px]">
                {{ BROADCAST_LEVEL_META[selectedBroadcast.level]?.label ?? selectedBroadcast.level }}
              </Badge>
              <Badge variant="slate" class="text-[10px]">
                {{ BROADCAST_CATEGORY_META[selectedBroadcast.category] ?? selectedBroadcast.category }}
              </Badge>
              <span class="font-mono-code text-[11px] text-slate-400">
                {{ formatTime(selectedBroadcast.created_at) }}
              </span>
            </div>
            <h3 class="text-sm font-semibold text-slate-100">{{ selectedBroadcast.title }}</h3>
          </div>

          <div class="flex shrink-0 items-center gap-1">
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2"
              title="上一条"
              :disabled="selectedBroadcastIndex <= 0"
              @click="stepBroadcast(-1)"
            >
              <ChevronLeft class="h-3.5 w-3.5" />
            </Button>
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2"
              title="下一条"
              :disabled="selectedBroadcastIndex < 0 || selectedBroadcastIndex >= broadcasts.length - 1"
              @click="stepBroadcast(1)"
            >
              <ChevronRight class="h-3.5 w-3.5" />
            </Button>
            <Button variant="ghost" size="sm" class="h-7 w-7 p-0" title="关闭" @click="selectedBroadcast = null">
              <X class="h-4 w-4" />
            </Button>
          </div>
        </div>

        <div class="flex-1 space-y-4 overflow-y-auto p-5">
          <div v-if="selectedBroadcast.task_id" class="flex items-center justify-between rounded-xl border border-[#1E293B] bg-[#0F172A]/80 px-3.5 py-2.5 text-xs">
            <span class="truncate text-slate-300">
              所属任务：{{ getTaskNameById(selectedBroadcast.task_id, selectedBroadcast.task_name) }}
            </span>
            <Button
              variant="cyan"
              size="sm"
              class="h-7 px-2.5 text-[11px]"
              @click="emit('openTask', selectedBroadcast.task_id); selectedBroadcast = null"
            >
              <ExternalLink class="h-3 w-3" />
              <span>进入工作台</span>
            </Button>
          </div>

          <div class="rounded-xl border border-[#1E293B] bg-[#0F172A]/85 p-4">
            <MarkdownContent :content="selectedBroadcast.detail || selectedBroadcast.title" />
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
