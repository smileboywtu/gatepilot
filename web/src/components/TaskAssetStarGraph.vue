<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts/core'
import { GraphChart } from 'echarts/charts'
import { TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { Maximize2, Orbit, Sparkles } from 'lucide-vue-next'
import Button from '@/components/ui/Button.vue'
import { useTheme } from '@/lib/themes'

const { currentTheme } = useTheme()

echarts.use([GraphChart, TooltipComponent, CanvasRenderer])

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
const starLayout = ref<'force' | 'circular'>('force')
let chart: echarts.ECharts | null = null
let resizeObserver: ResizeObserver | null = null

function shortenLabel(text: string, maxLen = 28): string {
  const s = (text || '').trim()
  return s.length > maxLen ? `${s.slice(0, maxLen)}…` : s
}

function buildOption() {
  const c = currentTheme.value.chart
  const isDark = currentTheme.value.isDark
  const nodes: Array<Record<string, unknown>> = []
  const links: Array<Record<string, unknown>> = []

  for (const d of props.domains) {
    const isSel = props.selectedId === d.id
    nodes.push({
      id: d.id,
      name: d.domain,
      category: 0,
      symbolSize: isSel ? 50 : 42,
      value: `${d.urlCount} URL · ${d.findingUrlCount} 短板`,
      itemStyle: {
        color: c.accent,
        borderColor: isSel ? c.text : c.textMuted,
        borderWidth: isSel ? 3 : 2,
        shadowBlur: isSel ? 12 : 4,
        shadowColor: isDark ? 'rgba(0,0,0,0.4)' : 'rgba(9, 9, 11, 0.16)',
      },
      label: {
        show: true,
        position: 'bottom',
        backgroundColor: c.accent,
        color: isDark ? '#09090B' : '#FFFFFF',
        padding: [3, 7],
        borderRadius: 4,
        fontSize: 11,
        fontWeight: 600,
        formatter: shortenLabel(d.domain, 26),
      },
    })
  }

  for (const u of props.urls) {
    const isSel = props.selectedId === u.id
    const hasFinding = u.findingCount > 0
    const borderColor = hasFinding ? c.critical : u.tested ? c.emerald : c.textMuted

    nodes.push({
      id: u.id,
      name: u.label || u.url,
      category: hasFinding ? 2 : u.tested ? 1 : 3,
      symbolSize: isSel ? 28 : hasFinding ? 24 : 18,
      value: `${u.method || 'GET'} ${u.url}`,
      itemStyle: {
        color: c.surface,
        borderColor,
        borderWidth: isSel ? 3.5 : 2,
        shadowBlur: isSel ? 10 : 3,
        shadowColor: isDark ? 'rgba(0,0,0,0.35)' : 'rgba(9, 9, 11, 0.10)',
      },
      label: {
        show: props.urls.length <= 24 || hasFinding || isSel,
        position: 'right',
        color: c.text,
        fontSize: 10,
        fontWeight: hasFinding || isSel ? 600 : 400,
        formatter: shortenLabel(u.label || u.url, 24),
      },
    })

    links.push({
      source: u.domainNodeId,
      target: u.id,
      lineStyle: {
        color: c.border,
        width: hasFinding ? 2 : 1.2,
        curveness: starLayout.value === 'circular' ? 0.18 : 0.08,
      },
    })
  }

  return {
    backgroundColor: c.surface,
    tooltip: {
      trigger: 'item',
      backgroundColor: c.tooltipBg,
      borderColor: c.tooltipBorder,
      borderWidth: 1,
      textStyle: { color: c.tooltipText, fontSize: 12 },
      formatter: (params: { dataType?: string; name?: string; value?: string }) => {
        if (params.dataType === 'node') {
          return `<div style="font-weight:600;color:${c.tooltipText};margin-bottom:4px;">${params.name || ''}</div><div style="font-family:monospace;font-size:11px;color:${c.textMuted};max-width:320px;word-break:break-all;">${params.value || ''}</div>`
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
        edgeSymbolSize: [0, 7],
        force: {
          repulsion: 320,
          edgeLength: [90, 155],
          gravity: 0.09,
          friction: 0.6,
        },
        circular: {
          rotateLabel: false,
        },
        emphasis: {
          focus: 'adjacency',
          lineStyle: { width: 2.8 },
        },
        data: nodes,
        links,
      },
    ],
  }
}

function renderChart() {
  if (!chartRef.value) return
  if (!chart) {
    chart = echarts.init(chartRef.value)
    chart.on('click', (params) => {
      const nodeData = params.data as { id?: string } | null | undefined
      if (params.dataType === 'node' && nodeData?.id) {
        emit('select', nodeData.id)
      }
    })
  }
  chart.setOption(buildOption(), true)
}

function resetView() {
  renderChart()
}

onMounted(() => {
  renderChart()
  if (chartRef.value && typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => chart?.resize())
    resizeObserver.observe(chartRef.value)
  }
})

watch(
  () => [props.domains, props.urls, props.selectedId, starLayout.value, currentTheme.value.id],
  () => {
    renderChart()
  },
  { deep: true },
)

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  chart?.dispose()
  chart = null
})
</script>

<template>
  <div class="relative h-full w-full bg-white">
    <!-- 左上角星型图例 -->
    <div
      class="pointer-events-none absolute top-3 left-3 z-10 flex flex-wrap items-center gap-2.5 rounded-lg border border-neutral-200 bg-white/95 px-3 py-1.5 shadow-[0_1px_2px_rgba(9,9,11,0.05)] backdrop-blur"
    >
      <span class="flex items-center gap-1.5 text-[11px] font-medium text-neutral-900">
        <span class="h-2.5 w-2.5 rounded-full bg-[#18181B]" />核心域名
      </span>
      <span class="flex items-center gap-1.5 text-[11px] font-medium text-neutral-700">
        <span class="h-2.5 w-2.5 rounded-full border-2 border-[#DC2626] bg-white" />短板 URL
      </span>
      <span class="flex items-center gap-1.5 text-[11px] font-medium text-neutral-700">
        <span class="h-2.5 w-2.5 rounded-full border-2 border-[#059669] bg-white" />已测 URL
      </span>
      <span class="flex items-center gap-1.5 text-[11px] font-medium text-neutral-700">
        <span class="h-2.5 w-2.5 rounded-full border-2 border-[#52525B] bg-white" />待测 URL
      </span>
    </div>

    <!-- 右上角布局切换（星型辐射 / 星环轨道） -->
    <div class="absolute top-3 right-3 z-10 flex items-center gap-1.5">
      <Button
        variant="outline"
        size="sm"
        class="h-7 bg-white/95 px-2.5 text-[11px] backdrop-blur"
        @click="starLayout = starLayout === 'force' ? 'circular' : 'force'"
      >
        <Orbit v-if="starLayout === 'force'" class="h-3 w-3 text-neutral-700" />
        <Sparkles v-else class="h-3 w-3 text-neutral-700" />
        <span>{{ starLayout === 'force' ? '切换星环布局' : '切换星型辐射' }}</span>
      </Button>
      <Button
        variant="outline"
        size="sm"
        class="h-7 bg-white/95 px-2 text-[11px] backdrop-blur"
        title="重置星型视图"
        @click="resetView"
      >
        <Maximize2 class="h-3 w-3" />
      </Button>
    </div>

    <div ref="chartRef" class="h-full w-full" />
  </div>
</template>
