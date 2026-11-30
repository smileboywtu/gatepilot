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
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Drawer from '@/components/ui/Drawer.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import MarkdownContent from '@/components/ui/MarkdownContent.vue'
import PageHeader from '@/components/ui/PageHeader.vue'
import StatCard from '@/components/ui/StatCard.vue'
import SeverityChart from '@/components/SeverityChart.vue'
import LLMUsageChart from '@/components/LLMUsageChart.vue'
import LLMDailyUsageChart from '@/components/LLMDailyUsageChart.vue'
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
import { formatTokens, formatTokensWithExact } from '@/lib/format'
import { broadcastCategoryToSemanticKind } from '@/lib/themes'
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
const llmUsageChartMode = ref<'daily' | 'model'>('daily')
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
    <PageHeader
      title="仪表盘"
      subtitle="全局掌握注册防护 AI 自主探索任务、木桶短板分布、资产覆盖、LLM Token 消耗与实时战况播报"
    >
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadDashboard">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="emit('openCreateTask')">
          <Plus class="h-4 w-4" />
          <span>新建评估任务</span>
        </Button>
      </template>
    </PageHeader>

    <!-- 5 个核心 KPI 卡片 -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-5">
      <StatCard
        label="运行中任务"
        :value="runningTasksCount"
        :hint="`累计任务 ${tasks.length} 个`"
        :tone="runningTasksCount > 0 ? 'blue' : 'default'"
      >
        <template #icon><Play class="h-4 w-4" /></template>
      </StatCard>

      <StatCard
        label="累计发现短板"
        :value="totalFindingsCount"
        :tone="severityCounts.critical + severityCounts.high > 0 ? 'red' : 'default'"
      >
        <template #icon><AlertTriangle class="h-4 w-4" /></template>
        <template #footer>
          <div class="flex items-center gap-2 text-xs text-slate-500 tabular-nums">
            <span class="text-red-600">危 {{ severityCounts.critical }}</span>
            <span class="text-amber-600">高 {{ severityCounts.high }}</span>
            <span class="text-blue-600">中 {{ severityCounts.medium }}</span>
          </div>
        </template>
      </StatCard>

      <StatCard
        label="注册资产节点"
        :value="assetsCount"
        hint="公司 / 域名 / URL / 防护"
        tone="emerald"
      >
        <template #icon><Network class="h-4 w-4" /></template>
      </StatCard>

      <StatCard
        label="累计染色请求"
        :value="trafficCount"
        hint="全程护栏限速与脱敏"
      >
        <template #icon><Radio class="h-4 w-4" /></template>
      </StatCard>

      <StatCard
        label="LLM 总 Token 消耗"
        :value="formatTokens(llmUsage.total.total_tokens)"
        :value-title="`总 Token：${formatTokensWithExact(llmUsage.total.total_tokens)}`"
        :hint="`调用 ${llmUsage.total.requests} 次 · 失败 ${llmUsage.total.failed_requests}`"
        clickable
        @click="emit('navigate', 'llm')"
      >
        <template #icon><Cpu class="h-4 w-4" /></template>
      </StatCard>
    </div>

    <!-- 中间两栏：短板严重度 + 按模型 Token 消耗图表 -->
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <Card class="lg:col-span-5">
        <div class="mb-3 flex items-center justify-between">
          <div>
            <h2 class="text-sm font-semibold text-slate-900">短板严重度分布</h2>
            <p class="mt-0.5 text-xs text-slate-500">按危急 / 高危 / 中危 / 低危统计</p>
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
        <div class="mb-3 flex items-center justify-between gap-2">
          <div>
            <h2 class="text-sm font-semibold text-slate-900">LLM 模型 Token 消耗统计</h2>
            <p
              class="mt-0.5 text-xs text-slate-500 tabular-nums"
              :title="`输入 ${formatTokensWithExact(llmUsage.total.prompt_tokens)} / 输出 ${formatTokensWithExact(llmUsage.total.completion_tokens)}`"
            >
              输入 {{ formatTokens(llmUsage.total.prompt_tokens) }} / 输出 {{ formatTokens(llmUsage.total.completion_tokens) }}
            </p>
          </div>
          <div class="flex items-center gap-1.5">
            <div class="inline-flex items-center rounded-lg border border-neutral-200 bg-neutral-100 p-0.5 text-[11px]">
              <button
                type="button"
                class="rounded-md px-2 py-0.5 font-medium transition-colors cursor-pointer"
                :class="llmUsageChartMode === 'daily' ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
                @click="llmUsageChartMode = 'daily'"
              >
                近 30 天
              </button>
              <button
                type="button"
                class="rounded-md px-2 py-0.5 font-medium transition-colors cursor-pointer"
                :class="llmUsageChartMode === 'model' ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
                @click="llmUsageChartMode = 'model'"
              >
                按模型
              </button>
            </div>
            <Button variant="ghost" size="sm" @click="emit('navigate', 'llm')">
              <span>用量明细</span>
              <ArrowRight class="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
        <LLMDailyUsageChart v-if="llmUsageChartMode === 'daily'" :items="llmUsage.by_day || []" height-class="h-[220px]" />
        <LLMUsageChart v-else :items="llmUsage.by_model" />
      </Card>
    </div>

    <!-- 下半部分：最近评估任务 + 全局实时播报板 -->
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <!-- 最近评估任务 -->
      <Card class="lg:col-span-6">
        <div class="mb-4 flex items-center justify-between">
          <div>
            <h2 class="text-sm font-semibold text-slate-900">最近评估任务</h2>
            <p class="mt-0.5 text-xs text-slate-500">点击任意任务直接进入自主探索工作台</p>
          </div>
          <Button variant="ghost" size="sm" @click="emit('navigate', 'tasks')">
            <span>查看全部</span>
            <ArrowRight class="h-3.5 w-3.5" />
          </Button>
        </div>

        <EmptyState
          v-if="!tasks.length"
          compact
          title="尚未创建任何评估任务"
          description="点击「新建评估任务」，填写目标 URL 并勾选测试模板，AI 引擎即可自动开始测绘与短板探测。"
        >
          <template #action>
            <Button variant="primary" size="sm" @click="emit('openCreateTask')">
              <Plus class="h-3.5 w-3.5" />
              <span>新建评估任务</span>
            </Button>
          </template>
        </EmptyState>

        <div v-else class="divide-y divide-slate-200 overflow-hidden rounded-xl border border-slate-200">
          <div
            v-for="task in tasks.slice(0, 6)"
            :key="task.id"
            class="group flex items-center justify-between gap-3 bg-white px-3.5 py-3 transition-colors hover:bg-slate-50 cursor-pointer"
            @click="emit('openTask', task.id)"
          >
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2">
                <span class="truncate text-xs font-semibold text-slate-900 group-hover:text-blue-700">
                  {{ task.name }}
                </span>
                <Badge :variant="TASK_STATUS_META[task.status]?.badge ?? 'slate'">
                  {{ TASK_STATUS_META[task.status]?.label ?? task.status }}
                </Badge>
              </div>
              <div class="mt-1 flex flex-wrap items-center gap-1.5 text-xs text-neutral-500">
                <span class="max-w-[220px] truncate font-mono-code text-neutral-700">{{ task.target_url }}</span>
                <span>·</span>
                <span class="truncate">{{ (task.template_ids || []).slice(0, 2).map((id) => getTemplateName(id, templates)).join('、') }}</span>
              </div>
            </div>
            <div class="flex shrink-0 items-center gap-3 text-xs">
              <div class="text-right tabular-nums">
                <div class="font-mono-code font-semibold text-neutral-900">{{ task.findings_count ?? 0 }} 条发现</div>
                <div class="font-mono-code text-xs text-neutral-500">
                  {{ task.requests_used ?? 0 }}/{{ task.max_requests ?? 80 }}
                </div>
              </div>
              <ArrowRight class="h-4 w-4 text-neutral-400 transition-transform group-hover:translate-x-0.5 group-hover:text-neutral-900" />
            </div>
          </div>
        </div>
      </Card>

      <!-- 全局实时播报板 -->
      <Card class="lg:col-span-6">
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <Sparkles class="h-4 w-4 text-slate-400" />
            <div>
              <h2 class="text-sm font-semibold text-slate-900">全局实时播报板</h2>
              <p class="mt-0.5 text-xs text-slate-500">汇聚各评估任务的关键进展、短板发现、LLM 降级与收尾总结</p>
            </div>
          </div>
          <Badge variant="slate" class="font-mono-code tabular-nums">{{ broadcasts.length }} 条</Badge>
        </div>

        <EmptyState
          v-if="!broadcasts.length"
          compact
          title="暂无全局战况播报"
          description="启动探索任务后将实时汇总关键进展与发现。"
        />

        <div v-else class="max-h-[420px] divide-y divide-slate-200 overflow-y-auto rounded-xl border border-slate-200 bg-white">
          <div
            v-for="item in broadcasts"
            :key="item.id"
            class="flex h-11 items-center justify-between gap-2.5 px-3 text-xs transition-colors hover:bg-slate-50 cursor-pointer"
            :class="selectedBroadcast?.id === item.id ? 'bg-blue-50/60' : ''"
            @click="selectedBroadcast = item"
          >
            <div class="flex min-w-0 flex-1 items-center gap-2">
              <Badge :variant="BROADCAST_LEVEL_META[item.level]?.badge ?? 'cyan'" class="shrink-0">
                {{ BROADCAST_LEVEL_META[item.level]?.label ?? item.level }}
              </Badge>
              <span
                :class="`gp-kind-badge gp-kind-${broadcastCategoryToSemanticKind(item.category)} shrink-0`"
              >
                {{ BROADCAST_CATEGORY_META[item.category] ?? item.category }}
              </span>
              <span class="truncate font-medium text-slate-800" :title="item.title">
                {{ item.title }}
              </span>
            </div>
            <div class="flex shrink-0 items-center gap-2">
              <span
                v-if="item.task_id"
                class="hidden max-w-[110px] truncate text-xs text-slate-400 sm:inline"
                :title="getTaskNameById(item.task_id, item.task_name)"
              >
                {{ getTaskNameById(item.task_id, item.task_name) }}
              </span>
              <span class="font-mono-code text-xs text-slate-400 tabular-nums">
                {{ formatTime(item.created_at) }}
              </span>
            </div>
          </div>
        </div>
      </Card>
    </div>

    <!-- 全局播报右侧详情抽屉（使用统一 Drawer 组件） -->
    <Drawer
      :open="Boolean(selectedBroadcast)"
      :title="selectedBroadcast?.title || '播报详情'"
      :subtitle="selectedBroadcast ? formatTime(selectedBroadcast.created_at) : ''"
      max-width-class="max-w-xl"
      @close="selectedBroadcast = null"
    >
      <div v-if="selectedBroadcast" class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2">
            <Badge :variant="BROADCAST_LEVEL_META[selectedBroadcast.level]?.badge ?? 'cyan'">
              {{ BROADCAST_LEVEL_META[selectedBroadcast.level]?.label ?? selectedBroadcast.level }}
            </Badge>
            <span
              :class="`gp-kind-badge gp-kind-${broadcastCategoryToSemanticKind(selectedBroadcast.category)}`"
            >
              {{ BROADCAST_CATEGORY_META[selectedBroadcast.category] ?? selectedBroadcast.category }}
            </span>
          </div>
          <div class="flex items-center gap-1.5">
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
          </div>
        </div>

        <div
          v-if="selectedBroadcast.task_id"
          class="flex items-center justify-between gap-3 rounded-xl border border-slate-200 bg-white px-3.5 py-2.5 text-xs"
        >
          <span class="truncate text-slate-600">
            所属任务：<span class="font-medium text-slate-900">{{ getTaskNameById(selectedBroadcast.task_id, selectedBroadcast.task_name) }}</span>
          </span>
          <Button
            variant="cyan"
            size="sm"
            class="h-7 px-2.5 text-xs"
            @click="emit('openTask', selectedBroadcast.task_id); selectedBroadcast = null"
          >
            <ExternalLink class="h-3 w-3" />
            <span>进入工作台</span>
          </Button>
        </div>

        <div class="rounded-xl border border-slate-200 bg-white p-4">
          <MarkdownContent :content="selectedBroadcast.detail || selectedBroadcast.title" />
        </div>
      </div>
    </Drawer>
  </div>
</template>
