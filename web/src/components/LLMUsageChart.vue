<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import { useTheme } from '@/lib/themes'
import { formatTokens, formatTokensWithExact } from '@/lib/format'
import type { LLMUsageByModel } from '@/api/types'

const { currentTheme } = useTheme()

const props = defineProps<{
  items: LLMUsageByModel[]
}>()

const chartRef = ref<HTMLDivElement | null>(null)
let instance: echarts.ECharts | null = null
let resizeObserver: ResizeObserver | null = null

interface TooltipSeriesParam {
  axisValueLabel?: string
  seriesName?: string
  value?: number
  marker?: string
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
  if (!props.items.length || !chartRef.value) {
    if (!props.items.length && instance) {
      disposeChart()
    }
    return
  }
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
  // 按 profile_id（或 provider:model）合并重复条目，避免历史快照分裂显示多根同名柱子
  const mergedMap = new Map<string, LLMUsageByModel>()
  for (const item of props.items) {
    const key = (item.profile_id || '').trim() || `${item.provider}:${item.model}`
    const prev = mergedMap.get(key)
    if (prev) {
      prev.requests += item.requests || 0
      prev.failed_requests += item.failed_requests || 0
      prev.prompt_tokens += item.prompt_tokens || 0
      prev.completion_tokens += item.completion_tokens || 0
      prev.total_tokens += item.total_tokens || 0
    } else {
      mergedMap.set(key, { ...item })
    }
  }
  const list = Array.from(mergedMap.values()).slice(0, 8)
  const labels = list.map((item) => item.profile_name || item.model)
  const promptData = list.map((item) => item.prompt_tokens)
  const completionData = list.map((item) => item.completion_tokens)
  const totalPrompt = list.reduce((sum, item) => sum + (item.prompt_tokens || 0), 0)
  const totalCompletion = list.reduce((sum, item) => sum + (item.completion_tokens || 0), 0)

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
        const title = escapeHtml(String(params[0]?.axisValueLabel ?? ''))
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
            <span>合计</span>
            <span style="font-family:var(--font-mono);">${escapeHtml(formatTokensWithExact(sum))}</span>
          </div>`,
        )
        return `<div style="font-weight:600;margin-bottom:2px;">${title}</div>${lines.join('')}`
      },
    },
    legend: {
      top: 0,
      right: 0,
      textStyle: { color: c.textMuted, fontSize: 12 },
      itemWidth: 10,
      itemHeight: 10,
      formatter: (name: string) => {
        if (name === '输入 Token') return `输入 Token (${formatTokens(totalPrompt)})`
        if (name === '输出 Token') return `输出 Token (${formatTokens(totalCompletion)})`
        return name
      },
    },
    grid: { left: 10, right: 14, top: 32, bottom: 10, containLabel: true },
    xAxis: {
      type: 'category',
      data: labels,
      axisLabel: { color: c.text, fontSize: 12, interval: 0, width: 96, overflow: 'truncate' },
      axisLine: { lineStyle: { color: c.grid } },
      axisTick: { show: false },
    },
    yAxis: {
      type: 'value',
      axisLabel: {
        color: c.textMuted,
        fontSize: 12,
        formatter: (value: number) => formatTokens(value),
      },
      splitLine: { lineStyle: { color: c.grid, type: 'dashed' } },
    },
    series: [
      {
        name: '输入 Token',
        type: 'bar',
        stack: 'tokens',
        barMaxWidth: 26,
        itemStyle: { color: c.accent, borderRadius: [0, 0, 3, 3] },
        data: promptData,
      },
      {
        name: '输出 Token',
        type: 'bar',
        stack: 'tokens',
        barMaxWidth: 26,
        itemStyle: { color: c.accentSecondary, borderRadius: [3, 3, 0, 0] },
        data: completionData,
      },
    ],
  })
}

function handleResize() {
  instance?.resize()
}

onMounted(() => {
  renderChart()
  window.addEventListener('resize', handleResize)
})

watch(
  () => [props.items, currentTheme.value.id],
  () => {
    renderChart()
  },
  { deep: true, flush: 'post' },
)

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  disposeChart()
})
</script>

<template>
  <div v-if="!items.length" class="flex h-52 items-center justify-center text-xs text-neutral-500">
    暂无模型调用 Token 消耗记录
  </div>
  <div v-else ref="chartRef" class="h-52 w-full" />
</template>
