<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'

const props = defineProps<{
  critical: number
  high: number
  medium: number
  low: number
}>()

const chartRef = ref<HTMLDivElement | null>(null)
let instance: echarts.ECharts | null = null

function renderChart() {
  if (!chartRef.value) return
  if (!instance) {
    instance = echarts.init(chartRef.value)
  }

  const total = props.critical + props.high + props.medium + props.low

  instance.setOption({
    backgroundColor: 'transparent',
    tooltip: {
      trigger: 'item',
      backgroundColor: '#0F172A',
      borderColor: '#1E293B',
      textStyle: { color: '#F1F5F9', fontSize: 12 },
      formatter: '{b}：{c} 条（{d}%）',
    },
    legend: {
      bottom: 0,
      textStyle: { color: '#94A3B8', fontSize: 12 },
      itemWidth: 10,
      itemHeight: 10,
    },
    series: [
      {
        name: '短板严重度分布',
        type: 'pie',
        radius: ['52%', '76%'],
        center: ['50%', '44%'],
        avoidLabelOverlap: true,
        itemStyle: {
          borderColor: '#0F172A',
          borderWidth: 2,
          borderRadius: 6,
        },
        label: {
          show: true,
          position: 'center',
          formatter: () => `{num|${total}}\n{lbl|累计发现}`,
          rich: {
            num: {
              fontSize: 26,
              fontWeight: 700,
              color: '#F1F5F9',
              lineHeight: 32,
            },
            lbl: {
              fontSize: 11,
              color: '#94A3B8',
            },
          },
        },
        data: [
          { value: props.critical, name: '危急', itemStyle: { color: '#EF4444' } },
          { value: props.high, name: '高危', itemStyle: { color: '#F59E0B' } },
          { value: props.medium, name: '中危', itemStyle: { color: '#06B6D4' } },
          { value: props.low, name: '低危', itemStyle: { color: '#10B981' } },
        ],
      },
    ],
  })
}

function onResize() {
  instance?.resize()
}

onMounted(() => {
  renderChart()
  window.addEventListener('resize', onResize)
})

watch(
  () => [props.critical, props.high, props.medium, props.low],
  () => renderChart(),
)

onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
  instance?.dispose()
  instance = null
})
</script>

<template>
  <div ref="chartRef" class="h-64 w-full" />
</template>
