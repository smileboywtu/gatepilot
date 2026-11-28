<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  AlertTriangle,
  ArrowRight,
  Network,
  Play,
  Plus,
  Radio,
  RefreshCw,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import SeverityChart from '@/components/SeverityChart.vue'
import { getAssetGraph, getTask, getTaskFindings, listTasks, listTraffic } from '@/api/client'
import { EVENT_TYPE_META, TASK_STATUS_META, getTemplateName } from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import type { ActivityEvent, Finding, Task, TestTemplate } from '@/api/types'

defineProps<{
  templates: TestTemplate[]
}>()

const emit = defineEmits<{
  openCreateTask: []
  openTask: [taskId: string]
  navigate: [view: 'dashboard' | 'tasks' | 'assets' | 'traffic' | 'mail' | 'llm']
}>()

const loading = ref(false)
const tasks = ref<Task[]>([])
const allFindings = ref<Finding[]>([])
const assetsCount = ref(0)
const trafficCount = ref(0)
const recentActivities = ref<Array<ActivityEvent & { task_name?: string }>>([])

async function loadDashboard() {
  loading.value = true
  try {
    const [taskList, assetGraph, trafficList] = await Promise.all([
      listTasks().catch(() => []),
      getAssetGraph().catch(() => ({ nodes: [], edges: [] })),
      listTraffic().catch(() => []),
    ])
    tasks.value = taskList
    assetsCount.value = assetGraph.nodes.length
    trafficCount.value = trafficList.length

    // 拉取最近 5 个任务的发现与活动流
    const topTasks = taskList.slice(0, 5)
    const [findingsLists, detailLists] = await Promise.all([
      Promise.all(topTasks.map((t) => getTaskFindings(t.id).catch(() => []))),
      Promise.all(topTasks.map((t) => getTask(t.id).catch(() => null))),
    ])

    allFindings.value = findingsLists.flat()

    const acts: Array<ActivityEvent & { task_name?: string }> = []
    detailLists.forEach((detail, idx) => {
      if (!detail) return
      const taskName = topTasks[idx]?.name
      for (const act of detail.activities || []) {
        acts.push({ ...act, task_name: taskName })
      }
    })
    acts.sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
    recentActivities.value = acts.slice(0, 12)
  } finally {
    loading.value = false
  }
}

const runningTasksCount = computed(() => tasks.value.filter((t) => t.status === 'running').length)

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
          全局掌握注册防护 AI 自主探索任务、木桶短板分布、资产覆盖与染色流量态势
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

    <!-- 4 个核心 KPI 卡片 -->
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
      <Card class="relative overflow-hidden">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">运行中任务数</div>
            <div class="mt-2 font-mono-code text-3xl font-bold text-cyan-300">{{ runningTasksCount }}</div>
            <div class="mt-1.5 text-[11px] text-slate-500">累计任务 {{ tasks.length }} 个</div>
          </div>
          <div class="flex h-10 w-10 items-center justify-center rounded-xl border border-cyan-500/30 bg-cyan-500/10">
            <Play class="h-5 w-5 text-cyan-400" />
          </div>
        </div>
      </Card>

      <Card class="relative overflow-hidden">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">累计发现短板</div>
            <div class="mt-2 font-mono-code text-3xl font-bold text-red-300">{{ totalFindingsCount }}</div>
            <div class="mt-1.5 flex items-center gap-2 text-[11px] text-slate-400">
              <span class="text-red-400">危急 {{ severityCounts.critical }}</span>
              <span class="text-amber-400">高危 {{ severityCounts.high }}</span>
              <span class="text-cyan-400">中危 {{ severityCounts.medium }}</span>
            </div>
          </div>
          <div class="flex h-10 w-10 items-center justify-center rounded-xl border border-red-500/30 bg-red-500/10">
            <AlertTriangle class="h-5 w-5 text-red-400" />
          </div>
        </div>
      </Card>

      <Card class="relative overflow-hidden">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">已覆盖注册资产数</div>
            <div class="mt-2 font-mono-code text-3xl font-bold text-emerald-300">{{ assetsCount }}</div>
            <div class="mt-1.5 text-[11px] text-slate-500">入口 / 接口 / 验证方式 / 防护组件</div>
          </div>
          <div class="flex h-10 w-10 items-center justify-center rounded-xl border border-emerald-500/30 bg-emerald-500/10">
            <Network class="h-5 w-5 text-emerald-400" />
          </div>
        </div>
      </Card>

      <Card class="relative overflow-hidden">
        <div class="flex items-start justify-between">
          <div>
            <div class="text-xs font-medium text-slate-400">累计染色请求数</div>
            <div class="mt-2 font-mono-code text-3xl font-bold text-amber-300">{{ trafficCount }}</div>
            <div class="mt-1.5 text-[11px] text-slate-500">全程经由护栏限速与敏感脱敏</div>
          </div>
          <div class="flex h-10 w-10 items-center justify-center rounded-xl border border-amber-500/30 bg-amber-500/10">
            <Radio class="h-5 w-5 text-amber-400" />
          </div>
        </div>
      </Card>
    </div>

    <!-- 中间两栏：严重度分布 + 最近任务快捷入口 -->
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <Card class="lg:col-span-4">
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

      <Card class="lg:col-span-8">
        <div class="mb-4 flex items-center justify-between">
          <div>
            <h2 class="text-sm font-semibold text-slate-100">最近评估任务</h2>
            <p class="text-[11px] text-slate-400">点击任意任务直接进入自主探索工作台</p>
          </div>
          <Button variant="ghost" size="sm" @click="emit('navigate', 'tasks')">
            <span>查看全部任务</span>
            <ArrowRight class="h-3.5 w-3.5" />
          </Button>
        </div>

        <div v-if="!tasks.length" class="flex flex-col items-center justify-center rounded-xl border border-dashed border-[#1E293B] py-12 text-center">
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
            v-for="task in tasks.slice(0, 5)"
            :key="task.id"
            class="group flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#1E293B] bg-[#020617]/70 px-4 py-3 transition-all hover:border-cyan-500/40 cursor-pointer"
            @click="emit('openTask', task.id)"
          >
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2">
                <span class="truncate text-sm font-medium text-slate-100 group-hover:text-cyan-300">
                  {{ task.name }}
                </span>
                <Badge :variant="TASK_STATUS_META[task.status]?.badge ?? 'slate'">
                  {{ TASK_STATUS_META[task.status]?.label ?? task.status }}
                </Badge>
              </div>
              <div class="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-slate-400">
                <span class="truncate font-mono-code text-cyan-400/90">{{ task.target_url }}</span>
                <span>·</span>
                <span>{{ (task.template_ids || []).slice(0, 2).map((id) => getTemplateName(id, templates)).join('、') }}</span>
                <span v-if="(task.template_ids || []).length > 2">等 {{ task.template_ids.length }} 项</span>
              </div>
            </div>
            <div class="flex items-center gap-4 text-xs">
              <div class="text-right">
                <div class="font-mono-code text-slate-200">{{ task.findings_count ?? 0 }} 条发现</div>
                <div class="font-mono-code text-[11px] text-slate-500">
                  请求 {{ task.requests_used ?? 0 }}/{{ task.max_requests ?? 80 }}
                </div>
              </div>
              <ArrowRight class="h-4 w-4 text-slate-500 transition-transform group-hover:translate-x-0.5 group-hover:text-cyan-400" />
            </div>
          </div>
        </div>
      </Card>
    </div>

    <!-- 最近实时活动流 -->
    <Card>
      <div class="mb-4 flex items-center justify-between">
        <div class="flex items-center gap-2">
          <Activity class="h-4 w-4 text-cyan-400" />
          <h2 class="text-sm font-semibold text-slate-100">最近实时活动流</h2>
        </div>
        <span class="text-[11px] text-slate-500">汇总最近评估任务的 Planner 思考与 Worker 工具执行记录</span>
      </div>

      <div v-if="!recentActivities.length" class="rounded-xl border border-dashed border-[#1E293B] py-8 text-center text-xs text-slate-500">
        暂无实时探索活动，启动任务后将实时展示 AI 规划与探测记录。
      </div>

      <div v-else class="divide-y divide-[#1E293B]">
        <div
          v-for="act in recentActivities"
          :key="act.id"
          class="flex flex-wrap items-start justify-between gap-3 py-2.5 text-xs"
        >
          <div class="min-w-0 flex-1 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <Badge :variant="EVENT_TYPE_META[act.type]?.badge ?? 'slate'">
                {{ EVENT_TYPE_META[act.type]?.label ?? act.type }}
              </Badge>
              <span v-if="act.task_name" class="text-slate-400">[{{ act.task_name }}]</span>
              <span v-if="act.tool_name" class="rounded bg-[#020617] px-1.5 py-0.5 font-mono-code text-[11px] text-amber-300">
                {{ act.tool_name }}
              </span>
              <span class="font-medium text-slate-100">{{ act.title }}</span>
            </div>
            <p v-if="act.summary || act.detail" class="truncate text-[11px] text-slate-400">
              {{ act.summary || act.detail }}
            </p>
          </div>
          <span class="shrink-0 font-mono-code text-[11px] text-slate-500">{{ formatTime(act.created_at) }}</span>
        </div>
      </div>
    </Card>
  </div>
</template>
