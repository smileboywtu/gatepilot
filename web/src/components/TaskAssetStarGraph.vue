<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts/core'
import { GraphChart } from 'echarts/charts'
import { TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { Maximize2, Orbit, Sparkles } from 'lucide-vue-next'
import Button from '@/components/ui/Button.vue'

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
        color: '#0891B2',
        borderColor: isSel ? '#67E8F9' : '#22D3EE',
        borderWidth: isSel ? 3.5 : 2,
        shadowBlur: isSel ? 26 : 16,
        shadowColor: 'rgba(6, 182, 212, 0.55)',
      },
      label: {
        show: true,
        position: 'bottom',
        color: '#E0F2FE',
        fontSize: 12,
        fontWeight: 600,
        formatter: shortenLabel(d.domain, 26),
      },
    })
  }

  for (const u of props.urls) {
    const isSel = props.selectedId === u.id
    const hasFinding = u.findingCount > 0
    const color = hasFinding ? '#EF4444' : u.tested ? '#10B981' : '#F59E0B'
    const borderColor = hasFinding ? '#FCA5A5' : u.tested ? '#6EE7B7' : '#FCD34D'
    const shadowColor = hasFinding
      ? 'rgba(239, 68, 68, 0.65)'
      : u.tested
        ? 'rgba(16, 185, 129, 0.45)'
        : 'rgba(245, 158, 11, 0.4)'

    nodes.push({
      id: u.id,
      name: u.label || u.url,
      category: hasFinding ? 2 : u.tested ? 1 : 3,
      symbolSize: isSel ? 28 : hasFinding ? 24 : 18,
      value: `${u.method || 'GET'} ${u.url}`,
      itemStyle: {
        color,
        borderColor: isSel ? '#FFFFFF' : borderColor,
        borderWidth: isSel ? 3 : 1.5,
        shadowBlur: isSel || hasFinding ? 18 : 10,
        shadowColor,
      },
      label: {
        show: props.urls.length <= 24 || hasFinding || isSel,
        position: 'right',
        color: hasFinding ? '#FCA5A5' : '#CBD5E1',
        fontSize: 10,
        formatter: shortenLabel(u.label || u.url, 24),
      },
    })

    links.push({
      source: u.domainNodeId,
      target: u.id,
      lineStyle: {
        color: hasFinding ? 'rgba(239, 68, 68, 0.65)' : u.tested ? 'rgba(16, 185, 129, 0.4)' : 'rgba(148, 163, 184, 0.3)',
        width: hasFinding ? 2 : 1.2,
        curveness: starLayout.value === 'circular' ? 0.18 : 0.08,
      },
    })
  }

  return {
    backgroundColor: 'transparent',
    tooltip: {
      trigger: 'item',
      backgroundColor: '#0F172A',
      borderColor: '#334155',
      textStyle: { color: '#F1F5F9', fontSize: 12 },
      formatter: (params: { dataType?: string; name?: string; value?: string }) => {
        if (params.dataType === 'node') {
          return `<div style="font-weight:600;color:#67E8F9;margin-bottom:4px;">${params.name || ''}</div><div style="font-family:monospace;font-size:11px;color:#CBD5E1;max-width:320px;word-break:break-all;">${params.value || ''}</div>`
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
  () => [props.domains, props.urls, props.selectedId, starLayout.value],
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
  <div class="relative h-full w-full">
    <!-- 左上角星型图例 -->
    <div
      class="pointer-events-none absolute top-3 left-3 z-10 flex flex-wrap items-center gap-2.5 rounded-lg border border-[#1E293B] bg-[#0F172A]/90 px-3 py-1.5 backdrop-blur"
    >
      <span class="flex items-center gap-1.5 text-[11px] text-cyan-300">
        <span class="h-2.5 w-2.5 rounded-full bg-[#06B6D4] shadow-[0_0_8px_#06B6D4]" />核心域名
      </span>
      <span class="flex items-center gap-1.5 text-[11px] text-red-300">
        <span class="h-2 w-2 rounded-full bg-[#EF4444] shadow-[0_0_6px_#EF4444]" />短板 URL
      </span>
      <span class="flex items-center gap-1.5 text-[11px] text-emerald-300">
        <span class="h-2 w-2 rounded-full bg-[#10B981]" />已测 URL
      </span>
      <span class="flex items-center gap-1.5 text-[11px] text-amber-300">
        <span class="h-2 w-2 rounded-full bg-[#F59E0B]" />待测 URL
      </span>
    </div>

    <!-- 右上角布局切换（星型辐射 / 星环轨道） -->
    <div class="absolute top-3 right-3 z-10 flex items-center gap-1.5">
      <Button
        variant="outline"
        size="sm"
        class="h-7 bg-[#0F172A]/90 px-2.5 text-[11px] backdrop-blur"
        @click="starLayout = starLayout === 'force' ? 'circular' : 'force'"
      >
        <Orbit v-if="starLayout === 'force'" class="h-3 w-3 text-cyan-400" />
        <Sparkles v-else class="h-3 w-3 text-cyan-400" />
        <span>{{ starLayout === 'force' ? '切换星环布局' : '切换星型辐射' }}</span>
      </Button>
      <Button
        variant="outline"
        size="sm"
        class="h-7 bg-[#0F172A]/90 px-2 text-[11px] backdrop-blur"
        title="重置星型视图"
        @click="resetView"
      >
        <Maximize2 class="h-3 w-3" />
      </Button>
    </div>

    <div ref="chartRef" class="h-full w-full" />
  </div>
</template>
