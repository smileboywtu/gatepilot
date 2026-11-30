<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import { useTheme } from '@/lib/themes'
import type { LLMUsageByModel } from '@/api/types'

const { currentTheme } = useTheme()

const props = defineProps<{
  items: LLMUsageByModel[]
}>()

const chartRef = ref<HTMLDivElement | null>(null)
let instance: echarts.ECharts | null = null

function renderChart() {
  if (!chartRef.value) return
  if (!instance) {
    instance = echarts.init(chartRef.value)
  }

  const c = currentTheme.value.chart
  const list = props.items.slice(0, 8)
  const labels = list.map((item) => item.profile_name || item.model)
  const promptData = list.map((item) => item.prompt_tokens)
  const completionData = list.map((item) => item.completion_tokens)

  instance.setOption({
    backgroundColor: 'transparent',
    tooltip: {
      trigger: 'axis',
      axisPointer: {
        type: 'shadow',
        shadowStyle: { color: currentTheme.value.isDark ? 'rgba(255,255,255,0.05)' : 'rgba(24, 24, 27, 0.05)' },
      },
      backgroundColor: c.tooltipBg,
      borderColor: c.tooltipBorder,
      borderWidth: 1,
      textStyle: { color: c.tooltipText, fontSize: 12 },
    },
    legend: {
      top: 0,
      right: 0,
      textStyle: { color: c.textMuted, fontSize: 12 },
      itemWidth: 10,
      itemHeight: 10,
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
      axisLabel: { color: c.textMuted, fontSize: 12 },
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
  { deep: true },
)

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  instance?.dispose()
  instance = null
})
</script>

<template>
  <div v-if="!items.length" class="flex h-52 items-center justify-center text-xs text-neutral-500">
    暂无模型调用 Token 消耗记录
  </div>
  <div v-else ref="chartRef" class="h-52 w-full" />
</template>
