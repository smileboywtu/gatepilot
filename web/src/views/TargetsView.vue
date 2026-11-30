<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  Building2,
  ChevronDown,
  Clock,
  CopyCheck,
  Crosshair,
  ExternalLink,
  Eye,
  EyeOff,
  Globe,
  History,
  Layers,
  Link2,
  List,
  ListChecks,
  Play,
  RefreshCw,
  Search,
  ShieldAlert,
  ShieldCheck,
} from 'lucide-vue-next'
import PageHeader from '@/components/ui/PageHeader.vue'
import StatCard from '@/components/ui/StatCard.vue'
import FilterBar from '@/components/ui/FilterBar.vue'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Tabs, { type TabItem } from '@/components/ui/Tabs.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import { getTargetWorkspace, listTargets, patchFinding } from '@/api/client'
import { SEVERITY_META, TASK_STATUS_META } from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import type { CentralFinding, TargetSummary, TargetWorkspaceResponse } from '@/api/types'

const props = defineProps<{
  initialTargetKey?: string | null
}>()

const emit = defineEmits<{
  openTask: [taskId: string]
  launchTaskFromUrl: [payload: { url: string; company?: string }]
  clearInitialTarget: []
}>()

const loading = ref(false)
const detailLoading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')
const keyword = ref('')
const targets = ref<TargetSummary[]>([])

const selectedKey = ref<string | null>(props.initialTargetKey || null)
const workspace = ref<TargetWorkspaceResponse | null>(null)
const workspaceTab = ref<'findings' | 'assets' | 'tasks'>('findings')

const findingViewMode = ref<'flat' | 'by_task'>('flat')
const showAllTriaged = ref(false)
const findingStatusFilter = ref<'all' | 'open' | 'regressed' | 'fixed' | 'duplicate' | 'false_positive' | 'ignored'>('all')
const findingSeverityFilter = ref<string>('all')
const findingKeyword = ref('')
const expandedFindingId = ref<string | null>(null)
const expandedGroupKeys = ref<Record<string, boolean>>({})
const openTriageId = ref<string | null>(null)
const triagingId = ref<string | null>(null)
const assetKeyword = ref('')

const filteredTargets = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return targets.value
  return targets.value.filter(
    (t) =>
      t.main_domain.toLowerCase().includes(kw) ||
      (t.company || '').toLowerCase().includes(kw) ||
      t.hosts.some((h) => h.toLowerCase().includes(kw)),
  )
})

const totalStats = computed(() => {
  let assets = 0
  let openFindings = 0
  let tasks = 0
  for (const t of targets.value) {
    assets += t.assets_count
    openFindings += t.open_findings_count + t.regressed_findings_count
    tasks += t.tasks_count
  }
  return { targets: targets.value.length, assets, openFindings, tasks }
})

function normalizeStatus(status?: string): string {
  return (status || 'open').trim().toLowerCase()
}

function isHiddenByDefault(status?: string): boolean {
  const st = normalizeStatus(status)
  return st === 'duplicate' || st === 'false_positive'
}

function isInactiveStatus(status?: string): boolean {
  const st = normalizeStatus(status)
  return st === 'duplicate' || st === 'false_positive' || st === 'ignored'
}

function severityRank(sev?: string): number {
  switch ((sev || '').toLowerCase()) {
    case 'critical':
      return 5
    case 'high':
      return 4
    case 'medium':
      return 3
    case 'low':
      return 2
    default:
      return 1
  }
}

const hiddenTriagedCount = computed(() => {
  const list = workspace.value?.findings || []
  return list.filter((f) => isHiddenByDefault(f.status)).length
})

// Count active (open/regressed) findings that share a fingerprint with another active finding (suspected duplicates awaiting triage).
const pendingSuspectedDupCount = computed(() => {
  const list = workspace.value?.findings || []
  const byFP = new Map<string, number>()
  for (const f of list) {
    const st = normalizeStatus(f.status)
    if (st !== 'open' && st !== 'regressed') continue
    const fp = (f.fingerprint || '').trim()
    if (!fp) continue
    byFP.set(fp, (byFP.get(fp) || 0) + 1)
  }
  let extra = 0
  for (const count of byFP.values()) {
    if (count > 1) extra += count - 1
  }
  return extra
})

const workspaceOpenCount = computed(() => {
  const t = workspace.value?.target
  if (!t) return 0
  return t.open_findings_count + t.regressed_findings_count
})

const workspaceFixedCount = computed(() => workspace.value?.target.fixed_findings_count ?? 0)
const workspaceMarkedDupCount = computed(() => workspace.value?.target.duplicate_findings_count ?? 0)
const workspaceMarkedFPCount = computed(() => workspace.value?.target.false_positive_findings_count ?? 0)

const workspaceTabs = computed<TabItem[]>(() => [
  {
    id: 'findings',
    label: '漏洞库',
    badge: workspace.value?.findings.length ?? 0,
  },
  {
    id: 'assets',
    label: '聚合资产',
    badge: urlAssets.value.length,
  },
  {
    id: 'tasks',
    label: '历史任务',
    badge: workspace.value?.tasks.length ?? 0,
  },
])

const urlAssets = computed(() => {
  const all = workspace.value?.assets || []
  return all.filter((n) => n.kind === 'url' || n.kind === 'endpoint' || n.kind === 'entry_point')
})

const filteredAssets = computed(() => {
  const kw = assetKeyword.value.trim().toLowerCase()
  if (!kw) return urlAssets.value
  return urlAssets.value.filter((a) => {
    const hay = `${a.label} ${a.url || ''} ${a.domain || ''} ${a.method || ''}`.toLowerCase()
    return hay.includes(kw)
  })
})

const filteredFindings = computed(() => {
  const list = workspace.value?.findings || []
  const kw = findingKeyword.value.trim().toLowerCase()
  const explicitHiddenFilter =
    findingStatusFilter.value === 'duplicate' || findingStatusFilter.value === 'false_positive'
  return list.filter((f) => {
    const st = normalizeStatus(f.status)
    if (!showAllTriaged.value && !explicitHiddenFilter && isHiddenByDefault(st)) {
      return false
    }
    if (findingStatusFilter.value !== 'all' && st !== findingStatusFilter.value) {
      return false
    }
    if (findingSeverityFilter.value !== 'all' && f.severity !== findingSeverityFilter.value) {
      return false
    }
    if (kw) {
      const hay = `${f.title} ${f.entry_point} ${f.host} ${f.path} ${f.fingerprint} ${f.vuln_type} ${f.source_task_id}`.toLowerCase()
      if (!hay.includes(kw)) return false
    }
    return true
  })
})

interface FoldedFindingGroup {
  key: string
  primary: CentralFinding
  siblings: CentralFinding[]
  openSiblingsCount: number
}

const foldedFindingGroups = computed<FoldedFindingGroup[]>(() => {
  const buckets = new Map<string, CentralFinding[]>()
  for (const f of filteredFindings.value) {
    const key = (f.fingerprint || '').trim() || f.id
    const arr = buckets.get(key)
    if (arr) {
      arr.push(f)
    } else {
      buckets.set(key, [f])
    }
  }
  const groups: FoldedFindingGroup[] = []
  for (const [key, items] of buckets.entries()) {
    const sorted = [...items].sort((a, b) => {
      const aInactive = isInactiveStatus(a.status) ? 1 : 0
      const bInactive = isInactiveStatus(b.status) ? 1 : 0
      if (aInactive !== bInactive) return aInactive - bInactive
      const sevDiff = severityRank(b.severity) - severityRank(a.severity)
      if (sevDiff !== 0) return sevDiff
      return new Date(b.last_seen_at || b.created_at).getTime() - new Date(a.last_seen_at || a.created_at).getTime()
    })
    const primary = sorted[0]
    const siblings = sorted.slice(1)
    const openSiblingsCount = siblings.filter((s) => !isInactiveStatus(s.status) && normalizeStatus(s.status) !== 'fixed').length
    groups.push({
      key,
      primary,
      siblings,
      openSiblingsCount,
    })
  }
  groups.sort((a, b) => {
    const sevDiff = severityRank(b.primary.severity) - severityRank(a.primary.severity)
    if (sevDiff !== 0) return sevDiff
    return new Date(b.primary.last_seen_at || b.primary.created_at).getTime() - new Date(a.primary.last_seen_at || a.primary.created_at).getTime()
  })
  return groups
})

interface TaskFindingGroup {
  taskId: string
  targetUrl: string
  createdAt: string
  score?: number
  status?: string
  findings: CentralFinding[]
}

const findingsByTaskGroups = computed<TaskFindingGroup[]>(() => {
  const taskMeta = new Map((workspace.value?.tasks || []).map((t) => [t.id, t]))
  const buckets = new Map<string, CentralFinding[]>()
  for (const f of filteredFindings.value) {
    const tid = f.source_task_id || f.run_id || f.last_task_id || 'unknown'
    const arr = buckets.get(tid)
    if (arr) {
      arr.push(f)
    } else {
      buckets.set(tid, [f])
    }
  }
  const out: TaskFindingGroup[] = []
  for (const [taskId, items] of buckets.entries()) {
    const tm = taskMeta.get(taskId)
    out.push({
      taskId,
      targetUrl: tm?.target_url || items[0]?.host || '未知入口',
      createdAt: tm?.created_at || items[0]?.created_at || '',
      score: tm?.score,
      status: tm?.status,
      findings: items,
    })
  }
  out.sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime())
  return out
})

function findingStatusLabel(status: string): string {
  switch (normalizeStatus(status)) {
    case 'fixed':
      return '已修复'
    case 'regressed':
      return '已回归'
    case 'duplicate':
      return '重复'
    case 'false_positive':
      return '误报'
    case 'ignored':
      return '已忽略'
    default:
      return '未修复 (open)'
  }
}

function findingStatusVariant(status: string): 'emerald' | 'coral' | 'amber' | 'slate' {
  switch (normalizeStatus(status)) {
    case 'fixed':
      return 'emerald'
    case 'regressed':
      return 'coral'
    case 'duplicate':
    case 'false_positive':
    case 'ignored':
      return 'slate'
    default:
      return 'amber'
  }
}

function severityMeta(sev: string) {
  return SEVERITY_META[sev as keyof typeof SEVERITY_META] || SEVERITY_META.info
}

function taskStatusMeta(st: string) {
  return TASK_STATUS_META[st as keyof typeof TASK_STATUS_META] || { label: st, badge: 'slate' as const }
}

async function loadTargets() {
  loading.value = true
  errorMsg.value = ''
  try {
    const res = await listTargets()
    targets.value = res.targets
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载目标列表失败'
  } finally {
    loading.value = false
  }
}

async function openWorkspace(key: string, silent = false) {
  selectedKey.value = key
  if (!silent) {
    detailLoading.value = true
    expandedFindingId.value = null
  }
  errorMsg.value = ''
  try {
    workspace.value = await getTargetWorkspace(key)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载目标工作区失败'
  } finally {
    detailLoading.value = false
  }
}

function backToList() {
  selectedKey.value = null
  workspace.value = null
  feedbackMsg.value = ''
  emit('clearInitialTarget')
  void loadTargets()
}

function handleLaunchAssessment(t: TargetSummary) {
  const primaryHost = t.hosts[0] || t.main_domain
  const url = /^https?:\/\//i.test(primaryHost) ? primaryHost : `https://${primaryHost}/`
  emit('launchTaskFromUrl', { url, company: t.company || t.main_domain })
}

function toggleFindingDetail(f: CentralFinding) {
  expandedFindingId.value = expandedFindingId.value === f.id ? null : f.id
}

function toggleGroupExpand(groupKey: string) {
  expandedGroupKeys.value = {
    ...expandedGroupKeys.value,
    [groupKey]: !expandedGroupKeys.value[groupKey],
  }
}

async function handleTriage(
  finding: CentralFinding,
  status: 'open' | 'fixed' | 'duplicate' | 'false_positive' | 'ignored',
  customReason?: string,
) {
  openTriageId.value = null
  triagingId.value = finding.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  const label = findingStatusLabel(status)
  try {
    await patchFinding(finding.id, {
      status,
      reason: customReason || `目标工作区人工处置：${label}`,
      task_id: finding.source_task_id || finding.run_id,
    })
    if (selectedKey.value) {
      await openWorkspace(selectedKey.value, true)
    }
    feedbackMsg.value = `已将「${finding.title}」更新为「${label}」`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '更新漏洞处置状态失败'
  } finally {
    triagingId.value = null
  }
}

async function handleMarkAllSiblingsDuplicate(group: FoldedFindingGroup) {
  const candidates = group.siblings.filter((s) => normalizeStatus(s.status) !== 'duplicate')
  if (!candidates.length) return
  errorMsg.value = ''
  feedbackMsg.value = ''
  triagingId.value = group.primary.id
  try {
    for (const sib of candidates) {
      await patchFinding(sib.id, {
        status: 'duplicate',
        reason: `目标工作区批量标重复（归并至 ${group.primary.id}）`,
        task_id: sib.source_task_id || sib.run_id,
      })
    }
    if (selectedKey.value) {
      await openWorkspace(selectedKey.value, true)
    }
    feedbackMsg.value = `已将 ${candidates.length} 条疑似同类漏洞批量标记为重复`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '批量标记重复失败'
  } finally {
    triagingId.value = null
  }
}

function handleDocumentClick(e: MouseEvent) {
  if (!openTriageId.value) return
  const target = e.target as HTMLElement | null
  if (!target?.closest('[data-ws-triage-menu]')) {
    openTriageId.value = null
  }
}

watch(
  () => props.initialTargetKey,
  (val) => {
    if (val) {
      void openWorkspace(val)
    }
  },
)

onMounted(async () => {
  document.addEventListener('click', handleDocumentClick)
  await loadTargets()
  if (props.initialTargetKey) {
    await openWorkspace(props.initialTargetKey)
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('click', handleDocumentClick)
})
</script>

<template>
  <div class="space-y-5">
    <!-- 详情态：单个目标工作区 -->
    <template v-if="selectedKey">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-3">
          <Button variant="outline" size="sm" @click="backToList">
            <ArrowLeft class="h-3.5 w-3.5" />
            <span>返回目标列表</span>
          </Button>
          <div>
            <div class="flex items-center gap-2">
              <Crosshair class="h-4 w-4 text-neutral-700" />
              <h1 class="text-lg font-semibold text-neutral-950">
                {{ workspace?.target.main_domain || selectedKey }}
              </h1>
              <Badge v-if="workspace?.target.company" variant="slate">
                {{ workspace.target.company }}
              </Badge>
            </div>
            <p class="mt-0.5 text-xs text-neutral-500">
              主域名归并工作区 · 同主域名下的全部子域资产、跨任务漏洞记录与人工处置审计集中管理
            </p>
          </div>
        </div>
        <div class="flex items-center gap-2">
          <Button variant="outline" size="sm" :disabled="detailLoading" @click="openWorkspace(selectedKey)">
            <RefreshCw class="h-3.5 w-3.5" :class="detailLoading && 'animate-spin'" />
            <span>刷新</span>
          </Button>
          <Button
            v-if="workspace?.target"
            variant="primary"
            size="sm"
            @click="handleLaunchAssessment(workspace.target)"
          >
            <Play class="h-3.5 w-3.5" />
            <span>发起新一轮评估</span>
          </Button>
        </div>
      </div>

      <div
        v-if="errorMsg"
        class="rounded-xl border border-red-300 bg-red-50 px-4 py-2.5 text-xs text-red-700"
      >
        {{ errorMsg }}
      </div>
      <div
        v-if="feedbackMsg"
        class="rounded-xl border border-emerald-300 bg-emerald-50 px-4 py-2.5 text-xs text-emerald-800"
      >
        {{ feedbackMsg }}
      </div>

      <template v-if="workspace">
        <!-- 指标概览：Open / 已修复 / 疑似重复随处置实时更新 -->
        <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <StatCard
            label="未修复漏洞（Open）"
            :value="workspaceOpenCount"
            :hint="`含回归 ${workspace.target.regressed_findings_count} 条 · 累计 ${workspace.target.total_findings_count} 条`"
          />
          <StatCard
            label="已修复漏洞"
            :value="workspaceFixedCount"
            :hint="`最近防御评分 ${workspace.target.last_score} / 100`"
          />
          <StatCard
            label="疑似重复"
            :value="pendingSuspectedDupCount"
            :hint="`已标重复 ${workspaceMarkedDupCount} 条 · 已标误报 ${workspaceMarkedFPCount} 条`"
          />
          <StatCard
            label="聚合资产 / 历史任务"
            :value="`${workspace.target.assets_count} / ${workspace.target.tasks_count}`"
            :hint="`${workspace.target.hosts.length} 个子域主机`"
          />
        </div>

        <!-- 子域主机列表与最近结论 -->
        <Card class="space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="text-xs font-medium text-neutral-500">已归并主机：</span>
              <Badge
                v-for="h in workspace.target.hosts"
                :key="h"
                variant="slate"
                class="font-mono-code text-[11px]"
              >
                {{ h }}
              </Badge>
              <span v-if="!workspace.target.hosts.length" class="text-xs text-neutral-400">暂无主机记录</span>
            </div>
            <button
              v-if="workspace.target.last_task_id"
              type="button"
              class="inline-flex items-center gap-1 text-xs font-medium text-neutral-700 hover:text-neutral-950 cursor-pointer"
              @click="emit('openTask', workspace.target.last_task_id)"
            >
              <span>打开最近任务</span>
              <ExternalLink class="h-3 w-3" />
            </button>
          </div>
          <p v-if="workspace.target.last_summary" class="text-xs leading-relaxed text-neutral-600">
            <span class="font-medium text-neutral-800">上次评估结论：</span>{{ workspace.target.last_summary }}
          </p>
        </Card>

        <!-- 工作区子页签 -->
        <Tabs
          :model-value="workspaceTab"
          :items="workspaceTabs"
          @update:model-value="(v) => (workspaceTab = v as 'findings' | 'assets' | 'tasks')"
        />

        <!-- 页签 1：目标漏洞库（扁平读时折叠 / 按任务分组 + 隐藏重复/误报切换 + 一键标记） -->
        <Card v-if="workspaceTab === 'findings'" :padded="false" class="overflow-visible">
          <div class="flex flex-wrap items-center justify-between gap-2.5 border-b border-neutral-200 px-4 py-3">
            <div class="flex flex-wrap items-center gap-2">
              <ShieldAlert class="h-4 w-4 text-neutral-700" />
              <span class="text-sm font-semibold text-neutral-950">目标漏洞列表</span>
              <Badge variant="slate" class="font-mono-code text-[11px]">
                展示 {{ filteredFindings.length }} / 共 {{ workspace.findings.length }} 条
              </Badge>

              <!-- 按任务分组 / 扁平列表 切换 -->
              <div class="ml-1 inline-flex rounded-lg border border-neutral-300 bg-neutral-100 p-0.5 text-xs">
                <button
                  type="button"
                  class="inline-flex items-center gap-1 rounded-md px-2.5 py-1 font-medium transition-colors cursor-pointer"
                  :class="
                    findingViewMode === 'flat'
                      ? 'bg-white text-neutral-950 shadow-xs'
                      : 'text-neutral-600 hover:text-neutral-950'
                  "
                  @click="findingViewMode = 'flat'"
                >
                  <List class="h-3 w-3" />
                  <span>扁平列表</span>
                </button>
                <button
                  type="button"
                  class="inline-flex items-center gap-1 rounded-md px-2.5 py-1 font-medium transition-colors cursor-pointer"
                  :class="
                    findingViewMode === 'by_task'
                      ? 'bg-white text-neutral-950 shadow-xs'
                      : 'text-neutral-600 hover:text-neutral-950'
                  "
                  @click="findingViewMode = 'by_task'"
                >
                  <Layers class="h-3 w-3" />
                  <span>按任务分组</span>
                </button>
              </div>
            </div>

            <div class="flex flex-wrap items-center gap-2 text-xs">
              <!-- 默认隐藏 duplicate / false_positive，可一键切换显示全部 -->
              <button
                type="button"
                class="inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition-colors cursor-pointer"
                :class="
                  showAllTriaged
                    ? 'border-neutral-900 bg-neutral-900 text-white'
                    : 'border-neutral-300 bg-white text-neutral-700 hover:border-neutral-900'
                "
                @click="showAllTriaged = !showAllTriaged"
              >
                <Eye v-if="showAllTriaged" class="h-3.5 w-3.5" />
                <EyeOff v-else class="h-3.5 w-3.5" />
                <span>{{ showAllTriaged ? '已显示全部' : '隐藏重复/误报' }}</span>
                <span
                  v-if="hiddenTriagedCount > 0"
                  class="rounded px-1 font-mono-code text-[10px]"
                  :class="showAllTriaged ? 'bg-white/20 text-white' : 'bg-neutral-100 text-neutral-600'"
                >
                  {{ hiddenTriagedCount }}
                </span>
              </button>

              <div class="relative">
                <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
                <input
                  v-model="findingKeyword"
                  type="text"
                  placeholder="搜索标题、入口、指纹、任务..."
                  class="h-8 w-48 rounded-lg border border-neutral-300 bg-white pl-8 pr-2.5 text-xs text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none"
                />
              </div>
              <select
                v-model="findingStatusFilter"
                class="h-8 rounded-lg border border-neutral-300 bg-white px-2 text-xs text-neutral-900 focus:border-neutral-900 focus:outline-none"
              >
                <option value="all">全部状态</option>
                <option value="open">未修复 (open)</option>
                <option value="regressed">已回归 (regressed)</option>
                <option value="fixed">已修复 (fixed)</option>
                <option value="duplicate">重复 (duplicate)</option>
                <option value="false_positive">误报 (false_positive)</option>
                <option value="ignored">已忽略 (ignored)</option>
              </select>
              <select
                v-model="findingSeverityFilter"
                class="h-8 rounded-lg border border-neutral-300 bg-white px-2 text-xs text-neutral-900 focus:border-neutral-900 focus:outline-none"
              >
                <option value="all">全部级别</option>
                <option value="critical">危急</option>
                <option value="high">高危</option>
                <option value="medium">中危</option>
                <option value="low">低危</option>
                <option value="info">提示</option>
              </select>
            </div>
          </div>

          <div v-if="!filteredFindings.length" class="p-8">
            <EmptyState
              :icon="ShieldCheck"
              title="暂无匹配的漏洞记录"
              :description="
                hiddenTriagedCount > 0 && !showAllTriaged
                  ? `当前隐藏了 ${hiddenTriagedCount} 条重复/误报记录，可点击右上角切换显示全部。`
                  : '当前筛选条件下未找到漏洞记录。'
              "
            />
          </div>

          <!-- 视图 A：扁平列表（同指纹读时折叠「另有 N 条疑似同类」，可展开一键标重复） -->
          <div v-else-if="findingViewMode === 'flat'" class="divide-y divide-neutral-200">
            <div
              v-for="group in foldedFindingGroups"
              :key="group.key"
              class="px-4 py-3 transition-colors hover:bg-neutral-50/70"
              :class="isInactiveStatus(group.primary.status) && 'bg-neutral-50/70 opacity-60'"
            >
              <!-- 主条目 -->
              <div class="flex flex-wrap items-start justify-between gap-2">
                <button
                  type="button"
                  class="flex min-w-0 flex-1 flex-col gap-1 text-left cursor-pointer"
                  @click="toggleFindingDetail(group.primary)"
                >
                  <div class="flex flex-wrap items-center gap-2">
                    <Badge :variant="severityMeta(group.primary.severity).badge">
                      {{ severityMeta(group.primary.severity).label }}
                    </Badge>
                    <Badge :variant="findingStatusVariant(group.primary.status)">
                      {{ findingStatusLabel(group.primary.status) }}
                    </Badge>
                    <span
                      class="text-sm font-medium"
                      :class="isInactiveStatus(group.primary.status) ? 'text-neutral-500 line-through' : 'text-neutral-950'"
                    >
                      {{ group.primary.title }}
                    </span>
                  </div>
                  <div class="flex flex-wrap items-center gap-3 text-xs text-neutral-500">
                    <span class="font-mono-code">{{ group.primary.entry_point || `${group.primary.host}${group.primary.path}` }}</span>
                    <span class="font-mono-code text-[11px] text-neutral-400">任务 {{ group.primary.source_task_id || group.primary.run_id }}</span>
                    <span class="font-mono-code text-[11px] text-neutral-400">指纹 {{ group.primary.fingerprint }}</span>
                    <span>最近发现 {{ formatTime(group.primary.last_seen_at) }}</span>
                  </div>
                </button>
                <div class="flex shrink-0 items-center gap-1.5">
                  <Button
                    v-if="group.primary.source_task_id || group.primary.last_task_id"
                    variant="outline"
                    size="sm"
                    @click="emit('openTask', group.primary.source_task_id || group.primary.last_task_id)"
                  >
                    <span>查看任务</span>
                    <ExternalLink class="h-3 w-3" />
                  </Button>
                  <!-- 处置菜单 -->
                  <div class="relative" data-ws-triage-menu>
                    <Button
                      variant="outline"
                      size="sm"
                      :disabled="triagingId === group.primary.id"
                      @click="openTriageId = openTriageId === group.primary.id ? null : group.primary.id"
                    >
                      <span>{{ triagingId === group.primary.id ? '处置中' : '处置' }}</span>
                      <ChevronDown class="h-3 w-3" />
                    </Button>
                    <div
                      v-if="openTriageId === group.primary.id"
                      class="absolute right-0 top-full z-30 mt-1 w-36 rounded-lg border border-neutral-200 bg-white py-1 text-left shadow-lg"
                    >
                      <button
                        type="button"
                        class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-800 hover:bg-neutral-100 cursor-pointer"
                        @click="handleTriage(group.primary, 'duplicate')"
                      >
                        <span>标为重复</span>
                        <span class="font-mono-code text-[10px] text-neutral-400">duplicate</span>
                      </button>
                      <button
                        type="button"
                        class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-800 hover:bg-neutral-100 cursor-pointer"
                        @click="handleTriage(group.primary, 'false_positive')"
                      >
                        <span>标为误报</span>
                        <span class="font-mono-code text-[10px] text-neutral-400">FP</span>
                      </button>
                      <button
                        type="button"
                        class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-emerald-700 hover:bg-emerald-50 cursor-pointer"
                        @click="handleTriage(group.primary, 'fixed')"
                      >
                        <span>标为已修复</span>
                        <span class="font-mono-code text-[10px] text-emerald-500">fixed</span>
                      </button>
                      <div class="my-1 border-t border-neutral-100" />
                      <button
                        type="button"
                        class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-700 hover:bg-neutral-100 cursor-pointer"
                        @click="handleTriage(group.primary, 'open')"
                      >
                        <span>恢复未修复</span>
                        <span class="font-mono-code text-[10px] text-neutral-400">open</span>
                      </button>
                    </div>
                  </div>
                </div>
              </div>

              <!-- 展开详情：摘要、修复建议、状态变更审计 -->
              <div
                v-if="expandedFindingId === group.primary.id"
                class="mt-3 space-y-2.5 rounded-lg border border-neutral-200 bg-neutral-50/70 p-3 text-xs"
              >
                <div class="grid gap-1 text-neutral-700 sm:grid-cols-2">
                  <div><span class="text-neutral-500">归属主机：</span><span class="font-mono-code">{{ group.primary.host }}</span></div>
                  <div><span class="text-neutral-500">漏洞分类：</span><span class="font-mono-code">{{ group.primary.vuln_type }}</span></div>
                  <div><span class="text-neutral-500">来源任务：</span><span class="font-mono-code">{{ group.primary.source_task_id }}</span>（{{ formatTime(group.primary.first_seen_at) }}）</div>
                  <div><span class="text-neutral-500">记录 ID：</span><span class="font-mono-code">{{ group.primary.id }}</span></div>
                </div>
                <div v-if="group.primary.summary" class="text-neutral-700">
                  <div class="font-medium text-neutral-900">分析摘要</div>
                  <p class="mt-0.5 whitespace-pre-wrap leading-relaxed">{{ group.primary.summary }}</p>
                </div>
                <div v-if="group.primary.remediation" class="text-neutral-700">
                  <div class="font-medium text-neutral-900">修复建议</div>
                  <p class="mt-0.5 whitespace-pre-wrap leading-relaxed">{{ group.primary.remediation }}</p>
                </div>
                <div v-if="group.primary.status_history?.length" class="border-t border-neutral-200 pt-2">
                  <div class="mb-1 flex items-center gap-1.5 font-medium text-neutral-900">
                    <History class="h-3.5 w-3.5 text-neutral-500" />
                    <span>状态变更历史</span>
                  </div>
                  <ul class="space-y-1 text-neutral-600">
                    <li v-for="h in group.primary.status_history" :key="h.id" class="flex flex-wrap items-center gap-2">
                      <span class="font-mono-code text-[11px] text-neutral-400">{{ formatTime(h.created_at) }}</span>
                      <span>{{ h.from_status || '新建' }} → {{ h.to_status }}</span>
                      <span v-if="h.reason" class="text-neutral-500">（{{ h.reason }}）</span>
                      <span v-if="h.changed_by || h.operator" class="text-neutral-400">by {{ h.operator || h.changed_by }}</span>
                    </li>
                  </ul>
                </div>
              </div>

              <!-- 折叠提示：另有 N 条疑似同类，可展开并一键标记 -->
              <div
                v-if="group.siblings.length > 0"
                class="mt-2.5 rounded-lg border border-amber-200/80 bg-amber-50/50 px-3 py-2 text-xs"
              >
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <button
                    type="button"
                    class="inline-flex items-center gap-1.5 font-medium text-amber-900 hover:text-amber-950 cursor-pointer"
                    @click="toggleGroupExpand(group.key)"
                  >
                    <ChevronDown
                      class="h-3.5 w-3.5 transition-transform"
                      :class="expandedGroupKeys[group.key] && 'rotate-180'"
                    />
                    <span>另有 {{ group.siblings.length }} 条疑似同类</span>
                    <span class="font-normal text-amber-700">（相同指纹，来自不同任务）</span>
                  </button>
                  <Button
                    v-if="group.openSiblingsCount > 0"
                    variant="outline"
                    size="sm"
                    class="h-6 border-amber-300 bg-white px-2 text-[11px] text-amber-900 hover:bg-amber-100"
                    :disabled="triagingId === group.primary.id"
                    @click="handleMarkAllSiblingsDuplicate(group)"
                  >
                    <CopyCheck class="h-3 w-3" />
                    <span>一键标重复（{{ group.openSiblingsCount }}）</span>
                  </Button>
                </div>

                <div v-if="expandedGroupKeys[group.key]" class="mt-2 divide-y divide-amber-200/60 border-t border-amber-200/70 pt-2">
                  <div
                    v-for="sib in group.siblings"
                    :key="sib.id"
                    class="flex flex-wrap items-center justify-between gap-2 py-1.5"
                    :class="isInactiveStatus(sib.status) && 'opacity-60'"
                  >
                    <div class="min-w-0 flex-1">
                      <div class="flex flex-wrap items-center gap-1.5">
                        <Badge :variant="severityMeta(sib.severity).badge" class="text-[10px]">
                          {{ severityMeta(sib.severity).label }}
                        </Badge>
                        <Badge :variant="findingStatusVariant(sib.status)" class="text-[10px]">
                          {{ findingStatusLabel(sib.status) }}
                        </Badge>
                        <span
                          class="truncate font-medium"
                          :class="isInactiveStatus(sib.status) ? 'text-neutral-500 line-through' : 'text-neutral-900'"
                        >
                          {{ sib.title }}
                        </span>
                      </div>
                      <div class="mt-0.5 flex flex-wrap items-center gap-3 text-[11px] text-neutral-500">
                        <span class="font-mono-code">任务 {{ sib.source_task_id || sib.run_id }}</span>
                        <span>{{ formatTime(sib.last_seen_at || sib.created_at) }}</span>
                        <span class="font-mono-code text-neutral-400">{{ sib.id }}</span>
                      </div>
                    </div>
                    <div class="flex shrink-0 items-center gap-1.5">
                      <Button
                        v-if="normalizeStatus(sib.status) !== 'duplicate'"
                        variant="outline"
                        size="sm"
                        class="h-7 px-2 text-[11px]"
                        :disabled="triagingId === sib.id"
                        @click="handleTriage(sib, 'duplicate', `一键标重复（归并至 ${group.primary.id}）`)"
                      >
                        <CopyCheck class="h-3 w-3" />
                        <span>标重复</span>
                      </Button>
                      <Button
                        v-else
                        variant="outline"
                        size="sm"
                        class="h-7 px-2 text-[11px]"
                        :disabled="triagingId === sib.id"
                        @click="handleTriage(sib, 'open', '恢复未修复')"
                      >
                        <span>恢复 open</span>
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        class="h-7 px-2 text-[11px]"
                        :disabled="triagingId === sib.id"
                        @click="handleTriage(sib, 'false_positive')"
                      >
                        <span>标误报</span>
                      </Button>
                      <button
                        v-if="sib.source_task_id"
                        type="button"
                        class="text-[11px] text-neutral-600 hover:text-neutral-950 cursor-pointer"
                        @click="emit('openTask', sib.source_task_id)"
                      >
                        任务 ↗
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <!-- 视图 B：按任务分组 -->
          <div v-else class="divide-y divide-neutral-200">
            <div v-for="tg in findingsByTaskGroups" :key="tg.taskId" class="bg-white">
              <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-100 bg-neutral-50/80 px-4 py-2 text-xs">
                <div class="flex flex-wrap items-center gap-2">
                  <Badge v-if="tg.status" :variant="taskStatusMeta(tg.status).badge" class="text-[10px]">
                    {{ taskStatusMeta(tg.status).label }}
                  </Badge>
                  <span class="font-mono-code font-semibold text-neutral-900">{{ tg.taskId }}</span>
                  <span class="font-mono-code text-neutral-500">{{ tg.targetUrl }}</span>
                  <Badge variant="slate" class="font-mono-code text-[10px]">{{ tg.findings.length }} 条</Badge>
                  <span v-if="tg.createdAt" class="text-neutral-400">{{ formatTime(tg.createdAt) }}</span>
                </div>
                <button
                  type="button"
                  class="inline-flex items-center gap-1 font-medium text-neutral-700 hover:text-neutral-950 cursor-pointer"
                  @click="emit('openTask', tg.taskId)"
                >
                  <span>打开任务</span>
                  <ExternalLink class="h-3 w-3" />
                </button>
              </div>
              <div class="divide-y divide-neutral-100">
                <div
                  v-for="f in tg.findings"
                  :key="f.id"
                  class="flex flex-wrap items-start justify-between gap-2 px-4 py-2.5 transition-colors hover:bg-neutral-50/70"
                  :class="isInactiveStatus(f.status) && 'bg-neutral-50/60 opacity-60'"
                >
                  <button
                    type="button"
                    class="flex min-w-0 flex-1 flex-col gap-1 text-left cursor-pointer"
                    @click="toggleFindingDetail(f)"
                  >
                    <div class="flex flex-wrap items-center gap-2">
                      <Badge :variant="severityMeta(f.severity).badge">
                        {{ severityMeta(f.severity).label }}
                      </Badge>
                      <Badge :variant="findingStatusVariant(f.status)">
                        {{ findingStatusLabel(f.status) }}
                      </Badge>
                      <span
                        class="text-sm font-medium"
                        :class="isInactiveStatus(f.status) ? 'text-neutral-500 line-through' : 'text-neutral-950'"
                      >
                        {{ f.title }}
                      </span>
                    </div>
                    <div class="flex flex-wrap items-center gap-3 text-xs text-neutral-500">
                      <span class="font-mono-code">{{ f.entry_point || `${f.host}${f.path}` }}</span>
                      <span class="font-mono-code text-[11px] text-neutral-400">指纹 {{ f.fingerprint }}</span>
                      <span>{{ formatTime(f.last_seen_at || f.created_at) }}</span>
                    </div>
                  </button>
                  <div class="relative shrink-0" data-ws-triage-menu>
                    <Button
                      variant="outline"
                      size="sm"
                      :disabled="triagingId === f.id"
                      @click="openTriageId = openTriageId === f.id ? null : f.id"
                    >
                      <span>{{ triagingId === f.id ? '处置中' : '处置' }}</span>
                      <ChevronDown class="h-3 w-3" />
                    </Button>
                    <div
                      v-if="openTriageId === f.id"
                      class="absolute right-0 top-full z-30 mt-1 w-36 rounded-lg border border-neutral-200 bg-white py-1 text-left shadow-lg"
                    >
                      <button
                        type="button"
                        class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-800 hover:bg-neutral-100 cursor-pointer"
                        @click="handleTriage(f, 'duplicate')"
                      >
                        <span>标为重复</span>
                        <span class="font-mono-code text-[10px] text-neutral-400">duplicate</span>
                      </button>
                      <button
                        type="button"
                        class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-800 hover:bg-neutral-100 cursor-pointer"
                        @click="handleTriage(f, 'false_positive')"
                      >
                        <span>标为误报</span>
                        <span class="font-mono-code text-[10px] text-neutral-400">FP</span>
                      </button>
                      <button
                        type="button"
                        class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-emerald-700 hover:bg-emerald-50 cursor-pointer"
                        @click="handleTriage(f, 'fixed')"
                      >
                        <span>标为已修复</span>
                        <span class="font-mono-code text-[10px] text-emerald-500">fixed</span>
                      </button>
                      <div class="my-1 border-t border-neutral-100" />
                      <button
                        type="button"
                        class="flex w-full items-center justify-between px-3 py-1.5 text-xs text-neutral-700 hover:bg-neutral-100 cursor-pointer"
                        @click="handleTriage(f, 'open')"
                      >
                        <span>恢复未修复</span>
                        <span class="font-mono-code text-[10px] text-neutral-400">open</span>
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </Card>

        <!-- 页签 2：聚合资产 -->
        <Card v-if="workspaceTab === 'assets'" :padded="false" class="overflow-hidden">
          <div class="flex flex-wrap items-center justify-between gap-2.5 border-b border-neutral-200 px-4 py-3">
            <div class="flex items-center gap-2">
              <Link2 class="h-4 w-4 text-neutral-700" />
              <span class="text-sm font-semibold text-neutral-950">目标聚合资产</span>
              <Badge variant="slate" class="font-mono-code text-[11px]">
                {{ filteredAssets.length }} / {{ urlAssets.length }}
              </Badge>
            </div>
            <div class="relative">
              <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
              <input
                v-model="assetKeyword"
                type="text"
                placeholder="搜索主机、路径或方法..."
                class="h-8 w-56 rounded-lg border border-neutral-300 bg-white pl-8 pr-2.5 text-xs text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none"
              />
            </div>
          </div>

          <div v-if="!filteredAssets.length" class="p-8">
            <EmptyState :icon="Globe" title="暂无聚合资产" description="该主域名下尚未记录 URL 端点资产。" />
          </div>

          <div v-else class="overflow-x-auto">
            <table class="w-full text-left text-xs">
              <thead class="border-b border-neutral-200 bg-neutral-50 text-neutral-500">
                <tr>
                  <th class="px-4 py-2.5 font-medium">方法</th>
                  <th class="px-4 py-2.5 font-medium">主机</th>
                  <th class="px-4 py-2.5 font-medium">URL / 端点</th>
                  <th class="px-4 py-2.5 font-medium">认证方式</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-neutral-200">
                <tr v-for="a in filteredAssets" :key="a.id" class="hover:bg-neutral-50/70">
                  <td class="px-4 py-2.5 font-mono-code font-medium text-neutral-800">{{ a.method || 'GET' }}</td>
                  <td class="px-4 py-2.5 font-mono-code text-neutral-600">{{ a.domain || '—' }}</td>
                  <td class="px-4 py-2.5 font-mono-code text-neutral-900">{{ a.url || a.label }}</td>
                  <td class="px-4 py-2.5 text-neutral-600">{{ a.auth_method || '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </Card>

        <!-- 页签 3：历史任务 -->
        <Card v-if="workspaceTab === 'tasks'" :padded="false" class="overflow-hidden">
          <div class="flex items-center justify-between border-b border-neutral-200 px-4 py-3">
            <div class="flex items-center gap-2">
              <ListChecks class="h-4 w-4 text-neutral-700" />
              <span class="text-sm font-semibold text-neutral-950">历史评估任务</span>
              <Badge variant="slate" class="font-mono-code text-[11px]">{{ workspace.tasks.length }}</Badge>
            </div>
          </div>

          <div v-if="!workspace.tasks.length" class="p-8">
            <EmptyState :icon="Clock" title="暂无历史任务" description="该目标尚未关联评估任务。" />
          </div>

          <div v-else class="divide-y divide-neutral-200">
            <div
              v-for="t in workspace.tasks"
              :key="t.id"
              class="flex flex-wrap items-center justify-between gap-3 px-4 py-3 hover:bg-neutral-50/70"
            >
              <div class="min-w-0 flex-1 space-y-1">
                <div class="flex flex-wrap items-center gap-2">
                  <Badge :variant="taskStatusMeta(t.status).badge">{{ taskStatusMeta(t.status).label }}</Badge>
                  <span class="font-mono-code text-xs font-medium text-neutral-900">{{ t.target_url }}</span>
                  <span class="font-mono-code text-[11px] text-neutral-400">{{ t.id }}</span>
                </div>
                <div class="flex flex-wrap items-center gap-3 text-xs text-neutral-500">
                  <span>防御评分 {{ t.score }}/100</span>
                  <span>发现 {{ t.findings_count }} 项</span>
                  <span>请求 {{ t.requests_used }} 次</span>
                  <span>创建于 {{ formatTime(t.created_at) }}</span>
                </div>
                <p v-if="t.wrapup_summary" class="line-clamp-2 text-xs text-neutral-600">{{ t.wrapup_summary }}</p>
              </div>
              <Button variant="outline" size="sm" @click="emit('openTask', t.id)">
                <span>进入任务</span>
                <ArrowRight class="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </Card>
      </template>
    </template>

    <!-- 列表态：全部目标工作区总览 -->
    <template v-else>
      <PageHeader
        title="目标工作区"
        description="按主域名归并管理同站点及其子域资产、跨任务漏洞库与历史评估任务，支持二次评估自动继承历史基线"
      >
        <template #actions>
          <Button variant="outline" size="sm" :disabled="loading" @click="loadTargets">
            <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
            <span>刷新</span>
          </Button>
        </template>
      </PageHeader>

      <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <StatCard label="受管目标（主域名）" :value="totalStats.targets" hint="同主域名子域自动归并" />
        <StatCard label="沉淀 URL 资产" :value="totalStats.assets" hint="跨任务按目标无损合并" />
        <StatCard label="未修复漏洞（Open）" :value="totalStats.openFindings" hint="排除重复与误报实时统计" />
        <StatCard label="累计评估任务" :value="totalStats.tasks" hint="全部可追溯历史任务" />
      </div>

      <FilterBar>
        <div class="relative flex-1 min-w-[220px]">
          <Search class="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
          <input
            v-model="keyword"
            type="text"
            placeholder="搜索主域名、子域主机或企业主体..."
            class="h-9 w-full rounded-lg border border-neutral-300 bg-white pl-9 pr-3 text-xs text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none"
          />
        </div>
      </FilterBar>

      <div
        v-if="errorMsg"
        class="rounded-xl border border-red-300 bg-red-50 px-4 py-2.5 text-xs text-red-700"
      >
        {{ errorMsg }}
      </div>

      <Card v-if="!filteredTargets.length && !loading" class="p-10">
        <EmptyState
          :icon="Crosshair"
          title="暂无目标工作区数据"
          description="创建并运行评估任务后，系统将自动按主域名沉淀资产、漏洞记录与历史结论。"
        />
      </Card>

      <div v-else class="grid gap-3 md:grid-cols-2">
        <Card
          v-for="t in filteredTargets"
          :key="t.id"
          class="flex flex-col justify-between gap-3 transition-colors hover:border-neutral-400"
        >
          <div class="space-y-2.5">
            <div class="flex items-start justify-between gap-2">
              <button
                type="button"
                class="flex min-w-0 flex-1 flex-col text-left cursor-pointer"
                @click="openWorkspace(t.main_domain)"
              >
                <div class="flex items-center gap-2">
                  <Globe class="h-4 w-4 shrink-0 text-neutral-700" />
                  <span class="truncate text-base font-semibold text-neutral-950">{{ t.main_domain }}</span>
                </div>
                <span v-if="t.company" class="mt-0.5 flex items-center gap-1 text-xs text-neutral-500">
                  <Building2 class="h-3 w-3" />
                  <span>{{ t.company }}</span>
                </span>
              </button>
              <Badge :variant="t.open_findings_count + t.regressed_findings_count > 0 ? 'amber' : 'emerald'">
                Open {{ t.open_findings_count + t.regressed_findings_count }}
              </Badge>
            </div>

            <div class="flex flex-wrap gap-1.5">
              <Badge
                v-for="h in t.hosts.slice(0, 4)"
                :key="h"
                variant="slate"
                class="font-mono-code text-[11px]"
              >
                {{ h }}
              </Badge>
              <Badge v-if="t.hosts.length > 4" variant="slate" class="text-[11px]">
                +{{ t.hosts.length - 4 }} 主机
              </Badge>
            </div>

            <div class="grid grid-cols-3 gap-2 rounded-lg border border-neutral-200 bg-neutral-50/70 px-3 py-2 text-xs">
              <div>
                <div class="text-neutral-500">资产端点</div>
                <div class="font-mono-code text-sm font-semibold text-neutral-950">{{ t.assets_count }}</div>
              </div>
              <div>
                <div class="text-neutral-500">历史任务</div>
                <div class="font-mono-code text-sm font-semibold text-neutral-950">{{ t.tasks_count }}</div>
              </div>
              <div>
                <div class="text-neutral-500">最近评分</div>
                <div class="font-mono-code text-sm font-semibold text-neutral-950">{{ t.last_score }}/100</div>
              </div>
            </div>

            <p v-if="t.last_summary" class="line-clamp-2 text-xs leading-relaxed text-neutral-600">
              {{ t.last_summary }}
            </p>
          </div>

          <div class="flex items-center justify-between gap-2 border-t border-neutral-200 pt-2.5 text-xs">
            <span class="text-neutral-500">最近活动 {{ formatTime(t.last_seen_at) }}</span>
            <div class="flex items-center gap-1.5">
              <Button variant="outline" size="sm" @click="handleLaunchAssessment(t)">
                <Play class="h-3 w-3" />
                <span>再测</span>
              </Button>
              <Button variant="primary" size="sm" @click="openWorkspace(t.main_domain)">
                <span>进入工作区</span>
                <ArrowRight class="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </Card>
      </div>
    </template>
  </div>
</template>
