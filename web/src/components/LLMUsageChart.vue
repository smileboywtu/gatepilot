<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import type { LLMUsageByModel } from '@/api/types'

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

  const list = props.items.slice(0, 8)
  const labels = list.map((item) => item.profile_name || item.model)
  const promptData = list.map((item) => item.prompt_tokens)
  const completionData = list.map((item) => item.completion_tokens)

  instance.setOption({
    backgroundColor: 'transparent',
    tooltip: {
      trigger: 'axis',
      axisPointer: { type: 'shadow' },
      backgroundColor: '#0F172A',
      borderColor: '#1E293B',
      textStyle: { color: '#F1F5F9', fontSize: 12 },
    },
    legend: {
      top: 0,
      right: 0,
      textStyle: { color: '#94A3B8', fontSize: 11 },
      itemWidth: 10,
      itemHeight: 10,
    },
    grid: { left: 10, right: 14, top: 30, bottom: 10, containLabel: true },
    xAxis: {
      type: 'category',
      data: labels,
      axisLabel: { color: '#94A3B8', fontSize: 11, interval: 0, width: 88, overflow: 'truncate' },
      axisLine: { lineStyle: { color: '#1E293B' } },
      axisTick: { show: false },
    },
    yAxis: {
      type: 'value',
      axisLabel: { color: '#64748B', fontSize: 10 },
      splitLine: { lineStyle: { color: '#1E293B', type: 'dashed' } },
    },
    series: [
      {
        name: '输入 Token',
        type: 'bar',
        stack: 'tokens',
        barMaxWidth: 26,
        itemStyle: { color: '#06B6D4', borderRadius: [0, 0, 3, 3] },
        data: promptData,
      },
      {
        name: '输出 Token',
        type: 'bar',
        stack: 'tokens',
        barMaxWidth: 26,
        itemStyle: { color: '#A855F7', borderRadius: [3, 3, 0, 0] },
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
  () => props.items,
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
  <div v-if="!items.length" class="flex h-52 items-center justify-center text-xs text-slate-500">
    暂无模型调用 Token 消耗记录
  </div>
  <div v-else ref="chartRef" class="h-52 w-full" />
</template>
