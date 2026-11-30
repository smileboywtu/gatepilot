<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import { useTheme } from '@/lib/themes'

const { currentTheme } = useTheme()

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

  const c = currentTheme.value.chart
  const total = props.critical + props.high + props.medium + props.low

  instance.setOption({
    backgroundColor: 'transparent',
    tooltip: {
      trigger: 'item',
      backgroundColor: c.tooltipBg,
      borderColor: c.tooltipBorder,
      borderWidth: 1,
      textStyle: { color: c.tooltipText, fontSize: 12 },
      formatter: '{b}：{c} 条（{d}%）',
    },
    legend: {
      bottom: 0,
      textStyle: { color: c.textMuted, fontSize: 12 },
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
          borderColor: c.surface,
          borderWidth: 2,
          borderRadius: 6,
        },
        label: {
          show: true,
          position: 'center',
          formatter: () => `{num|${total}}\n{lbl|累计发现}`,
          rich: {
            num: {
              fontSize: 28,
              fontWeight: 600,
              color: c.text,
              lineHeight: 34,
            },
            lbl: {
              fontSize: 12,
              fontWeight: 500,
              color: c.textMuted,
            },
          },
        },
        data: [
          { value: props.critical, name: '危急', itemStyle: { color: c.critical } },
          { value: props.high, name: '高危', itemStyle: { color: c.high } },
          { value: props.medium, name: '中危', itemStyle: { color: c.medium } },
          { value: props.low, name: '低危', itemStyle: { color: c.low } },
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
  () => [props.critical, props.high, props.medium, props.low, currentTheme.value.id],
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
