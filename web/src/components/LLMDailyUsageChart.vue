<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import { useTheme } from '@/lib/themes'
import { formatTokensWithExact } from '@/lib/format'
import type { LLMUsageByDay } from '@/api/types'

const { currentTheme } = useTheme()

const props = defineProps<{
  items: LLMUsageByDay[]
  heightClass?: string
}>()

const chartRef = ref<HTMLDivElement | null>(null)
let instance: echarts.ECharts | null = null
let resizeObserver: ResizeObserver | null = null

interface TooltipSeriesParam {
  dataIndex?: number
  seriesName?: string
  value?: number
  marker?: string
}

const normalizedItems = computed<LLMUsageByDay[]>(() => {
  if (props.items.length > 0) return props.items
  // 兜底生成最近 30 天空序列，确保图表横轴始终完整
  const out: LLMUsageByDay[] = []
  const today = new Date()
  for (let i = 29; i >= 0; i--) {
    const d = new Date(today.getFullYear(), today.getMonth(), today.getDate() - i)
    const yyyy = d.getFullYear()
    const mm = String(d.getMonth() + 1).padStart(2, '0')
    const dd = String(d.getDate()).padStart(2, '0')
    out.push({
      date: `${yyyy}-${mm}-${dd}`,
      requests: 0,
      failed_requests: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      total_tokens: 0,
    })
  }
  return out
})

function formatAxisM(val: number): string {
  const m = val / 1_000_000
  if (m === 0) return '0M'
  if (m >= 10) return `${Number(m.toFixed(1))}M`
  if (m >= 1) return `${Number(m.toFixed(2))}M`
  return `${Number(m.toFixed(3))}M`
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

function disposeChart() {
  resizeObserver?.disconnect()
  resizeObserver = null
  instance?.dispose()
  instance = null
}

function renderChart() {
  if (!chartRef.value) return
  if (instance && instance.getDom() !== chartRef.value) {
    disposeChart()
  }
  if (!instance) {
    instance = echarts.init(chartRef.value)
    if (typeof ResizeObserver !== 'undefined') {
      resizeObserver = new ResizeObserver(() => instance?.resize())
      resizeObserver.observe(chartRef.value)
    }
  }

  const c = currentTheme.value.chart
  const list = normalizedItems.value
  const labels = list.map((d) => (d.date.length >= 10 ? d.date.slice(5) : d.date))
  const promptData = list.map((d) => d.prompt_tokens || 0)
  const completionData = list.map((d) => d.completion_tokens || 0)

  instance.setOption({
    backgroundColor: 'transparent',
    tooltip: {
      trigger: 'axis',
      axisPointer: {
        type: 'shadow',
        shadowStyle: {
          color: currentTheme.value.isDark ? 'rgba(255,255,255,0.05)' : 'rgba(24, 24, 27, 0.05)',
        },
      },
      backgroundColor: c.tooltipBg,
      borderColor: c.tooltipBorder,
      borderWidth: 1,
      textStyle: { color: c.tooltipText, fontSize: 12 },
      formatter: (rawParams: unknown) => {
        const params = (Array.isArray(rawParams) ? rawParams : [rawParams]) as TooltipSeriesParam[]
        if (!params.length) return ''
        const idx = params[0]?.dataIndex ?? 0
        const day = list[idx]
        const title = escapeHtml(day?.date || '')
        let sum = 0
        const lines = params.map((p) => {
          const val = Number(p.value) || 0
          sum += val
          return `<div style="display:flex;align-items:center;justify-content:space-between;gap:14px;margin-top:4px;">
            <span>${p.marker || ''}${escapeHtml(p.seriesName || '')}</span>
            <span style="font-family:var(--font-mono);font-weight:500;">${escapeHtml(formatTokensWithExact(val))}</span>
          </div>`
        })
        lines.push(
          `<div style="display:flex;align-items:center;justify-content:space-between;gap:14px;margin-top:6px;padding-top:6px;border-top:1px solid ${c.border};font-weight:600;">
            <span>当日合计</span>
            <span style="font-family:var(--font-mono);">${escapeHtml(formatTokensWithExact(sum))}</span>
          </div>`,
        )
        if (day) {
          lines.push(
            `<div style="display:flex;align-items:center;justify-content:space-between;gap:14px;margin-top:3px;font-size:11px;opacity:0.8;">
              <span>请求次数</span>
              <span style="font-family:var(--font-mono);">${day.requests} 次${day.failed_requests > 0 ? `（失败 ${day.failed_requests}）` : ''}</span>
            </div>`,
          )
        }
        return `<div style="font-weight:600;margin-bottom:2px;">${title}</div>${lines.join('')}`
      },
    },
    legend: {
      top: 0,
      right: 0,
      textStyle: { color: c.textMuted, fontSize: 12 },
      itemWidth: 10,
      itemHeight: 10,
    },
    grid: {
      top: 34,
      left: 12,
      right: 12,
      bottom: 8,
      containLabel: true,
    },
    xAxis: {
      type: 'category',
      data: labels,
      axisLine: { lineStyle: { color: c.border } },
      axisTick: { show: false },
      axisLabel: {
        color: c.textMuted,
        fontSize: 11,
        interval: (index: number) => index === 0 || index === labels.length - 1 || index % 5 === 0,
      },
    },
    yAxis: {
      type: 'value',
      name: 'M',
      nameTextStyle: { color: c.textMuted, fontSize: 11, padding: [0, 0, 0, -24] },
      splitLine: { lineStyle: { color: c.grid, type: 'dashed' } },
      axisLabel: {
        color: c.textMuted,
        fontSize: 11,
        formatter: (value: number) => formatAxisM(value),
      },
    },
    series: [
      {
        name: '输入 Prompt',
        type: 'bar',
        stack: 'tokens',
        barMaxWidth: 18,
        itemStyle: {
          color: c.accent,
          borderRadius: [0, 0, 3, 3],
        },
        data: promptData,
      },
      {
        name: '输出 Completion',
        type: 'bar',
        stack: 'tokens',
        barMaxWidth: 18,
        itemStyle: {
          color: c.emerald || c.accentSecondary,
          borderRadius: [3, 3, 0, 0],
        },
        data: completionData,
      },
    ],
  })
}

onMounted(renderChart)
watch([() => props.items, () => currentTheme.value.id], renderChart, { deep: true })
onBeforeUnmount(disposeChart)
</script>

<template>
  <div ref="chartRef" class="w-full" :class="heightClass || 'h-[240px]'" />
</template>
