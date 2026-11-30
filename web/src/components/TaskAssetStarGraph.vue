<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts/core'
import { GraphChart } from 'echarts/charts'
import { TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { List, Maximize2, Minimize2, Network, Orbit, RotateCcw, Search, Sparkles, X } from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import { useTheme } from '@/lib/themes'

echarts.use([GraphChart, TooltipComponent, CanvasRenderer])

const { currentTheme, graphTokens } = useTheme()

export interface StarDomainItem {
  id: string
  domain: string
  company?: string
  urlCount: number
  testedCount: number
  findingUrlCount: number
}

export interface StarUrlItem {
  id: string
  url: string
  label: string
  method?: string
  domain: string
  domainNodeId: string
  tested: boolean
  findingCount: number
  defenses?: string[]
}

const props = defineProps<{
  domains: StarDomainItem[]
  urls: StarUrlItem[]
  selectedId?: string | null
}>()

const emit = defineEmits<{
  select: [id: string]
}>()

const chartRef = ref<HTMLDivElement | null>(null)
const viewMode = ref<'graph' | 'list'>('graph')
const starLayout = ref<'force' | 'circular'>('force')
const searchQuery = ref('')
const statusFilter = ref<'all' | 'finding' | 'tested' | 'untested'>('all')
const isFullscreen = ref(false)

function onFullscreenKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && isFullscreen.value) {
    isFullscreen.value = false
  }
}

watch(isFullscreen, (fs) => {
  if (fs) {
    window.addEventListener('keydown', onFullscreenKeydown)
  } else {
    window.removeEventListener('keydown', onFullscreenKeydown)
  }
  window.setTimeout(() => chart?.resize(), 60)
})

let chart: echarts.ECharts | null = null
let resizeObserver: ResizeObserver | null = null

function shortenMiddle(text: string, maxLen = 28): string {
  const s = (text || '').trim()
  if (s.length <= maxLen) return s
  const head = Math.max(8, Math.floor((maxLen - 1) * 0.45))
  const tail = maxLen - 1 - head
  return `${s.slice(0, head)}…${s.slice(-tail)}`
}

/** 从完整 URL 提取清晰短路径，如 "/api/auth/register" */
function extractShortPath(rawUrl: string, fallbackLabel?: string): string {
  const candidate = (rawUrl || fallbackLabel || '').trim()
  if (!candidate) return '/'
  try {
    const parsed = new URL(candidate)
    const pathWithQuery = `${parsed.pathname || '/'}${parsed.search ? parsed.search : ''}`
    return pathWithQuery || '/'
  } catch {
    return candidate.replace(/^https?:\/\/[^/]+/i, '') || '/'
  }
}

function formatNodeUrlLabel(u: StarUrlItem): string {
  const path = extractShortPath(u.url, u.label)
  const method = (u.method || '').toUpperCase().trim()
  const prefix = method && method !== 'GET' ? `${method} ` : ''
  return shortenMiddle(`${prefix}${path}`, 26)
}

const filteredUrls = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return props.urls.filter((u) => {
    if (statusFilter.value === 'finding' && u.findingCount <= 0) return false
    if (statusFilter.value === 'tested' && (!u.tested || u.findingCount > 0)) return false
    if (statusFilter.value === 'untested' && (u.tested || u.findingCount > 0)) return false
    if (!q) return true
    const shortPath = extractShortPath(u.url, u.label).toLowerCase()
    return (
      u.url.toLowerCase().includes(q) ||
      shortPath.includes(q) ||
      (u.label || '').toLowerCase().includes(q) ||
      (u.domain || '').toLowerCase().includes(q) ||
      (u.method || '').toLowerCase().includes(q)
    )
  })
})

const filteredDomains = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  const matchedDomainIds = new Set(filteredUrls.value.map((u) => u.domainNodeId))
  return props.domains.filter((d) => {
    if (matchedDomainIds.has(d.id)) return true
    if (statusFilter.value !== 'all') return false
    if (!q) return true
    return d.domain.toLowerCase().includes(q) || (d.company || '').toLowerCase().includes(q)
  })
})

function buildOption() {
  const c = currentTheme.value.chart
  const gt = graphTokens.value
  const isDark = currentTheme.value.isDark

  interface RawLink {
    source: string
    target: string
    tier: 'company' | 'domain_finding' | 'domain_tested' | 'domain_untested' | 'defense'
  }
  const rawLinks: RawLink[] = []
  const companyMap = new Map<string, { id: string; name: string; domainCount: number }>()
  const defenseMap = new Map<string, { id: string; label: string; urlCount: number }>()

  for (const d of filteredDomains.value) {
    const compName = (d.company || '').trim()
    if (compName) {
      const compId = `star-company:${compName.toLowerCase()}`
      const existing = companyMap.get(compId)
      if (existing) {
        existing.domainCount += 1
      } else {
        companyMap.set(compId, { id: compId, name: compName, domainCount: 1 })
      }
      rawLinks.push({ source: compId, target: d.id, tier: 'company' })
    }
  }

  for (const u of filteredUrls.value) {
    const hasFinding = u.findingCount > 0
    rawLinks.push({
      source: u.domainNodeId,
      target: u.id,
      tier: hasFinding ? 'domain_finding' : u.tested ? 'domain_tested' : 'domain_untested',
    })
    for (const rawDef of u.defenses || []) {
      const defLabel = rawDef.trim()
      if (!defLabel) continue
      const defId = `star-defense:${defLabel.toLowerCase()}`
      const existing = defenseMap.get(defId)
      if (existing) {
        existing.urlCount += 1
      } else {
        defenseMap.set(defId, { id: defId, label: defLabel, urlCount: 1 })
      }
      rawLinks.push({ source: u.id, target: defId, tier: 'defense' })
    }
  }

  // 选中节点时计算上下游完整连通路径（company ↔ domain ↔ url ↔ defense_control），淡化无关路径
  let highlightedNodes: Set<string> | null = null
  let highlightedEdgeKeys: Set<string> | null = null
  const sel = props.selectedId
  if (sel) {
    highlightedNodes = new Set<string>([sel])
    highlightedEdgeKeys = new Set<string>()
    const upQueue = [sel]
    const upVisited = new Set<string>([sel])
    while (upQueue.length) {
      const cur = upQueue.shift()!
      for (const l of rawLinks) {
        if (l.target === cur) {
          highlightedEdgeKeys.add(`${l.source}->${l.target}`)
          highlightedNodes.add(l.source)
          if (!upVisited.has(l.source)) {
            upVisited.add(l.source)
            upQueue.push(l.source)
          }
        }
      }
    }
    const downQueue = [sel]
    const downVisited = new Set<string>([sel])
    while (downQueue.length) {
      const cur = downQueue.shift()!
      for (const l of rawLinks) {
        if (l.source === cur) {
          highlightedEdgeKeys.add(`${l.source}->${l.target}`)
          highlightedNodes.add(l.target)
          if (!downVisited.has(l.target)) {
            downVisited.add(l.target)
            downQueue.push(l.target)
          }
        }
      }
    }
  }

  const dimNodeOpacity = Math.min(0.28, gt.edgeDimOpacity + 0.06)
  const nodes: Array<Record<string, unknown>> = []
  const links: Array<Record<string, unknown>> = []

  // Tier 0: Company 节点
  for (const comp of companyMap.values()) {
    const isSel = sel === comp.id
    const active = highlightedNodes === null || highlightedNodes.has(comp.id)
    nodes.push({
      id: comp.id,
      name: comp.name,
      category: 0,
      symbol: 'roundRect',
      symbolSize: isSel ? [46, 32] : [40, 26],
      value: `企业主体 · ${comp.domainCount} 个域名`,
      itemStyle: {
        color: gt.surface,
        borderColor: gt.nodeStrokeCompany,
        borderWidth: isSel ? 3 : 2.2,
        opacity: active ? 1 : dimNodeOpacity,
        shadowBlur: isSel ? 12 : 4,
        shadowColor: isDark ? 'rgba(0,0,0,0.45)' : 'rgba(9, 9, 11, 0.14)',
      },
      label: {
        show: true,
        position: 'top',
        distance: 6,
        color: c.text,
        backgroundColor: gt.labelBg,
        borderColor: gt.nodeStrokeCompany,
        borderWidth: 1,
        borderRadius: 4,
        padding: [2, 6],
        fontSize: 11,
        fontWeight: 600,
        opacity: active ? 1 : dimNodeOpacity,
        formatter: shortenMiddle(comp.name, 22),
      },
    })
  }

  // Tier 1: Domain 节点
  for (const d of filteredDomains.value) {
    const isSel = sel === d.id
    const active = highlightedNodes === null || highlightedNodes.has(d.id)
    nodes.push({
      id: d.id,
      name: d.domain,
      category: 1,
      symbolSize: isSel ? 46 : 38,
      value: `${d.urlCount} URL · ${d.findingUrlCount} 短板`,
      itemStyle: {
        color: gt.edgeDomain,
        borderColor: isSel ? c.text : gt.nodeStrokeCompany,
        borderWidth: isSel ? 3 : 2,
        opacity: active ? 1 : dimNodeOpacity,
        shadowBlur: isSel ? 12 : 4,
        shadowColor: isDark ? 'rgba(0,0,0,0.45)' : 'rgba(9, 9, 11, 0.16)',
      },
      label: {
        show: true,
        position: 'bottom',
        distance: 6,
        backgroundColor: gt.labelBg,
        borderColor: gt.edgeDomain,
        borderWidth: isSel ? 1.5 : 1,
        color: c.text,
        padding: [3, 7],
        borderRadius: 4,
        fontSize: 12,
        fontWeight: 600,
        opacity: active ? 1 : dimNodeOpacity,
        formatter: shortenMiddle(d.domain, 26),
      },
    })
  }

  // Tier 2: URL 节点（按 含漏洞 / 已测 / 待测 区分描边状态色）
  for (const u of filteredUrls.value) {
    const isSel = sel === u.id
    const active = highlightedNodes === null || highlightedNodes.has(u.id)
    const hasFinding = u.findingCount > 0
    const borderColor = hasFinding
      ? gt.nodeStrokeFinding
      : u.tested
        ? gt.nodeStrokeTested
        : gt.nodeStrokeUntested
    const shortLabel = formatNodeUrlLabel(u)

    nodes.push({
      id: u.id,
      name: shortLabel,
      category: hasFinding ? 3 : u.tested ? 2 : 4,
      symbolSize: isSel ? 26 : hasFinding ? 22 : 17,
      value: `${u.method || 'GET'} ${u.url}${u.defenses?.length ? ` · 防护: ${u.defenses.join(', ')}` : ''}`,
      itemStyle: {
        color: gt.surface,
        borderColor,
        borderWidth: isSel ? 3 : 2.2,
        opacity: active ? 1 : dimNodeOpacity,
        shadowBlur: isSel ? 10 : 2,
        shadowColor: isDark ? 'rgba(0,0,0,0.4)' : 'rgba(9, 9, 11, 0.12)',
      },
      label: {
        show: true,
        position: 'right',
        distance: 6,
        color: hasFinding ? gt.nodeStrokeFinding : c.text,
        backgroundColor: gt.labelBg,
        borderColor: isSel ? borderColor : 'transparent',
        borderWidth: isSel ? 1 : 0,
        borderRadius: 4,
        padding: [2, 5],
        fontSize: 11,
        fontFamily: 'ui-monospace, "SF Mono", Consolas, monospace',
        fontWeight: hasFinding || isSel ? 600 : 400,
        opacity: active ? 1 : dimNodeOpacity,
        formatter: shortLabel,
      },
    })
  }

  // Tier 3: Defense Control 防护控制节点
  for (const def of defenseMap.values()) {
    const isSel = sel === def.id
    const active = highlightedNodes === null || highlightedNodes.has(def.id)
    nodes.push({
      id: def.id,
      name: def.label,
      category: 5,
      symbol: 'diamond',
      symbolSize: isSel ? 22 : 16,
      value: `防护控制 · 关联 ${def.urlCount} 个端点`,
      itemStyle: {
        color: gt.surface,
        borderColor: gt.nodeStrokeDefense,
        borderWidth: isSel ? 2.6 : 2,
        opacity: active ? 1 : dimNodeOpacity,
      },
      label: {
        show: true,
        position: 'right',
        distance: 5,
        color: gt.nodeStrokeDefense,
        backgroundColor: gt.labelBg,
        borderRadius: 4,
        padding: [1, 4],
        fontSize: 11,
        fontWeight: 500,
        opacity: active ? 1 : dimNodeOpacity,
        formatter: shortenMiddle(def.label, 20),
      },
    })
  }

  // 构造分层有向边（company→domain 粗实线 / domain→url 按漏洞/已测/待测区分色相与实虚 / url→defense 紫色虚线）
  for (const rl of rawLinks) {
    const key = `${rl.source}->${rl.target}`
    const active = highlightedEdgeKeys === null || highlightedEdgeKeys.has(key)

    let color = gt.edgeDomain
    let width = gt.widthDomain
    let lineType: 'solid' | 'dashed' = 'solid'

    switch (rl.tier) {
      case 'company':
        color = gt.edgeCompany
        width = gt.widthCompany
        lineType = 'solid'
        break
      case 'domain_finding':
        color = gt.edgeFinding
        width = gt.widthEmphasis
        lineType = 'solid'
        break
      case 'domain_tested':
        color = gt.edgeTested
        width = gt.widthDomain
        lineType = 'solid'
        break
      case 'domain_untested':
        color = gt.edgeUntested
        width = gt.widthUrl
        lineType = 'dashed'
        break
      case 'defense':
        color = gt.edgeDefense
        width = gt.widthDefense
        lineType = 'dashed'
        break
    }

    if (!active) {
      color = gt.edgeDimmed
      width = 1.1
    } else if (highlightedEdgeKeys !== null) {
      width = Number((width + 0.6).toFixed(1))
    }

    links.push({
      source: rl.source,
      target: rl.target,
      lineStyle: {
        color,
        width,
        type: lineType,
        opacity: active ? (highlightedEdgeKeys !== null ? 1 : gt.edgeOpacity) : gt.edgeDimOpacity,
        curveness: starLayout.value === 'circular' ? 0.18 : 0.08,
      },
    })
  }

  return {
    backgroundColor: gt.surface,
    tooltip: {
      trigger: 'item',
      backgroundColor: c.tooltipBg,
      borderColor: c.tooltipBorder,
      borderWidth: 1,
      textStyle: { color: c.tooltipText, fontSize: 12 },
      formatter: (params: { dataType?: string; name?: string; value?: string }) => {
        if (params.dataType === 'node') {
          return `<div style="font-weight:600;color:${c.tooltipText};margin-bottom:4px;">${params.name || ''}</div><div style="font-family:monospace;font-size:12px;color:${c.textMuted};max-width:360px;word-break:break-all;">${params.value || ''}</div>`
        }
        return ''
      },
    },
    series: [
      {
        type: 'graph',
        layout: starLayout.value,
        roam: true,
        draggable: true,
        edgeSymbol: ['none', 'arrow'],
        edgeSymbolSize: [0, 9],
        labelLayout: {
          hideOverlap: true,
        },
        force: {
          repulsion: 420,
          edgeLength: [110, 185],
          gravity: 0.08,
          friction: 0.6,
        },
        circular: {
          rotateLabel: false,
        },
        emphasis: {
          focus: 'adjacency',
          lineStyle: { width: 3.2, opacity: 1 },
        },
        blur: {
          itemStyle: { opacity: dimNodeOpacity },
          lineStyle: { opacity: gt.edgeDimOpacity },
          label: { opacity: 0.22 },
        },
        data: nodes,
        links,
      },
    ],
  }
}

function disposeChart() {
  resizeObserver?.disconnect()
  resizeObserver = null
  chart?.dispose()
  chart = null
}

function renderChart() {
  if (viewMode.value !== 'graph' || !chartRef.value) return
  if (chart && chart.getDom() !== chartRef.value) {
    disposeChart()
  }
  if (!chart) {
    chart = echarts.init(chartRef.value)
    chart.on('click', (params) => {
      const nodeData = params.data as { id?: string } | null | undefined
      if (params.dataType === 'node' && nodeData?.id) {
        emit('select', props.selectedId === nodeData.id ? '' : nodeData.id)
      }
    })
    chart.getZr().on('click', (evt) => {
      if (!evt.target && props.selectedId) {
        emit('select', '')
      }
    })
    if (typeof ResizeObserver !== 'undefined') {
      resizeObserver = new ResizeObserver(() => chart?.resize())
      resizeObserver.observe(chartRef.value)
    }
  }
  chart.setOption(buildOption(), true)
}

function resetView() {
  renderChart()
}

onMounted(() => {
  renderChart()
})

watch(
  () => [
    filteredDomains.value,
    filteredUrls.value,
    props.selectedId,
    starLayout.value,
    viewMode.value,
    currentTheme.value.id,
  ],
  () => {
    if (viewMode.value === 'graph') {
      renderChart()
    } else {
      disposeChart()
    }
  },
  { deep: true, flush: 'post' },
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onFullscreenKeydown)
  disposeChart()
})
</script>

<template>
  <div
    :class="
      isFullscreen
        ? 'fixed inset-0 z-[60] flex h-screen w-screen flex-col bg-white'
        : 'flex h-full w-full flex-col bg-white'
    "
  >
    <!-- 顶部统一工具栏：视图切换 + 状态筛选 + URL 搜索 + 布局控制 -->
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 bg-neutral-50/70 px-3 py-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <!-- 图谱 / 列表切换 -->
        <div class="inline-flex items-center gap-0.5 rounded-lg border border-neutral-200 bg-white p-0.5">
          <button
            type="button"
            class="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium transition-colors cursor-pointer"
            :class="viewMode === 'graph' ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
            @click="viewMode = 'graph'"
          >
            <Network class="h-3.5 w-3.5" />
            <span>星型图</span>
          </button>
          <button
            type="button"
            class="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium transition-colors cursor-pointer"
            :class="viewMode === 'list' ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
            @click="viewMode = 'list'"
          >
            <List class="h-3.5 w-3.5" />
            <span>列表 ({{ filteredUrls.length }})</span>
          </button>
        </div>

        <!-- 状态快速筛选 -->
        <div class="flex items-center gap-1">
          <button
            v-for="item in [
              { id: 'all' as const, label: '全部' },
              { id: 'finding' as const, label: '短板' },
              { id: 'tested' as const, label: '已测' },
              { id: 'untested' as const, label: '待测' },
            ]"
            :key="item.id"
            type="button"
            class="rounded-md border px-2 py-1 text-xs font-medium transition-colors cursor-pointer"
            :class="
              statusFilter === item.id
                ? 'border-neutral-950 bg-neutral-950 text-white'
                : 'border-transparent text-neutral-600 hover:bg-neutral-200/70 hover:text-neutral-950'
            "
            @click="statusFilter = item.id"
          >
            {{ item.label }}
          </button>
        </div>
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <!-- 实时 URL 搜索框 -->
        <div class="relative w-48 sm:w-56">
          <Search class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
          <input
            v-model="searchQuery"
            type="text"
            placeholder="搜索短路径 / URL / 域名..."
            class="h-7 w-full rounded-md border border-neutral-300 bg-white pr-6 pl-8 text-xs text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none"
          />
          <button
            v-if="searchQuery"
            type="button"
            class="absolute top-1/2 right-1.5 -translate-y-1/2 rounded p-0.5 text-neutral-400 hover:text-neutral-800 cursor-pointer"
            aria-label="清空搜索"
            @click="searchQuery = ''"
          >
            <X class="h-3 w-3" />
          </button>
        </div>

        <template v-if="viewMode === 'graph'">
          <Button
            variant="outline"
            size="sm"
            class="h-7 px-2 text-xs"
            @click="starLayout = starLayout === 'force' ? 'circular' : 'force'"
          >
            <Orbit v-if="starLayout === 'force'" class="h-3.5 w-3.5" />
            <Sparkles v-else class="h-3.5 w-3.5" />
            <span>{{ starLayout === 'force' ? '星环' : '辐射' }}</span>
          </Button>
          <Button
            variant="outline"
            size="sm"
            class="h-7 px-2 text-xs"
            title="重置视图"
            @click="resetView"
          >
            <RotateCcw class="h-3.5 w-3.5" />
          </Button>
        </template>

        <Button
          variant="outline"
          size="sm"
          class="h-7 px-2.5 text-xs"
          :title="isFullscreen ? '退出全屏 (Esc)' : '全屏查看'"
          @click="isFullscreen = !isFullscreen"
        >
          <Minimize2 v-if="isFullscreen" class="h-3.5 w-3.5" />
          <Maximize2 v-else class="h-3.5 w-3.5" />
          <span>{{ isFullscreen ? '退出全屏' : '全屏' }}</span>
        </Button>
      </div>
    </div>

    <!-- 模式 A：星型拓扑画布 -->
    <div v-if="viewMode === 'graph'" class="relative min-h-0 flex-1">
      <div
        v-if="!filteredDomains.length && !filteredUrls.length"
        class="flex h-full flex-col items-center justify-center p-6 text-center text-xs text-neutral-500"
      >
        没有匹配「{{ searchQuery }}」的资产节点，可清空搜索条件或切换状态筛选。
      </div>
      <template v-else>
        <!-- 左下角层级与连线图例（全量使用 themes.css Token） -->
        <div
          class="pointer-events-none absolute bottom-3 left-3 z-10 flex flex-wrap items-center gap-3 rounded-lg border border-neutral-200 bg-white/95 px-3 py-1.5 shadow-[0_1px_2px_rgba(9,9,11,0.05)]"
        >
          <span class="flex items-center gap-1.5 text-xs font-medium text-neutral-800">
            <span class="h-[2.5px] w-4 rounded-full" :style="{ backgroundColor: graphTokens.edgeCompany }" />主体→域名
          </span>
          <span class="flex items-center gap-1.5 text-xs font-medium text-neutral-700">
            <span class="h-[2.5px] w-4 rounded-full" :style="{ backgroundColor: graphTokens.edgeFinding }" />含漏洞
          </span>
          <span class="flex items-center gap-1.5 text-xs font-medium text-neutral-700">
            <span class="h-[2px] w-4 rounded-full" :style="{ backgroundColor: graphTokens.edgeTested }" />已测
          </span>
          <span class="flex items-center gap-1.5 text-xs font-medium text-neutral-600">
            <span class="w-4 border-t-2 border-dashed" :style="{ borderColor: graphTokens.edgeUntested }" />待测
          </span>
          <span class="flex items-center gap-1.5 text-xs font-medium text-neutral-600">
            <span class="w-4 border-t-2 border-dashed" :style="{ borderColor: graphTokens.edgeDefense }" />防护控制
          </span>
        </div>
        <div ref="chartRef" class="h-full w-full" />
      </template>
    </div>

    <!-- 模式 B：可搜索的高密度资产列表（点击联动右侧详情） -->
    <div v-else class="min-h-0 flex-1 overflow-y-auto">
      <div
        v-if="!filteredUrls.length"
        class="flex h-full flex-col items-center justify-center p-6 text-center text-xs text-neutral-500"
      >
        没有匹配的 URL 资产记录。
      </div>
      <table v-else class="w-full table-fixed border-collapse text-left text-sm">
        <thead class="sticky top-0 z-10 border-b border-neutral-200 bg-neutral-100/95 text-xs text-neutral-600 backdrop-blur">
          <tr>
            <th class="w-20 px-3 py-2.5">方法</th>
            <th class="px-3 py-2.5">短路径 / URL</th>
            <th class="w-40 px-3 py-2.5">所属域名</th>
            <th class="w-24 px-3 py-2.5 text-right">状态</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-neutral-200 bg-white">
          <tr
            v-for="u in filteredUrls"
            :key="u.id"
            class="h-11 cursor-pointer transition-colors hover:bg-neutral-50"
            :class="selectedId === u.id ? 'bg-neutral-100' : ''"
            @click="emit('select', u.id)"
          >
            <td class="px-3 py-2 align-middle">
              <Badge variant="slate" class="font-mono-code">{{ u.method || 'GET' }}</Badge>
            </td>
            <td class="px-3 py-2 align-middle" :title="u.url">
              <div class="truncate font-mono-code text-xs font-medium text-neutral-950">
                {{ extractShortPath(u.url, u.label) }}
              </div>
            </td>
            <td class="px-3 py-2 align-middle" :title="u.domain">
              <div class="truncate font-mono-code text-xs text-neutral-500">{{ u.domain }}</div>
            </td>
            <td class="px-3 py-2 text-right align-middle">
              <Badge v-if="u.findingCount > 0" variant="coral">短板 {{ u.findingCount }}</Badge>
              <Badge v-else-if="u.tested" variant="emerald">已测</Badge>
              <Badge v-else variant="slate">待测</Badge>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
