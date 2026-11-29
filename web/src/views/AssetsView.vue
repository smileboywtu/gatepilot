<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { VueFlow, type Edge, type Node } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import { CheckCircle2, List, Network, Play, RefreshCw, Search, Upload } from 'lucide-vue-next'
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

const viewMode = ref<'graph' | 'list'>('graph')
const loading = ref(false)
const importOpen = ref(false)
const keyword = ref('')
const kindFilter = ref('all')
const companyFilter = ref('all')
const domainFilter = ref('all')
const feedbackMsg = ref('')

const nodes = ref<AssetNode[]>([])
const edges = ref<AssetEdge[]>([])
const selectedNodeId = ref<string | null>(null)

const ASSET_KIND_META: Record<
  string,
  {
    label: string
    border: string
    bg: string
    badge: 'purple' | 'cyan' | 'emerald' | 'amber' | 'coral' | 'slate'
    rank: number
  }
> = {
  company: {
    label: '公司',
    border: '#A855F7',
    bg: 'rgba(168, 85, 247, 0.16)',
    badge: 'purple',
    rank: 0,
  },
  domain: {
    label: '域名',
    border: '#06B6D4',
    bg: 'rgba(6, 182, 212, 0.14)',
    badge: 'cyan',
    rank: 1,
  },
  url: {
    label: 'URL',
    border: '#10B981',
    bg: 'rgba(16, 185, 129, 0.14)',
    badge: 'emerald',
    rank: 2,
  },
  entry_point: {
    label: 'URL / 入口',
    border: '#10B981',
    bg: 'rgba(16, 185, 129, 0.14)',
    badge: 'emerald',
    rank: 2,
  },
  endpoint: {
    label: 'URL / 接口',
    border: '#F59E0B',
    bg: 'rgba(245, 158, 11, 0.14)',
    badge: 'amber',
    rank: 2,
  },
  defense_control: {
    label: '防护组件',
    border: '#34D399',
    bg: 'rgba(52, 211, 153, 0.12)',
    badge: 'emerald',
    rank: 3,
  },
  auth_method: {
    label: '验证方式',
    border: '#F59E0B',
    bg: 'rgba(245, 158, 11, 0.12)',
    badge: 'amber',
    rank: 3,
  },
}

function getNodeCompany(n: AssetNode): string {
  if (n.kind === 'company') return n.label
  const meta = n.metadata || {}
  return n.company || String(meta.company || '') || ''
}

function getNodeDomain(n: AssetNode): string {
  if (n.kind === 'domain') return n.label
  const meta = n.metadata || {}
  if (n.domain) return n.domain
  if (meta.domain) return String(meta.domain)
  if (n.url) {
    try {
      return new URL(/^https?:\/\//i.test(n.url) ? n.url : `https://${n.url}`).host
    } catch {
      return ''
    }
  }
  return ''
}

function isNodeTested(n: AssetNode): boolean {
  if (typeof n.tested === 'boolean') return n.tested
  const meta = n.metadata || {}
  return Boolean(meta.tested)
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

const availableCompanies = computed(() => {
  const set = new Set<string>()
  for (const n of nodes.value) {
    const c = getNodeCompany(n)
    if (c) set.add(c)
  }
  return Array.from(set).sort()
})

const availableDomains = computed(() => {
  const set = new Set<string>()
  for (const n of nodes.value) {
    if (companyFilter.value !== 'all') {
      const c = getNodeCompany(n)
      if (c && c !== companyFilter.value) continue
    }
    const d = getNodeDomain(n)
    if (d) set.add(d)
  }
  return Array.from(set).sort()
})

const filteredNodes = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return nodes.value.filter((n) => {
    if (kindFilter.value !== 'all') {
      if (kindFilter.value === 'url') {
        if (!['url', 'entry_point', 'endpoint'].includes(n.kind)) return false
      } else if (n.kind !== kindFilter.value) {
        return false
      }
    }
    if (companyFilter.value !== 'all') {
      const c = getNodeCompany(n)
      if (c !== companyFilter.value) return false
    }
    if (domainFilter.value !== 'all') {
      const d = getNodeDomain(n)
      if (n.kind !== 'company' && d !== domainFilter.value) return false
    }
    if (!kw) return true
    return (
      n.label.toLowerCase().includes(kw) ||
      getNodeCompany(n).toLowerCase().includes(kw) ||
      getNodeDomain(n).toLowerCase().includes(kw) ||
      (n.url || '').toLowerCase().includes(kw) ||
      (n.auth_method || '').toLowerCase().includes(kw) ||
      (n.defense_type || '').toLowerCase().includes(kw)
    )
  })
})

const flowNodes = computed<Node[]>(() => {
  const rankCounters: Record<number, number> = {}
  return filteredNodes.value.map((node) => {
    const meta = ASSET_KIND_META[node.kind] ?? {
      label: node.kind || '资产',
      border: '#475569',
      bg: 'rgba(30, 41, 59, 0.7)',
      badge: 'slate' as const,
      rank: 2,
    }
    const idx = rankCounters[meta.rank] ?? 0
    rankCounters[meta.rank] = idx + 1

    // 强制 3~4 列分层排版（公司 -> 域名 -> URL -> 防护组件）
    const position = {
      x: meta.rank * 300 + 36,
      y: idx * 102 + 36,
    }

    const isSelected = selectedNodeId.value === node.id
    const tested = isNodeTested(node)
    const isUrlNode = ['url', 'entry_point', 'endpoint'].includes(node.kind)
    const borderColor = isUrlNode && tested ? '#10B981' : isUrlNode && !tested ? '#F59E0B' : meta.border
    const bgColor = isUrlNode && tested ? 'rgba(16, 185, 129, 0.18)' : isUrlNode && !tested ? 'rgba(245, 158, 11, 0.13)' : meta.bg

    return {
      id: node.id,
      position,
      data: {
        label: `[${meta.label}${isUrlNode && tested ? ' · 已测' : ''}] ${node.label}`,
      },
      style: {
        background: bgColor,
        border: `${isSelected || (isUrlNode && tested) ? '2px' : '1px'} solid ${borderColor}`,
        borderRadius: '12px',
        color: '#F1F5F9',
        fontSize: '12px',
        padding: '10px 14px',
        width: '245px',
        boxShadow: isSelected
          ? `0 0 0 3px ${borderColor}55`
          : isUrlNode && tested
            ? '0 0 18px rgba(16, 185, 129, 0.2)'
            : '0 8px 20px rgba(2,6,23,0.6)',
      },
    }
  })
})

const visibleNodeIds = computed(() => new Set(filteredNodes.value.map((n) => n.id)))

const flowEdges = computed<Edge[]>(() =>
  edges.value
    .filter((e) => visibleNodeIds.value.has(e.source) && visibleNodeIds.value.has(e.target))
    .map((e) => ({
      id: e.id,
      source: e.source,
      target: e.target,
      label: e.label || (e.relation === 'owns' ? '归属' : e.relation === 'exposes' ? '暴露' : e.relation || ''),
      style: { stroke: '#475569', strokeWidth: 1.5 },
    })),
)

const selectedNode = computed(() => nodes.value.find((n) => n.id === selectedNodeId.value) ?? null)

const isSelectedUrlNode = computed(() => {
  const n = selectedNode.value
  if (!n) return false
  return ['url', 'entry_point', 'endpoint'].includes(n.kind) || Boolean(n.url)
})

function handleLaunchFromSelected() {
  const n = selectedNode.value
  if (!n) return
  const targetUrl = n.url || n.label
  if (!targetUrl) return
  emit('launchTaskFromUrl', {
    url: targetUrl,
    company: getNodeCompany(n) || undefined,
  })
}

const summaryCounts = computed(() => ({
  company: nodes.value.filter((n) => n.kind === 'company').length,
  domain: nodes.value.filter((n) => n.kind === 'domain').length,
  url: nodes.value.filter((n) => ['url', 'entry_point', 'endpoint'].includes(n.kind)).length,
  defense_control: nodes.value.filter((n) => n.kind === 'defense_control').length,
}))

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
  <div class="space-y-5">
    <!-- 顶部栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">全局注册资产图</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          以「公司 → 域名 → URL（端点）→ 防护组件」三层结构汇总 AI 发现与手动导入的注册资产覆盖全景
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <div class="inline-flex rounded-lg border border-[#1E293B] bg-[#020617] p-1">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-md px-3 py-1 text-xs font-medium cursor-pointer"
            :class="viewMode === 'graph' ? 'bg-[#1E293B] text-cyan-300' : 'text-slate-400 hover:text-slate-200'"
            @click="viewMode = 'graph'"
          >
            <Network class="h-3.5 w-3.5" />
            <span>三层图谱</span>
          </button>
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-md px-3 py-1 text-xs font-medium cursor-pointer"
            :class="viewMode === 'list' ? 'bg-[#1E293B] text-cyan-300' : 'text-slate-400 hover:text-slate-200'"
            @click="viewMode = 'list'"
          >
            <List class="h-3.5 w-3.5" />
            <span>三列清单</span>
          </button>
        </div>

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

    <div
      v-if="feedbackMsg"
      class="rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-2.5 text-xs text-emerald-300"
    >
      {{ feedbackMsg }}
    </div>

    <!-- 分类统计 + 公司/域名筛选 + 搜索 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          v-for="item in [
            { id: 'all', label: `全部 (${nodes.length})` },
            { id: 'company', label: `公司 (${summaryCounts.company})` },
            { id: 'domain', label: `域名 (${summaryCounts.domain})` },
            { id: 'url', label: `URL / 端点 (${summaryCounts.url})` },
            { id: 'defense_control', label: `防护组件 (${summaryCounts.defense_control})` },
          ]"
          :key="item.id"
          type="button"
          class="rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
          :class="
            kindFilter === item.id
              ? 'border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
              : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:text-slate-200'
          "
          @click="kindFilter = item.id"
        >
          {{ item.label }}
        </button>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <select
          v-model="companyFilter"
          class="rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1.5 text-xs text-slate-200 focus:border-purple-500/60 focus:outline-none"
        >
          <option value="all">全部公司</option>
          <option v-for="c in availableCompanies" :key="c" :value="c">{{ c }}</option>
        </select>

        <select
          v-model="domainFilter"
          class="rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1.5 text-xs text-slate-200 focus:border-cyan-500/60 focus:outline-none"
        >
          <option value="all">全部域名</option>
          <option v-for="d in availableDomains" :key="d" :value="d">{{ d }}</option>
        </select>

        <div class="relative w-56">
          <Search class="pointer-events-none absolute top-2.5 left-3 h-3.5 w-3.5 text-slate-500" />
          <Input v-model="keyword" placeholder="搜索公司、域名或 URL..." class="pl-8" />
        </div>
      </div>
    </div>

    <!-- 图谱视图 -->
    <div v-if="viewMode === 'graph'" class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <div class="relative h-[560px] overflow-hidden rounded-xl border border-[#1E293B] bg-[#020617] lg:col-span-9">
        <!-- 图例提示条 -->
        <div class="absolute top-3 left-3 z-10 flex flex-wrap items-center gap-2 rounded-lg border border-[#1E293B] bg-[#0F172A]/90 px-3 py-1.5 text-[11px]">
          <span class="flex items-center gap-1.5 text-purple-300"><span class="h-2 w-2 rounded-full bg-purple-400" />公司</span>
          <span class="text-slate-600">→</span>
          <span class="flex items-center gap-1.5 text-cyan-300"><span class="h-2 w-2 rounded-full bg-cyan-400" />域名</span>
          <span class="text-slate-600">→</span>
          <span class="flex items-center gap-1.5 text-emerald-300"><span class="h-2 w-2 rounded-full bg-emerald-400" />URL (已测)</span>
          <span class="flex items-center gap-1.5 text-amber-300"><span class="h-2 w-2 rounded-full bg-amber-400" />URL (待测)</span>
        </div>

        <div v-if="!filteredNodes.length" class="flex h-full flex-col items-center justify-center p-8 text-center">
          <Network class="mb-3 h-10 w-10 text-slate-600" />
          <div class="text-sm font-medium text-slate-300">暂无注册资产节点</div>
          <p class="mt-1 max-w-sm text-xs text-slate-500">
            运行自主探索任务或点击右上角「导入 HAR / cURL」即可自动构建「公司 → 域名 → URL」三层资产覆盖图。
          </p>
        </div>
        <VueFlow
          v-else
          :nodes="flowNodes"
          :edges="flowEdges"
          :fit-view-on-init="true"
          :min-zoom="0.3"
          :max-zoom="1.8"
          @node-click="(p) => (selectedNodeId = p.node.id)"
        >
          <Background pattern-color="#1E293B" :gap="22" />
          <Controls position="bottom-left" />
        </VueFlow>
      </div>

      <Card class="h-[560px] overflow-y-auto lg:col-span-3">
        <h3 class="border-b border-[#1E293B] pb-3 text-xs font-semibold text-slate-200">资产节点属性</h3>
        <div v-if="!selectedNode" class="py-12 text-center text-xs text-slate-500">
          点击左侧画布节点查看所属公司、域名、接口路径及测试覆盖状态。
        </div>
        <div v-else class="mt-3 space-y-3 text-xs">
          <div class="flex flex-wrap items-center gap-1.5">
            <Badge :variant="ASSET_KIND_META[selectedNode.kind]?.badge ?? 'slate'">
              {{ ASSET_KIND_META[selectedNode.kind]?.label ?? selectedNode.kind }}
            </Badge>
            <Badge v-if="isNodeTested(selectedNode)" variant="emerald">
              <CheckCircle2 class="h-3 w-3" />
              <span>已测覆盖</span>
            </Badge>
          </div>
          <div class="text-sm font-semibold text-slate-100">{{ selectedNode.label }}</div>

          <Button
            v-if="isSelectedUrlNode"
            variant="primary"
            size="sm"
            class="w-full justify-center"
            @click="handleLaunchFromSelected"
          >
            <Play class="h-3.5 w-3.5" />
            <span>对此入口发起评估</span>
          </Button>

          <div v-if="getNodeCompany(selectedNode)" class="space-y-1">
            <div class="text-[11px] text-slate-500">所属公司</div>
            <div class="text-purple-300">{{ getNodeCompany(selectedNode) }}</div>
          </div>
          <div v-if="getNodeDomain(selectedNode)" class="space-y-1">
            <div class="text-[11px] text-slate-500">所属域名</div>
            <div class="font-mono-code text-cyan-300">{{ getNodeDomain(selectedNode) }}</div>
          </div>
          <div v-if="selectedNode.url" class="space-y-1">
            <div class="text-[11px] text-slate-500">URL / 接口地址</div>
            <div class="break-all rounded-lg bg-[#020617] p-2 font-mono-code text-[11px] text-emerald-300">
              {{ selectedNode.method ? `${selectedNode.method} ` : '' }}{{ selectedNode.url }}
            </div>
          </div>
          <div v-if="selectedNode.auth_method" class="space-y-1">
            <div class="text-[11px] text-slate-500">验证方式</div>
            <div class="text-slate-200">{{ selectedNode.auth_method }}</div>
          </div>
          <div v-if="selectedNode.defense_type" class="space-y-1">
            <div class="text-[11px] text-slate-500">防护机制</div>
            <div class="text-emerald-300">{{ selectedNode.defense_type }}</div>
          </div>
          <div v-if="selectedNode.metadata && Object.keys(selectedNode.metadata).length" class="space-y-1">
            <div class="text-[11px] text-slate-500">元数据</div>
            <pre class="overflow-auto rounded-lg bg-[#020617] p-2 font-mono-code text-[11px] text-slate-300">{{
              JSON.stringify(selectedNode.metadata, null, 2)
            }}</pre>
          </div>
        </div>
      </Card>
    </div>

    <!-- 列表视图：按 公司 / 域名 / URL 三列清晰展示 -->
    <div v-else>
      <Card v-if="!filteredNodes.length" class="py-14 text-center text-xs text-slate-500">
        暂无匹配的注册资产记录。
      </Card>
      <Table v-else>
        <thead class="bg-[#0F172A] text-xs text-slate-400">
          <tr class="border-b border-[#1E293B]">
            <th class="px-4 py-3 font-medium">公司</th>
            <th class="px-4 py-3 font-medium">域名</th>
            <th class="px-4 py-3 font-medium">URL / 节点</th>
            <th class="px-4 py-3 font-medium">层级与状态</th>
            <th class="px-4 py-3 font-medium">验证方式 / 防护组件</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-[#1E293B] bg-[#020617]/70 text-xs">
          <tr v-for="node in filteredNodes" :key="node.id" class="hover:bg-[#0F172A]/70">
            <td class="px-4 py-3">
              <Badge v-if="getNodeCompany(node)" variant="purple" class="text-[10px]">
                {{ getNodeCompany(node) }}
              </Badge>
              <span v-else class="text-slate-500">—</span>
            </td>
            <td class="px-4 py-3 font-mono-code text-cyan-300">
              {{ getNodeDomain(node) || '—' }}
            </td>
            <td class="max-w-md truncate px-4 py-3 font-mono-code text-slate-200">
              <span v-if="node.method" class="mr-1.5 rounded bg-cyan-500/15 px-1.5 py-0.5 text-[10px] text-cyan-300">
                {{ node.method }}
              </span>
              <span>{{ node.url || node.label }}</span>
            </td>
            <td class="px-4 py-3">
              <div class="flex flex-wrap items-center gap-1.5">
                <Badge :variant="ASSET_KIND_META[node.kind]?.badge ?? 'slate'" class="text-[10px]">
                  {{ ASSET_KIND_META[node.kind]?.label ?? node.kind }}
                </Badge>
                <Badge v-if="isNodeTested(node)" variant="emerald" class="text-[10px]">已测</Badge>
              </div>
            </td>
            <td class="px-4 py-3 text-slate-300">
              {{ [node.auth_method, node.defense_type].filter(Boolean).join(' · ') || '—' }}
            </td>
          </tr>
        </tbody>
      </Table>
    </div>

    <ImportAssetsModal
      :open="importOpen"
      @close="importOpen = false"
      @imported="onImported"
    />
  </div>
</template>
