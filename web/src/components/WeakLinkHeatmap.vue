<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import * as echarts from 'echarts'
import type { MatrixCell } from '@/api/types'

const props = defineProps<{
  matrix: MatrixCell[]
}>()

const emit = defineEmits<{
  selectCell: [cell: MatrixCell]
}>()

const chartEl = ref<HTMLDivElement | null>(null)
let chart: echarts.ECharts | null = null

function renderChart() {
  if (!chartEl.value) return
  if (!chart) {
    chart = echarts.init(chartEl.value)
    chart.on('click', (params: unknown) => {
      const p = params as { data?: { cell?: MatrixCell } }
      if (p?.data?.cell) {
        emit('selectCell', p.data.cell)
      }
    })
  }

  const entries = Array.from(new Set(props.matrix.map((m) => m.entry_label)))
  const playbooks = Array.from(new Set(props.matrix.map((m) => m.playbook_label)))

  const data = props.matrix.map((cell) => {
    const xIdx = playbooks.indexOf(cell.playbook_label)
    const yIdx = entries.indexOf(cell.entry_label)
    return {
      value: [xIdx, yIdx, cell.score],
      cell,
    }
  })

  const option: echarts.EChartsOption = {
    backgroundColor: 'transparent',
    tooltip: {
      position: 'top',
      backgroundColor: '#020617',
      borderColor: '#1E293B',
      borderWidth: 1,
      textStyle: {
        color: '#F1F5F9',
        fontFamily: 'Inter, -apple-system, sans-serif',
        fontSize: 12,
      },
      formatter: (params: unknown) => {
        const p = params as { data?: { cell?: MatrixCell } }
        const cell = p?.data?.cell
        if (!cell) return ''
        const statusColor =
          cell.status === 'blocked'
            ? '#10B981'
            : cell.status === 'weak'
              ? '#F59E0B'
              : cell.status === 'bypassed'
                ? '#EF4444'
                : '#64748B'
        return [
          `<div style="min-width:210px">`,
          `<div style="font-weight:600;margin-bottom:4px">${cell.entry_label} × ${cell.playbook_label}</div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px;font-family:JetBrains Mono,monospace;font-size:11px">`,
          `<span style="color:#94A3B8">Status</span>`,
          `<span style="color:${statusColor};font-weight:700">${cell.status.toUpperCase()}</span>`,
          `</div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px;font-family:JetBrains Mono,monospace;font-size:11px;margin-top:2px">`,
          `<span style="color:#94A3B8">Defense Score</span>`,
          `<span style="color:#F8FAFC">${cell.score} / 100</span>`,
          `</div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px;font-family:JetBrains Mono,monospace;font-size:11px;margin-top:2px">`,
          `<span style="color:#94A3B8">Auth Method</span>`,
          `<span style="color:#06B6D4">${cell.auth_method}</span>`,
          `</div>`,
          cell.evidence_id
            ? `<div style="margin-top:6px;padding-top:5px;border-top:1px solid #1E293B;color:#06B6D4;font-size:11px">Click to replay evidence (${cell.evidence_id})</div>`
            : '',
          `</div>`,
        ].join('')
      },
    },
    grid: {
      top: 16,
      right: 20,
      bottom: 48,
      left: 96,
    },
    xAxis: {
      type: 'category',
      data: playbooks,
      splitArea: { show: false },
      axisLine: { lineStyle: { color: '#1E293B' } },
      axisTick: { show: false },
      axisLabel: {
        color: '#94A3B8',
        fontSize: 11,
        fontFamily: 'JetBrains Mono, monospace',
        interval: 0,
      },
    },
    yAxis: {
      type: 'category',
      data: entries,
      splitArea: { show: false },
      axisLine: { lineStyle: { color: '#1E293B' } },
      axisTick: { show: false },
      axisLabel: {
        color: '#E2E8F0',
        fontSize: 12,
        fontWeight: 600,
      },
    },
    visualMap: {
      min: 0,
      max: 100,
      calculable: false,
      orient: 'horizontal',
      left: 'center',
      bottom: 0,
      itemWidth: 12,
      itemHeight: 160,
      text: ['Strong (100)', 'Breached (0)'],
      textStyle: {
        color: '#94A3B8',
        fontSize: 11,
      },
      inRange: {
        color: ['#7F1D1D', '#EF4444', '#F59E0B', '#059669', '#10B981'],
      },
    },
    series: [
      {
        name: 'Defense Score',
        type: 'heatmap',
        data,
        itemStyle: {
          borderColor: '#020617',
          borderWidth: 3,
          borderRadius: 6,
        },
        label: {
          show: true,
          fontFamily: 'JetBrains Mono, monospace',
          fontSize: 11,
          fontWeight: 700,
          color: '#F8FAFC',
          formatter: (params: unknown) => {
            const p = params as { data?: { cell?: MatrixCell } }
            const c = p?.data?.cell
            if (!c) return ''
            if (c.status === 'skipped') return 'N/A'
            return `${c.score}`
          },
        },
        emphasis: {
          itemStyle: {
            borderColor: '#06B6D4',
            borderWidth: 2,
            shadowBlur: 14,
            shadowColor: 'rgba(6, 182, 212, 0.45)',
          },
        },
      },
    ],
  }

  chart.setOption(option)
}

function handleResize() {
  chart?.resize()
}

onMounted(() => {
  renderChart()
  window.addEventListener('resize', handleResize)
})

watch(
  () => props.matrix,
  () => {
    renderChart()
  },
  { deep: true },
)

onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  chart?.dispose()
  chart = null
})
</script>

<template>
  <div ref="chartEl" class="h-[290px] w-full" />
</template>
