<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  Droplets,
  FileBarChart2,
  FolderKanban,
  LayoutDashboard,
  Mail,
  Network,
  Play,
  RefreshCw,
  Wifi,
  WifiOff,
} from 'lucide-vue-next'
import logoUrl from '@/assets/logo.svg'
import { api } from '@/api/client'
import { DEMO_GRAPHS, DEMO_LAB_INFO, DEMO_MAIL_CONFIG, DEMO_PROJECTS, DEMO_RUNS, DEMO_TRAFFIC } from '@/api/demoData'
import type {
  CreateProjectPayload,
  ImportPayload,
  LabInfo,
  MailConfig,
  MailTestResult,
  Project,
  ProjectGraphs,
  RunReport,
  TrafficRecord,
} from '@/api/types'
import { downloadTextFile } from '@/lib/utils'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Select from '@/components/ui/Select.vue'
import TrafficReplayDrawer from '@/components/TrafficReplayDrawer.vue'
import OverviewView from '@/views/OverviewView.vue'
import ProjectsView from '@/views/ProjectsView.vue'
import GraphView from '@/views/GraphView.vue'
import MailConfigView from '@/views/MailConfigView.vue'
import ReportsView from '@/views/ReportsView.vue'

type ViewKey = 'overview' | 'projects' | 'graph' | 'mail' | 'reports'

const activeView = ref<ViewKey>('overview')
const offlineDemo = ref(true)
const loading = ref(false)
const runningAssessment = ref(false)
const resettingLab = ref(false)
const savingMail = ref(false)
const testingMail = ref(false)
const exportingReport = ref(false)

const toast = ref<{ type: 'info' | 'success' | 'error'; message: string } | null>(null)
let toastTimer: number | undefined

const projects = ref<Project[]>([...DEMO_PROJECTS])
const activeProjectId = ref<string>(DEMO_PROJECTS[0].id)
const runs = ref<RunReport[]>([...DEMO_RUNS])
const activeRunId = ref<string>(DEMO_RUNS[0].run_id)
const traffic = ref<TrafficRecord[]>([...DEMO_TRAFFIC])
const graphs = ref<ProjectGraphs>(structuredClone(DEMO_GRAPHS))
const mailConfig = ref<MailConfig>({ ...DEMO_MAIL_CONFIG })
const mailTestResult = ref<MailTestResult | null>(null)
const labInfo = ref<LabInfo>(DEMO_LAB_INFO)

const drawerOpen = ref(false)
const drawerRecordId = ref<string | undefined>(undefined)
const drawerFilter = ref<string | undefined>(undefined)

const navItems: { id: ViewKey; label: string; icon: typeof LayoutDashboard }[] = [
  { id: 'overview', label: 'Overview & Heatmap', icon: LayoutDashboard },
  { id: 'projects', label: 'Projects & Entries', icon: FolderKanban },
  { id: 'graph', label: 'Dual Graph View', icon: Network },
  { id: 'mail', label: 'Cloudflare Mail', icon: Mail },
  { id: 'reports', label: 'Findings & Reports', icon: FileBarChart2 },
]

const activeProject = computed(
  () => projects.value.find((p) => p.id === activeProjectId.value) ?? projects.value[0],
)

const activeRun = computed(
  () => runs.value.find((r) => r.run_id === activeRunId.value) ?? runs.value[0],
)

const projectOptions = computed(() =>
  projects.value.map((p) => ({
    value: p.id,
    label: p.name,
  })),
)

function showToast(message: string, type: 'info' | 'success' | 'error' = 'info') {
  toast.value = { type, message }
  if (toastTimer) window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => {
    toast.value = null
  }, 4200)
}

async function refreshAll() {
  loading.value = true
  try {
    const health = await api.getHealth()
    offlineDemo.value = health.offline

    const [projList, lab, mailCfg] = await Promise.all([
      api.listProjects(),
      api.getLabInfo(),
      api.getMailConfig(),
    ])
    projects.value = projList
    if (!projList.some((p) => p.id === activeProjectId.value) && projList.length > 0) {
      activeProjectId.value = projList[0].id
    }
    labInfo.value = lab
    mailConfig.value = mailCfg

    await loadProjectContext(activeProjectId.value)
  } finally {
    loading.value = false
  }
}

async function loadProjectContext(projectId: string) {
  const [runList, graphData] = await Promise.all([
    api.listRuns(projectId),
    api.getProjectGraph(projectId),
  ])
  runs.value = runList
  graphs.value = graphData
  if (runList.length > 0) {
    activeRunId.value = runList[0].run_id
    traffic.value = await api.listTraffic(runList[0].run_id)
  } else {
    traffic.value = await api.listTraffic()
  }
}

async function handleSelectProject(projectId: string) {
  activeProjectId.value = projectId
  await loadProjectContext(projectId)
}

async function handleSelectRun(runId: string) {
  activeRunId.value = runId
  traffic.value = await api.listTraffic(runId)
}

async function handleRunDemo() {
  runningAssessment.value = true
  try {
    const report = await api.startRun(activeProjectId.value)
    runs.value = [report, ...runs.value.filter((r) => r.run_id !== report.run_id)]
    activeRunId.value = report.run_id
    const [records, graphData] = await Promise.all([
      api.listTraffic(report.run_id),
      api.getProjectGraph(activeProjectId.value),
    ])
    traffic.value = records
    graphs.value = graphData
    showToast(`Assessment ${report.run_id} completed — Score ${report.score}/100.`, 'success')
  } catch (err) {
    showToast(`Assessment failed: ${String(err)}`, 'error')
  } finally {
    runningAssessment.value = false
  }
}

async function handleRetest(runId: string) {
  runningAssessment.value = true
  try {
    const report = await api.retestRun(runId)
    runs.value = [report, ...runs.value.filter((r) => r.run_id !== report.run_id)]
    activeRunId.value = report.run_id
    traffic.value = await api.listTraffic(report.run_id)
    showToast(`Regression retest ${report.run_id} finished — Score ${report.score}/100.`, 'success')
  } catch (err) {
    showToast(`Retest failed: ${String(err)}`, 'error')
  } finally {
    runningAssessment.value = false
  }
}

async function handleCreateProject(payload: CreateProjectPayload) {
  const created = await api.createProject(payload)
  projects.value = [created, ...projects.value.filter((p) => p.id !== created.id)]
  activeProjectId.value = created.id
  await loadProjectContext(created.id)
  showToast(`Project "${created.name}" created with Guardrails enabled.`, 'success')
}

async function handleImportTraffic(projectId: string, payload: ImportPayload) {
  const res = await api.importTraffic(projectId, payload)
  graphs.value = await api.getProjectGraph(projectId)
  showToast(res.message || `Imported ${res.imported_entries} entry point(s).`, 'success')
}

async function handleResetLab() {
  resettingLab.value = true
  try {
    await api.resetLab()
    showToast('Target Lab rate-limit counters and registered accounts reset.', 'success')
  } finally {
    resettingLab.value = false
  }
}

async function handleSaveMail(cfg: MailConfig) {
  savingMail.value = true
  try {
    mailConfig.value = await api.updateMailConfig(cfg)
    showToast('Cloudflare mail configuration saved.', 'success')
  } finally {
    savingMail.value = false
  }
}

async function handleTestMail(cfg: MailConfig) {
  testingMail.value = true
  try {
    mailTestResult.value = await api.testMailConfig(cfg)
  } finally {
    testingMail.value = false
  }
}

async function handleExportReport(format: 'markdown' | 'json') {
  exportingReport.value = true
  try {
    const content = await api.exportReport(
      activeRun.value.run_id,
      format,
      activeRun.value,
      activeProject.value?.name,
    )
    const ext = format === 'markdown' ? 'md' : 'json'
    const mime = format === 'markdown' ? 'text/markdown;charset=utf-8' : 'application/json;charset=utf-8'
    downloadTextFile(`gatepilot-${activeRun.value.run_id}.${ext}`, content, mime)
    showToast(`Exported ${format.toUpperCase()} report for ${activeRun.value.run_id}.`, 'success')
  } finally {
    exportingReport.value = false
  }
}

function openEvidenceDrawer(payload?: { recordId?: string; filter?: string }) {
  drawerRecordId.value = payload?.recordId
  drawerFilter.value = payload?.filter
  drawerOpen.value = true
}

onMounted(() => {
  refreshAll()
})
</script>

<template>
  <div class="flex min-h-screen bg-[#020617] text-slate-100">
    <!-- Persistent Obsidian Sidebar -->
    <aside class="hidden w-64 shrink-0 flex-col border-r border-[#1E293B] bg-[#0F172A]/75 lg:flex">
      <div class="flex items-center gap-3 border-b border-[#1E293B] px-5 py-4">
        <img :src="logoUrl" alt="GatePilot" class="h-9 w-9 shrink-0" />
        <div class="min-w-0">
          <div class="flex items-center gap-1.5">
            <span class="text-sm font-bold tracking-tight text-slate-100">GatePilot</span>
            <Badge variant="cyan" class="px-1.5 py-0 text-[10px]">OSS</Badge>
          </div>
          <p class="truncate text-[11px] text-slate-400">Registration Red-Team</p>
        </div>
      </div>

      <nav class="flex-1 space-y-1 p-3">
        <button
          v-for="item in navItems"
          :key="item.id"
          type="button"
          :class="[
            'flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-xs font-medium transition-all cursor-pointer',
            activeView === item.id
              ? 'bg-cyan-500/12 text-cyan-300 border border-cyan-500/30'
              : 'text-slate-400 hover:bg-[#1E293B]/60 hover:text-slate-100 border border-transparent',
          ]"
          @click="activeView = item.id"
        >
          <component :is="item.icon" class="h-4 w-4 shrink-0" />
          <span>{{ item.label }}</span>
        </button>
      </nav>

      <!-- Sidebar Footer: Traffic Drawer & Status -->
      <div class="space-y-3 border-t border-[#1E293B] p-4">
        <Button variant="cyan" size="sm" class="w-full justify-between" @click="openEvidenceDrawer()">
          <span class="inline-flex items-center gap-2">
            <Droplets class="h-3.5 w-3.5" />
            Traffic Evidence
          </span>
          <span class="rounded bg-[#020617]/80 px-1.5 py-0.5 font-mono-code text-[10px]">
            {{ traffic.length }}
          </span>
        </Button>

        <div class="rounded-lg border border-[#1E293B] bg-[#020617]/80 p-2.5 text-[11px]">
          <div class="flex items-center justify-between">
            <span class="text-slate-400">Backend Status</span>
            <span
              :class="[
                'inline-flex items-center gap-1 font-mono-code font-medium',
                offlineDemo ? 'text-amber-300' : 'text-emerald-300',
              ]"
            >
              <WifiOff v-if="offlineDemo" class="h-3 w-3" />
              <Wifi v-else class="h-3 w-3" />
              {{ offlineDemo ? 'Demo Mode' : 'Live API' }}
            </span>
          </div>
          <p class="mt-1 text-[10px] text-slate-500">
            {{
              offlineDemo
                ? 'Backend unreachable; interactive Target Lab fallback active.'
                : 'Connected to local GatePilot Go server (:8080).'
            }}
          </p>
        </div>
      </div>
    </aside>

    <!-- Main Content Shell -->
    <div class="flex min-w-0 flex-1 flex-col">
      <!-- Top Header -->
      <header class="sticky top-0 z-30 flex flex-wrap items-center justify-between gap-3 border-b border-[#1E293B] bg-[#020617]/90 px-4 py-3 backdrop-blur-md lg:px-6">
        <div class="flex items-center gap-3">
          <img :src="logoUrl" alt="GatePilot" class="h-7 w-7 lg:hidden" />
          <div class="w-60 sm:w-72">
            <Select
              :model-value="activeProjectId"
              :options="projectOptions"
              @update:model-value="handleSelectProject"
            />
          </div>
          <Badge :variant="offlineDemo ? 'amber' : 'emerald'" class="hidden sm:inline-flex">
            <Activity class="h-3 w-3" />
            {{ offlineDemo ? 'Offline Demo State' : 'Connected (:8080)' }}
          </Badge>
        </div>

        <div class="flex items-center gap-2">
          <Button variant="outline" size="sm" @click="openEvidenceDrawer()">
            <Droplets class="h-3.5 w-3.5 text-cyan-400" />
            <span class="hidden sm:inline">Replay Drawer</span>
          </Button>
          <Button variant="ghost" size="icon" title="Refresh from backend" :disabled="loading" @click="refreshAll">
            <RefreshCw class="h-4 w-4" :class="{ 'animate-spin': loading }" />
          </Button>
          <Button variant="primary" size="sm" :disabled="runningAssessment" @click="handleRunDemo">
            <Play class="h-3.5 w-3.5" />
            <span>{{ runningAssessment ? 'Running...' : 'Run Lab Demo' }}</span>
          </Button>
        </div>
      </header>

      <!-- Mobile Navigation Bar -->
      <div class="flex gap-1 overflow-x-auto border-b border-[#1E293B] bg-[#0F172A]/60 px-3 py-2 lg:hidden">
        <button
          v-for="item in navItems"
          :key="item.id"
          type="button"
          :class="[
            'inline-flex shrink-0 items-center gap-1.5 rounded-md px-2.5 py-1.5 text-xs font-medium cursor-pointer',
            activeView === item.id ? 'bg-cyan-500/15 text-cyan-300' : 'text-slate-400',
          ]"
          @click="activeView = item.id"
        >
          <component :is="item.icon" class="h-3.5 w-3.5" />
          <span>{{ item.label }}</span>
        </button>
      </div>

      <!-- Toast Notification -->
      <div v-if="toast" class="px-4 pt-4 lg:px-6">
        <div
          :class="[
            'flex items-center justify-between rounded-xl border px-4 py-2.5 text-xs',
            toast.type === 'success'
              ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-200'
              : toast.type === 'error'
                ? 'border-red-500/35 bg-red-500/10 text-red-200'
                : 'border-cyan-500/35 bg-cyan-500/10 text-cyan-200',
          ]"
        >
          <span>{{ toast.message }}</span>
          <button type="button" class="ml-4 text-slate-400 hover:text-slate-100 cursor-pointer" @click="toast = null">
            Dismiss
          </button>
        </div>
      </div>

      <!-- Active View -->
      <main class="flex-1 p-4 lg:p-6">
        <OverviewView
          v-if="activeView === 'overview'"
          :active-run="activeRun"
          :runs="runs"
          :running="runningAssessment"
          @run-demo="handleRunDemo"
          @retest="handleRetest"
          @select-run="handleSelectRun"
          @open-evidence="openEvidenceDrawer"
          @navigate="(v) => (activeView = v)"
        />

        <ProjectsView
          v-else-if="activeView === 'projects'"
          :projects="projects"
          :active-project-id="activeProjectId"
          :lab-info="labInfo"
          :resetting-lab="resettingLab"
          @select-project="handleSelectProject"
          @create-project="handleCreateProject"
          @import-traffic="handleImportTraffic"
          @reset-lab="handleResetLab"
          @run-demo="handleRunDemo"
        />

        <GraphView
          v-else-if="activeView === 'graph'"
          :graphs="graphs"
          @open-evidence="openEvidenceDrawer"
        />

        <MailConfigView
          v-else-if="activeView === 'mail'"
          :config="mailConfig"
          :saving="savingMail"
          :testing="testingMail"
          :test-result="mailTestResult"
          @save="handleSaveMail"
          @test="handleTestMail"
        />

        <ReportsView
          v-else-if="activeView === 'reports'"
          :active-run="activeRun"
          :exporting="exportingReport"
          @export-report="handleExportReport"
          @open-evidence="openEvidenceDrawer"
        />
      </main>
    </div>

    <!-- Global Traffic Evidence Replay Drawer -->
    <TrafficReplayDrawer
      :open="drawerOpen"
      :records="traffic"
      :initial-record-id="drawerRecordId"
      :initial-filter="drawerFilter"
      @close="drawerOpen = false"
    />
  </div>
</template>
