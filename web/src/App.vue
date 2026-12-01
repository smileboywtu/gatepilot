<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import {
  AlertCircle,
  BookOpen,
  Bot,
  Cpu,
  Crosshair,
  LayoutDashboard,
  ListChecks,
  Mail,
  Network,
  Plug,
  Plus,
  Radio,
  Settings,
  ShieldAlert,
  Wrench,
} from 'lucide-vue-next'
import Button from '@/components/ui/Button.vue'
import Badge from '@/components/ui/Badge.vue'
import CreateTaskModal from '@/components/CreateTaskModal.vue'
import DashboardView from '@/views/DashboardView.vue'
import TasksView from '@/views/TasksView.vue'
import TaskWorkbenchView from '@/views/TaskWorkbenchView.vue'
import ApprovalsView from '@/views/ApprovalsView.vue'
import AssetsView from '@/views/AssetsView.vue'
import TargetsView from '@/views/TargetsView.vue'
import TrafficView from '@/views/TrafficView.vue'
import AgentsView from '@/views/AgentsView.vue'
import ToolsView from '@/views/ToolsView.vue'
import MCPView from '@/views/MCPView.vue'
import SkillsView from '@/views/SkillsView.vue'
import MailConfigView from '@/views/MailConfigView.vue'
import LLMConfigView from '@/views/LLMConfigView.vue'
import SettingsView from '@/views/SettingsView.vue'
import { getHealth, getLLMConfig, getTemplates, listGlobalApprovals, listLLMProfiles } from '@/api/client'
import { FALLBACK_TEMPLATES } from '@/api/fallbackData'
import { useTheme } from '@/lib/themes'
import type { CreateTaskDraft, HealthStatus, Task, TestTemplate } from '@/api/types'

const { themeId, presets: themePresets, setTheme } = useTheme()

type NavView =
  | 'dashboard'
  | 'tasks'
  | 'approvals'
  | 'targets'
  | 'assets'
  | 'traffic'
  | 'agents'
  | 'tools'
  | 'mcp'
  | 'skills'
  | 'llm'
  | 'mail'
  | 'settings'

const activeView = ref<NavView>('dashboard')
const activeTaskId = ref<string | null>(null)
const activeTargetKey = ref<string | null>(null)
const activeTaskInitialTab = ref<'goals' | 'mainagent' | 'broadcast' | 'approvals'>('goals')
const createModalOpen = ref(false)
const createModalDraft = ref<CreateTaskDraft | null>(null)

const health = ref<HealthStatus | null>(null)
const backendOnline = ref(false)
const llmConfigured = ref<boolean | null>(null)
const templates = ref<TestTemplate[]>(FALLBACK_TEMPLATES)
const pendingApprovalsCount = ref(0)
let approvalsPollTimer: ReturnType<typeof setInterval> | null = null

const dashboardRef = ref<InstanceType<typeof DashboardView> | null>(null)
const tasksRef = ref<InstanceType<typeof TasksView> | null>(null)

const navGroups: Array<{
  title: string
  items: Array<{ id: NavView; label: string; icon: typeof LayoutDashboard }>
}> = [
  {
    title: '评估工作台',
    items: [
      { id: 'dashboard', label: '仪表盘', icon: LayoutDashboard },
      { id: 'tasks', label: '任务', icon: ListChecks },
      { id: 'approvals', label: '拦截审批', icon: ShieldAlert },
      { id: 'targets', label: '目标工作区', icon: Crosshair },
      { id: 'assets', label: '资产库', icon: Network },
      { id: 'traffic', label: '流量录制', icon: Radio },
    ],
  },
  {
    title: '能力与配置',
    items: [
      { id: 'agents', label: 'Agent 管理', icon: Bot },
      { id: 'tools', label: '工具列表', icon: Wrench },
      { id: 'mcp', label: 'MCP 服务', icon: Plug },
      { id: 'skills', label: '技能管理', icon: BookOpen },
      { id: 'llm', label: 'LLM 配置', icon: Cpu },
      { id: 'mail', label: '邮箱配置', icon: Mail },
      { id: 'settings', label: '系统设置', icon: Settings },
    ],
  },
]

function navigateTo(view: NavView) {
  activeView.value = view
  activeTaskId.value = null
  if (view !== 'targets') {
    activeTargetKey.value = null
  }
  activeTaskInitialTab.value = 'goals'
}

function openTargetWorkspace(targetKey: string) {
  activeTargetKey.value = targetKey
  activeTaskId.value = null
  activeView.value = 'targets'
}

function openTask(taskId: string, initialTab: 'goals' | 'mainagent' | 'broadcast' | 'approvals' = 'goals') {
  activeTaskInitialTab.value = initialTab
  activeView.value = 'tasks'
  activeTaskId.value = taskId
}

function openCreateTaskModal(draft: CreateTaskDraft | null = null) {
  createModalDraft.value = draft
  createModalOpen.value = true
}

function closeCreateTaskModal() {
  createModalOpen.value = false
  createModalDraft.value = null
}

function openCloneTask(task: Task) {
  openCreateTaskModal({
    name: task.name ? `${task.name}（副本）` : undefined,
    company: task.company,
    target_url: task.target_url,
    primary_objective: task.primary_objective,
    intercept_mode: task.intercept_mode,
    template_ids: task.template_ids?.length ? [...task.template_ids] : undefined,
    note: task.note,
    allowed_hosts: task.allowed_hosts?.length ? [...task.allowed_hosts] : undefined,
    max_qps: task.max_qps,
    max_requests: task.max_requests,
    dye_header: task.dye_header,
    dye_value: task.dye_value,
    worker_concurrency: task.worker_concurrency,
    timeout_minutes: task.timeout_minutes,
    worker_timeout_seconds: task.worker_timeout_seconds,
    wrapup_grace_seconds: task.wrapup_grace_seconds,
    planner_interval_seconds: task.planner_interval_seconds,
    llm_chain: task.llm_chain?.length ? [...task.llm_chain] : undefined,
    planner_profile_id: task.planner_profile_id,
    worker_profile_id: task.worker_profile_id,
    retester_profile_id: task.retester_profile_id,
  })
}

function openTaskFromUrl(payload: { url: string; company?: string }) {
  openCreateTaskModal({
    target_url: payload.url,
    company: payload.company,
  })
}

function onTaskCreated(task: Task) {
  activeTaskInitialTab.value = 'mainagent'
  activeView.value = 'tasks'
  activeTaskId.value = task.id
  createModalDraft.value = null
  dashboardRef.value?.refresh()
  tasksRef.value?.refresh()
}

function onTasksDeleted() {
  dashboardRef.value?.refresh()
  tasksRef.value?.refresh()
  void refreshPendingApprovalsCount()
}

function onWorkbenchTaskDeleted() {
  activeTaskId.value = null
  activeTaskInitialTab.value = 'goals'
  activeView.value = 'tasks'
  dashboardRef.value?.refresh()
  tasksRef.value?.refresh()
  void refreshPendingApprovalsCount()
}

async function refreshPendingApprovalsCount() {
  try {
    const list = await listGlobalApprovals()
    pendingApprovalsCount.value = list.filter((a) => a.status === 'pending').length
  } catch {
    // 忽略后端离线时的轮询错误
  }
}

async function bootstrap() {
  const [healthRes, tplRes, poolRes] = await Promise.allSettled([
    getHealth(),
    getTemplates(),
    listLLMProfiles(),
  ])

  if (healthRes.status === 'fulfilled') {
    health.value = healthRes.value
    backendOnline.value = true
    if (typeof healthRes.value.llm_configured === 'boolean') {
      llmConfigured.value = healthRes.value.llm_configured
    }
  } else {
    backendOnline.value = false
  }

  if (tplRes.status === 'fulfilled') {
    templates.value = tplRes.value.templates
  }

  if (poolRes.status === 'fulfilled') {
    const hasConfigured = poolRes.value.profiles.some(
      (p) => p.enabled && Boolean(p.masked_key || p.api_key),
    )
    llmConfigured.value = hasConfigured
  } else {
    const legacyRes = await getLLMConfig().catch(() => null)
    if (legacyRes) {
      llmConfigured.value = Boolean(legacyRes.configured)
    }
  }

  await refreshPendingApprovalsCount()
}

onMounted(() => {
  bootstrap()
  approvalsPollTimer = setInterval(() => {
    refreshPendingApprovalsCount()
  }, 10000)
})

onBeforeUnmount(() => {
  if (approvalsPollTimer) {
    clearInterval(approvalsPollTimer)
    approvalsPollTimer = null
  }
})
</script>

<template>
  <div class="flex min-h-screen bg-[#F3F4F6] text-neutral-950">
    <!-- 左侧固定导航栏 -->
    <aside class="sticky top-0 flex h-screen w-60 shrink-0 flex-col border-r border-neutral-200 bg-white">
      <!-- 品牌标识 -->
      <div class="flex items-center gap-2.5 border-b border-neutral-200 px-4 py-3.5">
        <img src="/logo.svg" alt="GatePilot" class="h-8 w-8 rounded-lg ring-1 ring-neutral-300" />
        <div class="min-w-0">
          <div class="text-[15px] font-semibold tracking-[-0.01em] text-neutral-950">GatePilot</div>
          <div class="truncate text-xs text-neutral-500">注册防护 AI 探索台</div>
        </div>
      </div>

      <!-- 快捷新建按钮 -->
      <div class="px-3 pt-3.5 pb-2">
        <Button variant="primary" size="sm" class="h-9 w-full justify-center text-[13px]" @click="openCreateTaskModal(null)">
          <Plus class="h-4 w-4" />
          <span>新建评估任务</span>
        </Button>
      </div>

      <!-- 两大分组导航菜单 -->
      <nav class="flex-1 space-y-5 overflow-y-auto px-2.5 py-2">
        <div v-for="group in navGroups" :key="group.title" class="space-y-0.5">
          <div class="px-2.5 pb-1 text-xs font-medium text-neutral-500">
            {{ group.title }}
          </div>
          <button
            v-for="item in group.items"
            :key="item.id"
            type="button"
            class="group relative flex w-full items-center justify-between rounded-lg px-2.5 py-2 text-sm font-medium transition-colors duration-150 cursor-pointer"
            :class="
              activeView === item.id
                ? 'bg-neutral-950 text-white'
                : 'text-neutral-700 hover:bg-neutral-100 hover:text-neutral-950'
            "
            @click="navigateTo(item.id)"
          >
            <span class="flex items-center gap-2.5">
              <component
                :is="item.icon"
                class="h-4 w-4 transition-colors duration-150"
                :class="activeView === item.id ? 'text-white' : 'text-neutral-500 group-hover:text-neutral-800'"
              />
              <span>{{ item.label }}</span>
            </span>
            <span
              v-if="item.id === 'approvals' && pendingApprovalsCount > 0"
              class="inline-flex min-w-[20px] items-center justify-center rounded-full px-1.5 py-0.5 font-mono-code text-[11px] font-semibold tabular-nums"
              :class="activeView === item.id ? 'bg-red-500 text-white' : 'border border-red-300 bg-red-50 text-red-700'"
              :title="`${pendingApprovalsCount} 项高危调用待人工审批`"
            >
              {{ pendingApprovalsCount > 99 ? '99+' : pendingApprovalsCount }}
            </span>
            <span
              v-else-if="item.id === 'llm' && llmConfigured === false"
              class="h-2 w-2 rounded-full bg-amber-500"
              title="尚未配置 LLM API Key"
            />
          </button>
        </div>
      </nav>

      <!-- 主题快速切换器 -->
      <div class="border-t border-neutral-200 px-3 py-2.5">
        <div class="mb-1.5 flex items-center justify-between px-0.5 text-[11px] font-medium text-neutral-500">
          <span>界面主题</span>
          <span class="text-neutral-700">{{ themePresets.find((t) => t.id === themeId)?.name }}</span>
        </div>
        <div class="grid grid-cols-2 gap-1.5">
          <button
            v-for="preset in themePresets"
            :key="preset.id"
            type="button"
            class="flex items-center gap-1.5 rounded-md border px-2 py-1 text-left text-[11px] font-medium transition-colors cursor-pointer"
            :class="
              themeId === preset.id
                ? 'border-neutral-950 bg-neutral-950 text-white'
                : 'border-neutral-200 bg-neutral-50 text-neutral-700 hover:border-neutral-400'
            "
            :title="preset.description"
            @click="setTheme(preset.id)"
          >
            <span class="flex shrink-0 items-center -space-x-1">
              <span
                class="h-2.5 w-2.5 rounded-full border border-black/15"
                :style="{ backgroundColor: preset.swatches[0] }"
              />
              <span
                class="h-2.5 w-2.5 rounded-full border border-black/15"
                :style="{ backgroundColor: preset.swatches[2] }"
              />
            </span>
            <span class="truncate">{{ preset.name }}</span>
          </button>
        </div>
      </div>

      <!-- 底部服务状态 -->
      <div class="border-t border-neutral-200 px-3.5 py-2.5 text-xs text-neutral-600">
        <div class="flex items-center justify-between gap-2">
          <span class="flex items-center gap-1.5 truncate">
            <span
              class="h-2 w-2 shrink-0 rounded-full"
              :class="backendOnline ? 'bg-emerald-600' : 'bg-amber-500'"
            />
            <span class="truncate">{{ backendOnline ? '引擎服务在线' : '等待后端连接' }}</span>
          </span>
          <Badge variant="slate" class="shrink-0 font-mono-code text-[11px] tabular-nums">
            {{ health?.version || 'OSS' }}
          </Badge>
        </div>
      </div>
    </aside>

    <!-- 右侧主内容区 -->
    <div class="flex min-w-0 flex-1 flex-col">
      <!-- 未配置 LLM 时的温和引导条 -->
      <div
        v-if="llmConfigured === false && activeView !== 'llm'"
        class="flex flex-wrap items-center justify-between gap-3 border-b border-amber-200 bg-amber-50 px-6 py-2.5 text-xs text-amber-800"
      >
        <div class="flex items-center gap-2">
          <AlertCircle class="h-4 w-4 shrink-0 text-amber-600" />
          <span>
            尚未配置 LLM 模型 API Key，启动 AI 自主探索任务前请先完成模型接入（支持多模型池、深度思考与故障转移链）。
          </span>
        </div>
        <Button
          variant="outline"
          size="sm"
          class="border-amber-300 bg-white text-amber-800 hover:bg-amber-100/60"
          @click="navigateTo('llm')"
        >
          <span>前往配置 LLM</span>
        </Button>
      </div>

      <!-- 主工作区 -->
      <main class="mx-auto w-full max-w-[1440px] flex-1 px-6 py-6">
        <DashboardView
          v-if="activeView === 'dashboard'"
          ref="dashboardRef"
          :templates="templates"
          @open-create-task="openCreateTaskModal(null)"
          @open-task="openTask"
          @navigate="navigateTo"
        />

        <TaskWorkbenchView
          v-else-if="activeView === 'tasks' && activeTaskId"
          :task-id="activeTaskId"
          :templates="templates"
          :initial-tab="activeTaskInitialTab"
          @back="
            () => {
              activeTaskId = null
              activeTaskInitialTab = 'goals'
            }
          "
          @open-target="openTargetWorkspace"
          @open-task="(id) => openTask(id, 'goals')"
          @deleted="onWorkbenchTaskDeleted"
        />

        <TasksView
          v-else-if="activeView === 'tasks'"
          ref="tasksRef"
          :templates="templates"
          @open-create-task="openCreateTaskModal(null)"
          @open-task="openTask"
          @clone-task="openCloneTask"
          @tasks-deleted="onTasksDeleted"
        />

        <ApprovalsView
          v-else-if="activeView === 'approvals'"
          @open-task="(id) => openTask(id, 'approvals')"
          @pending-count-change="(count) => (pendingApprovalsCount = count)"
        />

        <TargetsView
          v-else-if="activeView === 'targets'"
          :initial-target-key="activeTargetKey"
          @open-task="(id) => openTask(id, 'goals')"
          @launch-task-from-url="openTaskFromUrl"
          @clear-initial-target="activeTargetKey = null"
        />

        <AssetsView
          v-else-if="activeView === 'assets'"
          @launch-task-from-url="openTaskFromUrl"
        />

        <TrafficView v-else-if="activeView === 'traffic'" />

        <AgentsView v-else-if="activeView === 'agents'" />

        <ToolsView v-else-if="activeView === 'tools'" />

        <MCPView v-else-if="activeView === 'mcp'" />

        <SkillsView v-else-if="activeView === 'skills'" />

        <MailConfigView v-else-if="activeView === 'mail'" />

        <LLMConfigView
          v-else-if="activeView === 'llm'"
          @updated="(ok) => (llmConfigured = ok)"
        />

        <SettingsView v-else-if="activeView === 'settings'" />
      </main>
    </div>

    <!-- 全局单屏极速新建评估任务弹窗 -->
    <CreateTaskModal
      :open="createModalOpen"
      :initial-draft="createModalDraft"
      @close="closeCreateTaskModal"
      @created="onTaskCreated"
    />
  </div>
</template>
