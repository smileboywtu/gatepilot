<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  ArrowRight,
  Building2,
  Check,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Clock,
  Copy,
  Globe,
  Link2,
  Play,
  RefreshCw,
  Search,
  Shield,
  Upload,
  X,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Table from '@/components/ui/Table.vue'
import ImportAssetsModal from '@/components/ImportAssetsModal.vue'
import { getAssetGraph } from '@/api/client'
import type { AssetEdge, AssetNode, ImportAssetResult } from '@/api/types'

const emit = defineEmits<{
  launchTaskFromUrl: [payload: { url: string; company?: string }]
}>()

type DrillLevel = 'company' | 'domain' | 'url'

interface UrlRow {
  id: string
  url: string
  label: string
  method: string
  domain: string
  company: string
  entryType: string
  authMethod: string
  defenses: string[]
  tested: boolean
}

interface DomainRow {
  id: string
  domain: string
  company: string
  urlCount: number
  testedCount: number
  untestedCount: number
  coveragePercent: number
}

interface CompanyRow {
  id: string
  company: string
  domainCount: number
  urlCount: number
  testedCount: number
  coveragePercent: number
}

const activeLevel = ref<DrillLevel>('company')
const selectedCompany = ref<string | null>(null)
const selectedDomain = ref<string | null>(null)
const keyword = ref('')
const loading = ref(false)
const importOpen = ref(false)
const feedbackMsg = ref('')

const nodes = ref<AssetNode[]>([])
const edges = ref<AssetEdge[]>([])

const URL_KINDS = new Set(['url', 'entry_point', 'endpoint'])

function isUrlKind(kind: string): boolean {
  return URL_KINDS.has(kind)
}

function parseHostFromUrl(raw: string): string {
  if (!raw) return ''
  try {
    return new URL(/^https?:\/\//i.test(raw) ? raw : `https://${raw}`).host
  } catch {
    return ''
  }
}

function getNodeCompany(n: AssetNode): string {
  if (n.kind === 'company') return n.label.trim()
  const meta = n.metadata || {}
  return (n.company || String(meta.company || '')).trim()
}

function getNodeDomain(n: AssetNode): string {
  if (n.kind === 'domain') return n.label.trim()
  const meta = n.metadata || {}
  const direct = (n.domain || String(meta.domain || meta.host || '')).trim()
  if (direct) return direct
  if (n.url) return parseHostFromUrl(n.url)
  if (isUrlKind(n.kind) && n.label) return parseHostFromUrl(n.label)
  return ''
}

function isNodeTested(n: AssetNode): boolean {
  if (typeof n.tested === 'boolean') return n.tested
  const meta = n.metadata || {}
  return Boolean(meta.tested)
}

function methodBadgeVariant(method: string): 'cyan' | 'amber' | 'purple' | 'coral' | 'slate' {
  switch (method.toUpperCase()) {
    case 'GET':
      return 'cyan'
    case 'POST':
      return 'amber'
    case 'PUT':
    case 'PATCH':
      return 'purple'
    case 'DELETE':
      return 'coral'
    default:
      return 'slate'
  }
}

async function loadAssets() {
  loading.value = true
  try {
    const res = await getAssetGraph()
    nodes.value = res.nodes
    edges.value = res.edges
  } finally {
    loading.value = false
  }
}

// 从全局资产图派生三层结构（公司 -> 域名 -> URL / 端点）
const derivedAssets = computed(() => {
  const nodeById = new Map<string, AssetNode>()
  for (const n of nodes.value) {
    nodeById.set(n.id, n)
  }

  // 边关系索引：owns (company->domain), exposes (domain->url), protected_by (url->defense_control)
  const domainIdToCompany = new Map<string, string>()
  const domainKeyToCompany = new Map<string, string>()
  const urlIdToDomain = new Map<string, string>()
  const urlIdToDefenses = new Map<string, Set<string>>()
  const urlIdToAuths = new Map<string, Set<string>>()

  const addDefense = (urlId: string, label: string) => {
    const clean = label.trim()
    if (!clean) return
    let set = urlIdToDefenses.get(urlId)
    if (!set) {
      set = new Set<string>()
      urlIdToDefenses.set(urlId, set)
    }
    set.add(clean)
  }

  const addAuth = (urlId: string, label: string) => {
    const clean = label.trim()
    if (!clean) return
    let set = urlIdToAuths.get(urlId)
    if (!set) {
      set = new Set<string>()
      urlIdToAuths.set(urlId, set)
    }
    set.add(clean)
  }

  for (const e of edges.value) {
    const src = nodeById.get(e.source)
    const tgt = nodeById.get(e.target)
    if (!src || !tgt) continue

    const rel = (e.relation || e.label || '').toLowerCase()
    if (rel === 'owns' || (src.kind === 'company' && tgt.kind === 'domain')) {
      const compName = getNodeCompany(src)
      if (compName) {
        domainIdToCompany.set(tgt.id, compName)
        const dKey = getNodeDomain(tgt).toLowerCase()
        if (dKey) domainKeyToCompany.set(dKey, compName)
      }
    } else if (rel === 'exposes' || (src.kind === 'domain' && isUrlKind(tgt.kind))) {
      const domName = getNodeDomain(src)
      if (domName) urlIdToDomain.set(tgt.id, domName)
    } else if (rel === 'protected_by' || tgt.kind === 'defense_control' || src.kind === 'defense_control') {
      if (isUrlKind(src.kind) && tgt.kind === 'defense_control') {
        addDefense(src.id, tgt.defense_type || tgt.label)
      } else if (src.kind === 'defense_control' && isUrlKind(tgt.kind)) {
        addDefense(tgt.id, src.defense_type || src.label)
      }
    } else if (tgt.kind === 'auth_method' && isUrlKind(src.kind)) {
      addAuth(src.id, tgt.auth_method || tgt.label)
    } else if (src.kind === 'auth_method' && isUrlKind(tgt.kind)) {
      addAuth(tgt.id, src.auth_method || src.label)
    }
  }

  // 补充 domain 节点自身的 company 字段
  for (const n of nodes.value) {
    if (n.kind === 'domain') {
      const dKey = getNodeDomain(n).toLowerCase()
      const comp = domainIdToCompany.get(n.id) || getNodeCompany(n)
      if (dKey && comp && !domainKeyToCompany.has(dKey)) {
        domainKeyToCompany.set(dKey, comp)
      }
    }
  }

  // 1. 构建 URL 列表
  const urls: UrlRow[] = []
  for (const n of nodes.value) {
    if (!isUrlKind(n.kind)) continue
    const meta = n.metadata || {}
    const domain = urlIdToDomain.get(n.id) || getNodeDomain(n)
    const domainKey = domain.toLowerCase()
    const company = getNodeCompany(n) || (domainKey ? domainKeyToCompany.get(domainKey) || '' : '')
    const method = (n.method || String(meta.method || '')).trim().toUpperCase()
    const entryType =
      (n.entry_type || String(meta.entry_type || '')).trim() ||
      (n.kind === 'entry_point' ? '注册入口' : n.kind === 'endpoint' ? 'API 端点' : '')

    const authSet = new Set<string>(urlIdToAuths.get(n.id) ?? [])
    const directAuth = (n.auth_method || String(meta.auth_method || '')).trim()
    if (directAuth) authSet.add(directAuth)

    const defenseSet = new Set<string>(urlIdToDefenses.get(n.id) ?? [])
    const directDefense = (n.defense_type || String(meta.control_type || meta.defense_type || '')).trim()
    if (directDefense) defenseSet.add(directDefense)

    urls.push({
      id: n.id,
      url: (n.url || n.label || '').trim(),
      label: n.label,
      method,
      domain,
      company,
      entryType,
      authMethod: Array.from(authSet).join(' / '),
      defenses: Array.from(defenseSet),
      tested: isNodeTested(n),
    })
  }

  // 2. 构建 Domain 列表（显式 domain 节点 + URL 隐式归属域名）
  const domainMap = new Map<
    string,
    { id: string; domain: string; company: string; urlCount: number; testedCount: number }
  >()

  for (const n of nodes.value) {
    if (n.kind !== 'domain') continue
    const domain = getNodeDomain(n)
    if (!domain) continue
    const key = domain.toLowerCase()
    const comp = domainIdToCompany.get(n.id) || getNodeCompany(n) || domainKeyToCompany.get(key) || ''
    if (!domainMap.has(key)) {
      domainMap.set(key, { id: n.id, domain, company: comp, urlCount: 0, testedCount: 0 })
    } else if (comp && !domainMap.get(key)!.company) {
      domainMap.get(key)!.company = comp
    }
  }

  for (const u of urls) {
    if (!u.domain) continue
    const key = u.domain.toLowerCase()
    let entry = domainMap.get(key)
    if (!entry) {
      entry = {
        id: `domain:${key}`,
        domain: u.domain,
        company: u.company,
        urlCount: 0,
        testedCount: 0,
      }
      domainMap.set(key, entry)
    } else if (u.company && !entry.company) {
      entry.company = u.company
    }
    entry.urlCount += 1
    if (u.tested) entry.testedCount += 1
  }

  const domains: DomainRow[] = Array.from(domainMap.values())
    .map((d) => ({
      id: d.id,
      domain: d.domain,
      company: d.company,
      urlCount: d.urlCount,
      testedCount: d.testedCount,
      untestedCount: Math.max(0, d.urlCount - d.testedCount),
      coveragePercent: d.urlCount > 0 ? Math.round((d.testedCount / d.urlCount) * 100) : 0,
    }))
    .sort((a, b) => b.urlCount - a.urlCount || a.domain.localeCompare(b.domain))

  // 3. 构建 Company 列表（显式 company 节点 + 域名/URL 归属公司）
  const companyMap = new Map<
    string,
    { id: string; company: string; domainKeys: Set<string>; urlCount: number; testedCount: number }
  >()

  const ensureCompany = (name: string, id?: string) => {
    const clean = name.trim()
    if (!clean) return null
    const key = clean.toLowerCase()
    let entry = companyMap.get(key)
    if (!entry) {
      entry = {
        id: id || `company:${key}`,
        company: clean,
        domainKeys: new Set<string>(),
        urlCount: 0,
        testedCount: 0,
      }
      companyMap.set(key, entry)
    }
    return entry
  }

  for (const n of nodes.value) {
    if (n.kind === 'company') {
      ensureCompany(n.label, n.id)
    }
  }

  for (const d of domains) {
    if (!d.company) continue
    const entry = ensureCompany(d.company)
    if (entry) {
      entry.domainKeys.add(d.domain.toLowerCase())
    }
  }

  for (const u of urls) {
    if (!u.company) continue
    const entry = ensureCompany(u.company)
    if (entry) {
      if (u.domain) entry.domainKeys.add(u.domain.toLowerCase())
      entry.urlCount += 1
      if (u.tested) entry.testedCount += 1
    }
  }

  const companies: CompanyRow[] = Array.from(companyMap.values())
    .map((c) => ({
      id: c.id,
      company: c.company,
      domainCount: c.domainKeys.size,
      urlCount: c.urlCount,
      testedCount: c.testedCount,
      coveragePercent: c.urlCount > 0 ? Math.round((c.testedCount / c.urlCount) * 100) : 0,
    }))
    .sort((a, b) => b.urlCount - a.urlCount || b.domainCount - a.domainCount || a.company.localeCompare(b.company))

  return { companies, domains, urls }
})

// 经搜索与下钻筛选后的三层数据
const filteredCompanies = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return derivedAssets.value.companies.filter((c) => {
    if (!kw) return true
    return c.company.toLowerCase().includes(kw)
  })
})

const filteredDomains = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return derivedAssets.value.domains.filter((d) => {
    if (selectedCompany.value && d.company.toLowerCase() !== selectedCompany.value.toLowerCase()) {
      return false
    }
    if (!kw) return true
    return d.domain.toLowerCase().includes(kw) || d.company.toLowerCase().includes(kw)
  })
})

const filteredUrls = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return derivedAssets.value.urls.filter((u) => {
    if (selectedCompany.value && u.company.toLowerCase() !== selectedCompany.value.toLowerCase()) {
      return false
    }
    if (selectedDomain.value && u.domain.toLowerCase() !== selectedDomain.value.toLowerCase()) {
      return false
    }
    if (!kw) return true
    return (
      u.url.toLowerCase().includes(kw) ||
      u.domain.toLowerCase().includes(kw) ||
      u.company.toLowerCase().includes(kw) ||
      u.method.toLowerCase().includes(kw) ||
      u.entryType.toLowerCase().includes(kw) ||
      u.authMethod.toLowerCase().includes(kw) ||
      u.defenses.some((d) => d.toLowerCase().includes(kw))
    )
  })
})

const hasBreadcrumbFilter = computed(() => Boolean(selectedCompany.value || selectedDomain.value))

// URL 层分页与右侧详情抽屉（保证所有资产行统一定高，完整内容在右侧抽屉展开）
const urlPage = ref(1)
const urlPageSize = ref(25)
const selectedUrlRow = ref<UrlRow | null>(null)
const copiedUrl = ref(false)

const urlTotalPages = computed(() =>
  Math.max(1, Math.ceil(filteredUrls.value.length / urlPageSize.value)),
)

const paginatedUrls = computed(() => {
  const page = Math.min(urlPage.value, urlTotalPages.value)
  const start = (page - 1) * urlPageSize.value
  return filteredUrls.value.slice(start, start + urlPageSize.value)
})

const selectedUrlIndex = computed(() => {
  if (!selectedUrlRow.value) return -1
  return filteredUrls.value.findIndex((u) => u.id === selectedUrlRow.value?.id)
})

function openUrlDetail(row: UrlRow) {
  selectedUrlRow.value = row
  copiedUrl.value = false
}

function stepUrlDetail(delta: -1 | 1) {
  const idx = selectedUrlIndex.value
  if (idx < 0) return
  const next = filteredUrls.value[idx + delta]
  if (next) {
    selectedUrlRow.value = next
    copiedUrl.value = false
  }
}

async function copySelectedUrl() {
  if (!selectedUrlRow.value?.url) return
  try {
    await navigator.clipboard.writeText(selectedUrlRow.value.url)
    copiedUrl.value = true
    window.setTimeout(() => {
      copiedUrl.value = false
    }, 1500)
  } catch {
    // 忽略剪贴板异常
  }
}

watch([keyword, selectedCompany, selectedDomain, urlPageSize], () => {
  urlPage.value = 1
})

// 顶部三层切换标签实时计数
const levelTabs = computed<Array<{ id: DrillLevel; label: string; count: number; icon: typeof Building2 }>>(() => [
  {
    id: 'company',
    label: '公司',
    count: filteredCompanies.value.length,
    icon: Building2,
  },
  {
    id: 'domain',
    label: '域名',
    count: filteredDomains.value.length,
    icon: Globe,
  },
  {
    id: 'url',
    label: 'URL / 端点',
    count: filteredUrls.value.length,
    icon: Link2,
  },
])

function drillToCompanyDomains(company: string) {
  selectedCompany.value = company
  selectedDomain.value = null
  activeLevel.value = 'domain'
}

function drillToDomainUrls(domain: string, company?: string) {
  selectedDomain.value = domain
  if (company) {
    selectedCompany.value = company
  }
  activeLevel.value = 'url'
}

function clearAllFilters(jumpToCompany = false) {
  selectedCompany.value = null
  selectedDomain.value = null
  if (jumpToCompany) {
    activeLevel.value = 'company'
  }
}

function backToCompanyBreadcrumb() {
  selectedDomain.value = null
  activeLevel.value = 'domain'
}

function handleLaunchTask(row: UrlRow) {
  if (!row.url) return
  emit('launchTaskFromUrl', {
    url: row.url,
    company: row.company || undefined,
  })
}

function onImported(result: ImportAssetResult) {
  feedbackMsg.value =
    result.message ||
    `导入成功，已新增 ${result.imported_count ?? result.endpoints_added ?? 1} 项注册资产线索`
  loadAssets()
}

onMounted(() => {
  loadAssets()
})
</script>

<template>
  <div class="space-y-4">
    <!-- 紧凑顶部标题栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">全局资产库</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          按「公司 → 域名 → URL / 端点」三层下钻检索与管理跨任务沉淀资产，单任务资产拓扑请前往任务工作台「探索链路」查看
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" :disabled="loading" @click="loadAssets">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="importOpen = true">
          <Upload class="h-4 w-4" />
          <span>导入 HAR / cURL</span>
        </Button>
      </div>
    </div>

    <!-- 导入反馈横幅 -->
    <div
      v-if="feedbackMsg"
      class="flex items-center justify-between gap-2 rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-2 text-xs text-emerald-300"
    >
      <span>{{ feedbackMsg }}</span>
      <button
        type="button"
        class="text-emerald-300/70 transition-colors hover:text-emerald-200 cursor-pointer"
        @click="feedbackMsg = ''"
      >
        <X class="h-3.5 w-3.5" />
      </button>
    </div>

    <!-- 三层分段页签 + 全局搜索栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#1E293B] bg-[#0F172A]/85 px-3 py-2">
      <div class="inline-flex flex-wrap items-center gap-1 rounded-lg border border-[#1E293B] bg-[#020617] p-1">
        <button
          v-for="tab in levelTabs"
          :key="tab.id"
          type="button"
          class="inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
          :class="
            activeLevel === tab.id
              ? 'bg-[#1E293B] text-cyan-300 shadow-sm'
              : 'text-slate-400 hover:text-slate-200'
          "
          @click="activeLevel = tab.id"
        >
          <component :is="tab.icon" class="h-3.5 w-3.5" />
          <span>{{ tab.label }}</span>
          <span
            class="rounded-full px-1.5 py-0.5 font-mono-code text-[10px] tabular-nums"
            :class="
              activeLevel === tab.id
                ? 'bg-cyan-500/20 text-cyan-200'
                : 'bg-[#0F172A] text-slate-400'
            "
          >
            {{ tab.count }}
          </span>
        </button>
      </div>

      <div class="relative w-full sm:w-72">
        <Search class="pointer-events-none absolute top-2.5 left-3 h-3.5 w-3.5 text-slate-500" />
        <Input v-model="keyword" placeholder="搜索公司、域名、URL、验证方式或防护..." class="pl-8 pr-7" />
        <button
          v-if="keyword"
          type="button"
          class="absolute top-2.5 right-2.5 text-slate-500 transition-colors hover:text-slate-300 cursor-pointer"
          title="清除搜索词"
          @click="keyword = ''"
        >
          <X class="h-3.5 w-3.5" />
        </button>
      </div>
    </div>

    <!-- 下钻面包屑筛选栏 -->
    <div
      v-if="hasBreadcrumbFilter"
      class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-cyan-500/30 bg-cyan-500/[0.06] px-3.5 py-2 text-xs"
    >
      <div class="flex flex-wrap items-center gap-1.5">
        <span class="text-[11px] text-slate-400">下钻路径：</span>
        <button
          type="button"
          class="rounded px-1.5 py-0.5 font-medium text-slate-300 transition-colors hover:bg-[#1E293B] hover:text-cyan-300 cursor-pointer"
          @click="clearAllFilters(true)"
        >
          全部公司
        </button>

        <template v-if="selectedCompany">
          <ChevronRight class="h-3.5 w-3.5 text-slate-600" />
          <button
            type="button"
            class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 font-medium transition-colors cursor-pointer"
            :class="
              selectedDomain
                ? 'text-purple-300 hover:bg-[#1E293B] hover:text-purple-200'
                : 'bg-purple-500/15 text-purple-200'
            "
            @click="backToCompanyBreadcrumb"
          >
            <Building2 class="h-3 w-3" />
            <span>{{ selectedCompany }}</span>
          </button>
        </template>

        <template v-if="selectedDomain">
          <ChevronRight class="h-3.5 w-3.5 text-slate-600" />
          <span class="inline-flex items-center gap-1 rounded bg-cyan-500/15 px-1.5 py-0.5 font-mono-code font-medium text-cyan-200">
            <Globe class="h-3 w-3" />
            <span>{{ selectedDomain }}</span>
          </span>
        </template>
      </div>

      <button
        type="button"
        class="inline-flex items-center gap-1 rounded-md border border-[#1E293B] bg-[#020617]/80 px-2 py-1 text-[11px] text-slate-300 transition-colors hover:border-cyan-500/40 hover:text-cyan-300 cursor-pointer"
        @click="clearAllFilters(false)"
      >
        <X class="h-3 w-3" />
        <span>清除筛选</span>
      </button>
    </div>

    <!-- Level 1：公司表 -->
    <div v-if="activeLevel === 'company'">
      <Card v-if="!filteredCompanies.length" class="py-12 text-center">
        <Building2 class="mx-auto mb-2.5 h-9 w-9 text-slate-600" />
        <div class="text-sm font-medium text-slate-300">暂无匹配的公司资产</div>
        <p class="mt-1 text-xs text-slate-500">
          运行评估任务或点击右上角「导入 HAR / cURL」后，将自动按公司聚合旗下域名与暴露端点。
        </p>
      </Card>

      <Table v-else class="w-full table-fixed">
        <thead class="bg-[#0F172A] text-xs text-slate-400">
          <tr class="border-b border-[#1E293B]">
            <th class="w-[34%] px-4 py-2.5 font-medium">公司名称</th>
            <th class="w-[18%] px-4 py-2.5 font-medium">旗下域名</th>
            <th class="w-[14%] px-4 py-2.5 font-medium">暴露 URL</th>
            <th class="w-[22%] px-4 py-2.5 font-medium">测试覆盖率</th>
            <th class="w-[12%] px-4 py-2.5 text-right font-medium">操作</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-[#1E293B] bg-[#020617]/75 text-xs">
          <tr
            v-for="row in filteredCompanies"
            :key="row.id"
            class="h-12 cursor-pointer transition-colors hover:bg-[#0F172A]/85"
            @click="drillToCompanyDomains(row.company)"
          >
            <td class="px-4 py-2.5 align-middle">
              <div class="flex items-center gap-2 font-medium text-slate-100">
                <Building2 class="h-3.5 w-3.5 shrink-0 text-purple-400" />
                <span class="truncate" :title="row.company">{{ row.company }}</span>
              </div>
            </td>
            <td class="px-4 py-2.5">
              <button
                type="button"
                class="inline-flex items-center gap-1 rounded-md border border-cyan-500/35 bg-cyan-500/12 px-2 py-0.5 font-mono-code text-[11px] font-medium text-cyan-300 tabular-nums transition-colors hover:bg-cyan-500/20 cursor-pointer"
                @click.stop="drillToCompanyDomains(row.company)"
              >
                <span>{{ row.domainCount }}</span>
                <span class="text-[10px] text-cyan-400/80">个域名</span>
              </button>
            </td>
            <td class="px-4 py-2.5 font-mono-code text-slate-200 tabular-nums">
              {{ row.urlCount }}
            </td>
            <td class="px-4 py-2.5">
              <div class="flex items-center gap-2.5">
                <div class="h-1.5 w-24 overflow-hidden rounded-full bg-[#1E293B]">
                  <div
                    class="h-full rounded-full transition-all duration-300"
                    :class="row.coveragePercent >= 80 ? 'bg-emerald-400' : row.coveragePercent > 0 ? 'bg-cyan-400' : 'bg-slate-600'"
                    :style="{ width: `${row.coveragePercent}%` }"
                  />
                </div>
                <span class="font-mono-code text-[11px] text-slate-300 tabular-nums">
                  {{ row.testedCount }}/{{ row.urlCount }}
                  <span class="text-slate-500">({{ row.coveragePercent }}%)</span>
                </span>
              </div>
            </td>
            <td class="px-4 py-2.5 text-right">
              <button
                type="button"
                class="inline-flex items-center gap-1 text-xs font-medium text-cyan-400 transition-colors hover:text-cyan-300 cursor-pointer"
                @click.stop="drillToCompanyDomains(row.company)"
              >
                <span>查看域名</span>
                <ArrowRight class="h-3.5 w-3.5" />
              </button>
            </td>
          </tr>
        </tbody>
      </Table>
    </div>

    <!-- Level 2：域名表 -->
    <div v-else-if="activeLevel === 'domain'">
      <Card v-if="!filteredDomains.length" class="py-12 text-center">
        <Globe class="mx-auto mb-2.5 h-9 w-9 text-slate-600" />
        <div class="text-sm font-medium text-slate-300">暂无匹配的域名记录</div>
        <p class="mt-1 text-xs text-slate-500">
          尝试清除下钻筛选条件或导入新的 HAR / cURL 资产线索。
        </p>
      </Card>

      <Table v-else class="w-full table-fixed">
        <thead class="bg-[#0F172A] text-xs text-slate-400">
          <tr class="border-b border-[#1E293B]">
            <th class="w-[34%] px-4 py-2.5 font-medium">域名</th>
            <th class="w-[22%] px-4 py-2.5 font-medium">所属公司</th>
            <th class="w-[12%] px-4 py-2.5 font-medium">暴露 URL</th>
            <th class="w-[20%] px-4 py-2.5 font-medium">已测 / 待测</th>
            <th class="w-[12%] px-4 py-2.5 text-right font-medium">操作</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-[#1E293B] bg-[#020617]/75 text-xs">
          <tr
            v-for="row in filteredDomains"
            :key="row.id"
            class="h-12 cursor-pointer transition-colors hover:bg-[#0F172A]/85"
            @click="drillToDomainUrls(row.domain, row.company || undefined)"
          >
            <td class="px-4 py-2.5 align-middle">
              <div class="flex items-center gap-2 font-mono-code font-medium text-cyan-300">
                <Globe class="h-3.5 w-3.5 shrink-0 text-cyan-400/80" />
                <span class="truncate" :title="row.domain">{{ row.domain }}</span>
              </div>
            </td>
            <td class="px-4 py-2.5 align-middle">
              <button
                v-if="row.company"
                type="button"
                class="max-w-full cursor-pointer"
                title="点击筛选该公司下全部域名"
                @click.stop="drillToCompanyDomains(row.company)"
              >
                <Badge variant="purple" class="max-w-full truncate text-[10px] hover:brightness-110">
                  {{ row.company }}
                </Badge>
              </button>
              <span v-else class="text-slate-500">—</span>
            </td>
            <td class="px-4 py-2.5 font-mono-code text-slate-200 tabular-nums">
              {{ row.urlCount }}
            </td>
            <td class="px-4 py-2.5">
              <div class="flex items-center gap-2 font-mono-code text-[11px] tabular-nums">
                <span class="inline-flex items-center gap-1 text-emerald-300">
                  <CheckCircle2 class="h-3 w-3" />
                  <span>{{ row.testedCount }} 已测</span>
                </span>
                <span class="text-slate-600">/</span>
                <span class="inline-flex items-center gap-1 text-amber-300">
                  <Clock class="h-3 w-3" />
                  <span>{{ row.untestedCount }} 待测</span>
                </span>
              </div>
            </td>
            <td class="px-4 py-2.5 text-right">
              <button
                type="button"
                class="inline-flex items-center gap-1 text-xs font-medium text-cyan-400 transition-colors hover:text-cyan-300 cursor-pointer"
                @click.stop="drillToDomainUrls(row.domain, row.company || undefined)"
              >
                <span>查看 URL</span>
                <ArrowRight class="h-3.5 w-3.5" />
              </button>
            </td>
          </tr>
        </tbody>
      </Table>
    </div>

    <!-- Level 3：URL / 端点表 -->
    <div v-else>
      <Card v-if="!filteredUrls.length" class="py-12 text-center">
        <Link2 class="mx-auto mb-2.5 h-9 w-9 text-slate-600" />
        <div class="text-sm font-medium text-slate-300">暂无匹配的 URL / 端点记录</div>
        <p class="mt-1 text-xs text-slate-500">
          请调整搜索词、清除下钻路径，或通过右上角导入 HAR / cURL 添加注册入口。
        </p>
      </Card>

      <div v-else class="space-y-3">
        <Table class="w-full table-fixed">
          <thead class="bg-[#0F172A] text-xs text-slate-400">
            <tr class="border-b border-[#1E293B]">
              <th class="w-[29%] px-4 py-2.5 font-medium">HTTP 方法 / URL</th>
              <th class="w-[15%] px-4 py-2.5 font-medium">域名</th>
              <th class="w-[11%] px-4 py-2.5 font-medium">公司</th>
              <th class="w-[14%] px-4 py-2.5 font-medium">入口 / 验证</th>
              <th class="w-[13%] px-4 py-2.5 font-medium">防护组件</th>
              <th class="w-[7%] px-4 py-2.5 font-medium">状态</th>
              <th class="w-[11%] px-4 py-2.5 text-right font-medium">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-[#1E293B] bg-[#020617]/75 text-xs">
            <tr
              v-for="row in paginatedUrls"
              :key="row.id"
              class="h-12 cursor-pointer transition-colors hover:bg-[#0F172A]/85"
              :class="selectedUrlRow?.id === row.id ? 'bg-cyan-500/10' : ''"
              @click="openUrlDetail(row)"
            >
              <td class="px-4 py-2 align-middle">
                <div class="flex items-center gap-2 min-w-0">
                  <Badge
                    v-if="row.method"
                    :variant="methodBadgeVariant(row.method)"
                    class="shrink-0 font-mono-code text-[10px]"
                  >
                    {{ row.method }}
                  </Badge>
                  <span class="truncate font-mono-code text-slate-200" :title="row.url">
                    {{ row.url }}
                  </span>
                </div>
              </td>
              <td class="px-4 py-2 align-middle">
                <button
                  v-if="row.domain"
                  type="button"
                  class="block max-w-full truncate font-mono-code text-cyan-300 transition-colors hover:text-cyan-200 hover:underline cursor-pointer"
                  :title="`点击按域名 ${row.domain} 筛选`"
                  @click.stop="drillToDomainUrls(row.domain, row.company || undefined)"
                >
                  {{ row.domain }}
                </button>
                <span v-else class="text-slate-500">—</span>
              </td>
              <td class="px-4 py-2 align-middle">
                <button
                  v-if="row.company"
                  type="button"
                  class="block max-w-full cursor-pointer"
                  :title="`点击按公司 ${row.company} 筛选`"
                  @click.stop="drillToCompanyDomains(row.company)"
                >
                  <Badge variant="purple" class="max-w-full truncate text-[10px] hover:brightness-110">
                    {{ row.company }}
                  </Badge>
                </button>
                <span v-else class="text-slate-500">—</span>
              </td>
              <td class="px-4 py-2 align-middle text-slate-300">
                <div
                  class="truncate text-[11px]"
                  :title="[row.entryType, row.authMethod].filter(Boolean).join(' · ') || '—'"
                >
                  <span v-if="row.entryType" class="text-slate-200">{{ row.entryType }}</span>
                  <span v-if="row.entryType && row.authMethod" class="mx-1 text-slate-600">·</span>
                  <span v-if="row.authMethod" class="text-slate-400">{{ row.authMethod }}</span>
                  <span v-if="!row.entryType && !row.authMethod" class="text-slate-500">—</span>
                </div>
              </td>
              <td class="px-4 py-2 align-middle">
                <div v-if="row.defenses.length" class="flex items-center gap-1 overflow-hidden whitespace-nowrap">
                  <Badge variant="slate" class="max-w-[110px] truncate text-[10px]" :title="row.defenses.join(' / ')">
                    <Shield class="h-2.5 w-2.5 shrink-0 text-emerald-400" />
                    <span class="truncate">{{ row.defenses[0] }}</span>
                  </Badge>
                  <Badge
                    v-if="row.defenses.length > 1"
                    variant="slate"
                    class="shrink-0 font-mono-code text-[10px] text-cyan-300"
                    :title="row.defenses.join(' / ')"
                  >
                    +{{ row.defenses.length - 1 }}
                  </Badge>
                </div>
                <span v-else class="text-slate-500">—</span>
              </td>
              <td class="px-4 py-2 align-middle">
                <Badge v-if="row.tested" variant="emerald" class="whitespace-nowrap text-[10px]">
                  <CheckCircle2 class="h-3 w-3" />
                  <span>已测</span>
                </Badge>
                <Badge v-else variant="amber" class="whitespace-nowrap text-[10px]">
                  <Clock class="h-3 w-3" />
                  <span>待测</span>
                </Badge>
              </td>
              <td class="px-4 py-2 text-right align-middle" @click.stop>
                <Button variant="cyan" size="sm" class="h-7 px-2 text-[11px]" @click="handleLaunchTask(row)">
                  <Play class="h-3 w-3" />
                  <span>评估</span>
                </Button>
              </td>
            </tr>
          </tbody>
        </Table>

        <!-- URL 分页栏 -->
        <div
          v-if="filteredUrls.length > 0"
          class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[#1E293B] bg-[#0F172A]/75 px-4 py-2.5 text-xs text-slate-400"
        >
          <div class="flex items-center gap-3">
            <span>
              共 <strong class="font-mono-code text-slate-200">{{ filteredUrls.length }}</strong> 条端点，
              第 <strong class="font-mono-code text-slate-200">{{ Math.min(urlPage, urlTotalPages) }}</strong> /
              <strong class="font-mono-code text-slate-200">{{ urlTotalPages }}</strong> 页（点击行查看完整防护与详情）
            </span>
            <select
              v-model.number="urlPageSize"
              class="h-7 rounded-lg border border-[#1E293B] bg-[#020617] px-2 font-mono-code text-xs text-slate-300 focus:border-cyan-500/60 focus:outline-none"
            >
              <option :value="25">25 条/页</option>
              <option :value="50">50 条/页</option>
              <option :value="100">100 条/页</option>
            </select>
          </div>
          <div class="flex items-center gap-1.5">
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2 text-xs"
              :disabled="urlPage <= 1"
              @click="urlPage = Math.max(1, urlPage - 1)"
            >
              <ChevronLeft class="h-3.5 w-3.5" />
              <span>上一页</span>
            </Button>
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2 text-xs"
              :disabled="urlPage >= urlTotalPages"
              @click="urlPage = Math.min(urlTotalPages, urlPage + 1)"
            >
              <span>下一页</span>
              <ChevronRight class="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      </div>
    </div>

    <!-- URL 资产右侧详情抽屉 -->
    <div
      v-if="selectedUrlRow"
      class="fixed inset-0 z-50 flex justify-end bg-black/60 backdrop-blur-[2px]"
      @click.self="selectedUrlRow = null"
    >
      <div class="flex h-full w-full max-w-xl flex-col border-l border-[#1E293B] bg-[#020617] shadow-2xl">
        <div class="flex items-start justify-between gap-3 border-b border-[#1E293B] px-5 py-4">
          <div class="min-w-0 space-y-1.5">
            <div class="flex flex-wrap items-center gap-2">
              <Badge v-if="selectedUrlRow.method" :variant="methodBadgeVariant(selectedUrlRow.method)" class="font-mono-code text-[10px]">
                {{ selectedUrlRow.method }}
              </Badge>
              <Badge v-if="selectedUrlRow.tested" variant="emerald" class="text-[10px]">
                <CheckCircle2 class="h-3 w-3" />
                <span>已测</span>
              </Badge>
              <Badge v-else variant="amber" class="text-[10px]">
                <Clock class="h-3 w-3" />
                <span>待测</span>
              </Badge>
              <span v-if="selectedUrlIndex >= 0" class="font-mono-code text-[11px] text-slate-500">
                第 {{ selectedUrlIndex + 1 }} / {{ filteredUrls.length }} 条
              </span>
            </div>
            <h3 class="break-all font-mono-code text-sm font-semibold text-slate-100">
              {{ selectedUrlRow.url }}
            </h3>
          </div>

          <div class="flex shrink-0 items-center gap-1">
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2"
              title="上一条"
              :disabled="selectedUrlIndex <= 0"
              @click="stepUrlDetail(-1)"
            >
              <ChevronLeft class="h-3.5 w-3.5" />
            </Button>
            <Button
              variant="outline"
              size="sm"
              class="h-7 px-2"
              title="下一条"
              :disabled="selectedUrlIndex < 0 || selectedUrlIndex >= filteredUrls.length - 1"
              @click="stepUrlDetail(1)"
            >
              <ChevronRight class="h-3.5 w-3.5" />
            </Button>
            <Button variant="ghost" size="sm" class="h-7 w-7 p-0" title="关闭" @click="selectedUrlRow = null">
              <X class="h-4 w-4" />
            </Button>
          </div>
        </div>

        <div class="flex-1 space-y-4 overflow-y-auto p-5 text-xs">
          <div class="flex flex-wrap items-center gap-2">
            <Button variant="cyan" size="sm" @click="handleLaunchTask(selectedUrlRow)">
              <Play class="h-3.5 w-3.5" />
              <span>对该入口发起评估</span>
            </Button>
            <Button variant="outline" size="sm" @click="copySelectedUrl">
              <Check v-if="copiedUrl" class="h-3.5 w-3.5 text-emerald-400" />
              <Copy v-else class="h-3.5 w-3.5" />
              <span>{{ copiedUrl ? '已复制 URL' : '复制完整 URL' }}</span>
            </Button>
          </div>

          <div class="grid grid-cols-2 gap-3 rounded-xl border border-[#1E293B] bg-[#0F172A]/80 p-3.5">
            <div>
              <div class="text-[11px] text-slate-500">所属域名</div>
              <div class="mt-1 break-all font-mono-code text-cyan-300">{{ selectedUrlRow.domain || '—' }}</div>
            </div>
            <div>
              <div class="text-[11px] text-slate-500">所属公司</div>
              <div class="mt-1 text-slate-200">{{ selectedUrlRow.company || '—' }}</div>
            </div>
            <div>
              <div class="text-[11px] text-slate-500">入口类型</div>
              <div class="mt-1 text-slate-200">{{ selectedUrlRow.entryType || '未标注' }}</div>
            </div>
            <div>
              <div class="text-[11px] text-slate-500">验证方式</div>
              <div class="mt-1 text-slate-200">{{ selectedUrlRow.authMethod || '未标注' }}</div>
            </div>
          </div>

          <div class="space-y-2 rounded-xl border border-[#1E293B] bg-[#0F172A]/80 p-3.5">
            <div class="flex items-center justify-between">
              <span class="font-semibold text-slate-200">识别到的防护组件</span>
              <span class="font-mono-code text-[11px] text-slate-500">{{ selectedUrlRow.defenses.length }} 项</span>
            </div>
            <div v-if="selectedUrlRow.defenses.length" class="flex flex-wrap gap-1.5">
              <Badge v-for="def in selectedUrlRow.defenses" :key="def" variant="slate" class="text-[11px]">
                <Shield class="h-3 w-3 text-emerald-400" />
                <span>{{ def }}</span>
              </Badge>
            </div>
            <p v-else class="text-slate-500">暂未识别到显式防护组件（如滑块验证码、频控、人机验证等）。</p>
          </div>
        </div>
      </div>
    </div>

    <ImportAssetsModal
      :open="importOpen"
      @close="importOpen = false"
      @imported="onImported"
    />
  </div>
</template>
