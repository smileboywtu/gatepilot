<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  Building2,
  Clock,
  Crosshair,
  ExternalLink,
  Globe,
  History,
  Link2,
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
import { getTargetWorkspace, listTargets } from '@/api/client'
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
const keyword = ref('')
const targets = ref<TargetSummary[]>([])

const selectedKey = ref<string | null>(props.initialTargetKey || null)
const workspace = ref<TargetWorkspaceResponse | null>(null)
const workspaceTab = ref<'findings' | 'assets' | 'tasks'>('findings')

const findingStatusFilter = ref<'all' | 'open' | 'regressed' | 'fixed'>('all')
const findingSeverityFilter = ref<string>('all')
const findingKeyword = ref('')
const expandedFindingId = ref<string | null>(null)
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

const workspaceTabs = computed<TabItem[]>(() => [
  {
    id: 'findings',
    label: '去重漏洞库',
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
  return list.filter((f) => {
    if (findingStatusFilter.value !== 'all' && f.status !== findingStatusFilter.value) {
      return false
    }
    if (findingSeverityFilter.value !== 'all' && f.severity !== findingSeverityFilter.value) {
      return false
    }
    if (kw) {
      const hay = `${f.title} ${f.entry_point} ${f.host} ${f.path} ${f.fingerprint} ${f.vuln_type}`.toLowerCase()
      if (!hay.includes(kw)) return false
    }
    return true
  })
})

function findingStatusLabel(status: string): string {
  switch ((status || '').toLowerCase()) {
    case 'fixed':
      return '已修复'
    case 'regressed':
      return '已回归'
    default:
      return '未修复 (open)'
  }
}

function findingStatusVariant(status: string): 'emerald' | 'coral' | 'amber' | 'slate' {
  switch ((status || '').toLowerCase()) {
    case 'fixed':
      return 'emerald'
    case 'regressed':
      return 'coral'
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

async function openWorkspace(key: string) {
  selectedKey.value = key
  detailLoading.value = true
  errorMsg.value = ''
  expandedFindingId.value = null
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

watch(
  () => props.initialTargetKey,
  (val) => {
    if (val) {
      void openWorkspace(val)
    }
  },
)

onMounted(async () => {
  await loadTargets()
  if (props.initialTargetKey) {
    await openWorkspace(props.initialTargetKey)
  }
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
              主域名归并工作区 · 同主域名下的全部子域主机、去重漏洞库与历次任务自动沉淀于此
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

      <template v-if="workspace">
        <!-- 指标概览 -->
        <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <StatCard
            label="聚合资产（URL 端点）"
            :value="workspace.target.assets_count"
            :hint="`${workspace.target.hosts.length} 个子域主机`"
          />
          <StatCard
            label="未修复漏洞（Open）"
            :value="workspace.target.open_findings_count + workspace.target.regressed_findings_count"
            :hint="`累计 ${workspace.target.total_findings_count} 条 · 已修复 ${workspace.target.fixed_findings_count} 条`"
          />
          <StatCard
            label="历史评估任务"
            :value="workspace.target.tasks_count"
            :hint="workspace.target.last_seen_at ? `最近 ${formatTime(workspace.target.last_seen_at)}` : '—'"
          />
          <StatCard
            label="最近防御评分"
            :value="`${workspace.target.last_score} / 100`"
            :hint="workspace.target.first_seen_at ? `首见 ${formatTime(workspace.target.first_seen_at)}` : '—'"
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

        <!-- 页签 1：去重漏洞库 -->
        <Card v-if="workspaceTab === 'findings'" :padded="false" class="overflow-hidden">
          <div class="flex flex-wrap items-center justify-between gap-2.5 border-b border-neutral-200 px-4 py-3">
            <div class="flex items-center gap-2">
              <ShieldAlert class="h-4 w-4 text-neutral-700" />
              <span class="text-sm font-semibold text-neutral-950">目标去重漏洞库</span>
              <Badge variant="slate" class="font-mono-code text-[11px]">
                {{ filteredFindings.length }} / {{ workspace.findings.length }}
              </Badge>
            </div>
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <div class="relative">
                <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
                <input
                  v-model="findingKeyword"
                  type="text"
                  placeholder="搜索标题、入口、指纹..."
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
              title="暂无匹配的中心化漏洞"
              description="当前筛选条件下未找到已沉淀的去重漏洞记录。"
            />
          </div>

          <div v-else class="divide-y divide-neutral-200">
            <div
              v-for="f in filteredFindings"
              :key="f.id"
              class="px-4 py-3 transition-colors hover:bg-neutral-50/80"
            >
              <div class="flex flex-wrap items-start justify-between gap-2">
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
                    <span class="text-sm font-medium text-neutral-950">{{ f.title }}</span>
                  </div>
                  <div class="flex flex-wrap items-center gap-3 text-xs text-neutral-500">
                    <span class="font-mono-code">{{ f.entry_point || `${f.host}${f.path}` }}</span>
                    <span>验证 {{ f.verify_count }} 次</span>
                    <span class="font-mono-code text-[11px] text-neutral-400">指纹 {{ f.fingerprint }}</span>
                    <span>最近发现 {{ formatTime(f.last_seen_at) }}</span>
                  </div>
                </button>
                <div class="flex shrink-0 items-center gap-1.5">
                  <Button
                    v-if="f.last_task_id || f.source_task_id"
                    variant="outline"
                    size="sm"
                    @click="emit('openTask', f.last_task_id || f.source_task_id)"
                  >
                    <span>查看任务</span>
                    <ExternalLink class="h-3 w-3" />
                  </Button>
                </div>
              </div>

              <!-- 展开详情：摘要、修复建议、状态变更审计 -->
              <div
                v-if="expandedFindingId === f.id"
                class="mt-3 space-y-2.5 rounded-lg border border-neutral-200 bg-neutral-50/70 p-3 text-xs"
              >
                <div class="grid gap-1 text-neutral-700 sm:grid-cols-2">
                  <div><span class="text-neutral-500">归属主机：</span><span class="font-mono-code">{{ f.host }}</span></div>
                  <div><span class="text-neutral-500">漏洞分类：</span><span class="font-mono-code">{{ f.vuln_type }}</span></div>
                  <div><span class="text-neutral-500">首次发现：</span>{{ formatTime(f.first_seen_at) }}（{{ f.source_task_id }}）</div>
                  <div><span class="text-neutral-500">最近确认：</span>{{ formatTime(f.last_seen_at) }}（{{ f.last_task_id }}）</div>
                </div>
                <div v-if="f.summary" class="text-neutral-700">
                  <div class="font-medium text-neutral-900">分析摘要</div>
                  <p class="mt-0.5 whitespace-pre-wrap leading-relaxed">{{ f.summary }}</p>
                </div>
                <div v-if="f.remediation" class="text-neutral-700">
                  <div class="font-medium text-neutral-900">修复建议</div>
                  <p class="mt-0.5 whitespace-pre-wrap leading-relaxed">{{ f.remediation }}</p>
                </div>
                <div v-if="f.status_history?.length" class="border-t border-neutral-200 pt-2">
                  <div class="mb-1 flex items-center gap-1.5 font-medium text-neutral-900">
                    <History class="h-3.5 w-3.5 text-neutral-500" />
                    <span>状态变更历史</span>
                  </div>
                  <ul class="space-y-1 text-neutral-600">
                    <li v-for="h in f.status_history" :key="h.id" class="flex flex-wrap items-center gap-2">
                      <span class="font-mono-code text-[11px] text-neutral-400">{{ formatTime(h.created_at) }}</span>
                      <span>{{ h.from_status || '新建' }} → {{ h.to_status }}</span>
                      <span v-if="h.reason" class="text-neutral-500">（{{ h.reason }}）</span>
                      <span class="text-neutral-400">by {{ h.changed_by }}</span>
                    </li>
                  </ul>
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
        description="按主域名归并管理同站点及其子域资产、去重漏洞库与历史评估任务，支持二次评估自动继承历史基线"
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
        <StatCard label="沉淀 URL 资产" :value="totalStats.assets" hint="跨任务按目标隔离复用" />
        <StatCard label="未修复漏洞（Open）" :value="totalStats.openFindings" hint="按指纹去重汇总" />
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
          description="创建并运行评估任务后，系统将自动按主域名沉淀资产、去重漏洞与历史结论。"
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
