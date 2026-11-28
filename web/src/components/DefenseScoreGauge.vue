<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'

const props = defineProps<{
  score: number
}>()

const chartEl = ref<HTMLDivElement | null>(null)
let chart: echarts.ECharts | null = null

function scoreColor(val: number): string {
  if (val >= 80) return '#10B981'
  if (val >= 50) return '#F59E0B'
  return '#EF4444'
}

function renderGauge() {
  if (!chartEl.value) return
  if (!chart) {
    chart = echarts.init(chartEl.value)
  }

  const color = scoreColor(props.score)

  const option: echarts.EChartsOption = {
    backgroundColor: 'transparent',
    series: [
      {
        type: 'gauge',
        startAngle: 210,
        endAngle: -30,
        min: 0,
        max: 100,
        radius: '92%',
        progress: {
          show: true,
          width: 12,
          roundCap: true,
          itemStyle: {
            color,
          },
        },
        axisLine: {
          roundCap: true,
          lineStyle: {
            width: 12,
            color: [[1, '#1E293B']],
          },
        },
        pointer: { show: false },
        axisTick: { show: false },
        splitLine: { show: false },
        axisLabel: { show: false },
        title: {
          show: true,
          offsetCenter: [0, '26%'],
          color: '#64748B',
          fontSize: 11,
          fontFamily: 'Inter, sans-serif',
        },
        detail: {
          valueAnimation: true,
          offsetCenter: [0, '-6%'],
          fontSize: 34,
          fontWeight: 700,
          fontFamily: 'JetBrains Mono, monospace',
          color: '#F8FAFC',
          formatter: '{value}',
        },
        data: [
          {
            value: props.score,
            name: 'DEFENSE SCORE',
          },
        ],
      },
    ],
  }

  chart.setOption(option)
}

function handleResize() {
  chart?.resize()
}

onMounted(() => {
  renderGauge()
  window.addEventListener('resize', handleResize)
})

watch(() => props.score, renderGauge)

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  chart?.dispose()
  chart = null
})
</script>

<template>
  <div ref="chartEl" class="h-[170px] w-full" />
</template>
