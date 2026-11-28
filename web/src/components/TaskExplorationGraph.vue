<script setup lang="ts">
import { computed, ref } from 'vue'
import { VueFlow, type Edge, type Node } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import { ExternalLink, GitBranch, Info, Link2 } from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import type { ExplorationEdge, ExplorationNode, GraphAnchor } from '@/api/types'

const props = defineProps<{
  nodes: ExplorationNode[]
  edges: ExplorationEdge[]
  anchors: GraphAnchor[]
}>()

const emit = defineEmits<{
  openTraffic: [trafficId: string]
}>()

const selectedNodeId = ref<string | null>(null)

const KIND_STYLE: Record<
  string,
  { label: string; border: string; bg: string; text: string; badge: 'cyan' | 'amber' | 'emerald' | 'coral' | 'default'; rank: number }
> = {
  goal: {
    label: '探索目标',
    border: '#06B6D4',
    bg: 'rgba(6, 182, 212, 0.14)',
    text: '#67E8F9',
    badge: 'cyan',
    rank: 0,
  },
  hint: {
    label: '人工提示',
    border: '#F59E0B',
    bg: 'rgba(245, 158, 11, 0.14)',
    text: '#FCD34D',
    badge: 'amber',
    rank: 1,
  },
  intent: {
    label: '探索意图',
    border: '#38BDF8',
    bg: 'rgba(56, 189, 248, 0.12)',
    text: '#BAE6FD',
    badge: 'cyan',
    rank: 1,
  },
  fact: {
    label: '观测事实',
    border: '#10B981',
    bg: 'rgba(16, 185, 129, 0.12)',
    text: '#6EE7B7',
    badge: 'emerald',
    rank: 2,
  },
  finding: {
    label: '确认短板',
    border: '#EF4444',
    bg: 'rgba(239, 68, 68, 0.16)',
    text: '#FCA5A5',
    badge: 'coral',
    rank: 3,
  },
}

const EDGE_LABELS: Record<string, string> = {
  spawns: '派发',
  yields: '产出',
  derived_from: '推导自',
  proves: '证实',
}

const flowNodes = computed<Node[]>(() => {
  const rankCounters: Record<number, number> = {}
  return props.nodes.map((node) => {
    const kind = (node.kind || String(node.data?.kind ?? 'fact')).toLowerCase()
    const styleMeta = KIND_STYLE[kind] ?? KIND_STYLE.fact
    const rank = styleMeta.rank
    const indexInRank = rankCounters[rank] ?? 0
    rankCounters[rank] = indexInRank + 1

    const position = node.position ?? {
      x: rank * 290 + 40,
      y: indexInRank * 116 + 40,
    }

    const label = node.label || String(node.data?.label ?? node.id)
    const isSelected = selectedNodeId.value === node.id

    return {
      id: node.id,
      position,
      data: {
        label: `[${styleMeta.label}] ${label}`,
        raw: node,
      },
      style: {
        background: styleMeta.bg,
        border: `${isSelected ? '2px' : '1px'} solid ${styleMeta.border}`,
        borderRadius: '12px',
        color: '#F1F5F9',
        fontSize: '12px',
        padding: '10px 14px',
        width: '235px',
        boxShadow: isSelected
          ? `0 0 0 3px ${styleMeta.border}44, 0 12px 24px rgba(2,6,23,0.8)`
          : '0 8px 20px rgba(2,6,23,0.6)',
      },
    }
  })
})

const flowEdges = computed<Edge[]>(() =>
  props.edges.map((edge) => {
    const rel = edge.relation || edge.label || ''
    return {
      id: edge.id,
      source: edge.source,
      target: edge.target,
      label: EDGE_LABELS[rel] || rel,
      animated: edge.animated ?? rel === 'spawns',
      style: {
        stroke: rel === 'proves' ? '#EF4444' : rel === 'spawns' ? '#06B6D4' : '#475569',
        strokeWidth: 1.6,
      },
    }
  }),
)

const selectedNode = computed<ExplorationNode | null>(() => {
  if (!selectedNodeId.value) return null
  return props.nodes.find((n) => n.id === selectedNodeId.value) ?? null
})

const selectedAnchors = computed(() => {
  if (!selectedNode.value) return []
  return props.anchors.filter((a) => a.node_id === selectedNode.value?.id)
})

function onNodeClick(payload: { node: Node }) {
  selectedNodeId.value = payload.node.id
}
</script>

<template>
  <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
    <!-- 左侧图谱画布 -->
    <div class="relative h-[540px] overflow-hidden rounded-xl border border-[#1E293B] bg-[#020617] lg:col-span-8">
      <!-- 图例 -->
      <div
        class="pointer-events-none absolute top-3 left-3 z-10 flex flex-wrap items-center gap-2 rounded-lg border border-[#1E293B] bg-[#0F172A]/90 px-3 py-1.5 backdrop-blur"
      >
        <span class="flex items-center gap-1.5 text-[11px] text-cyan-300">
          <span class="h-2 w-2 rounded-full bg-[#06B6D4]" />目标 goal
        </span>
        <span class="flex items-center gap-1.5 text-[11px] text-sky-300">
          <span class="h-2 w-2 rounded-full bg-[#38BDF8]" />意图 intent
        </span>
        <span class="flex items-center gap-1.5 text-[11px] text-emerald-300">
          <span class="h-2 w-2 rounded-full bg-[#10B981]" />事实 fact
        </span>
        <span class="flex items-center gap-1.5 text-[11px] text-red-300">
          <span class="h-2 w-2 rounded-full bg-[#EF4444]" />发现 finding
        </span>
        <span class="flex items-center gap-1.5 text-[11px] text-amber-300">
          <span class="h-2 w-2 rounded-full bg-[#F59E0B]" />人工提示 hint
        </span>
      </div>

      <div v-if="!nodes.length" class="flex h-full flex-col items-center justify-center p-8 text-center">
        <GitBranch class="mb-3 h-10 w-10 text-slate-600" />
        <div class="text-sm font-medium text-slate-300">暂无探索链路节点</div>
        <p class="mt-1 max-w-sm text-xs text-slate-500">
          任务启动后，AI Planner 生成的目标、派发的意图、观测事实与确认短板将在此实时连线渲染。
        </p>
      </div>

      <VueFlow
        v-else
        :nodes="flowNodes"
        :edges="flowEdges"
        :fit-view-on-init="true"
        :min-zoom="0.3"
        :max-zoom="1.8"
        @node-click="onNodeClick"
      >
        <Background pattern-color="#1E293B" :gap="22" />
        <Controls position="bottom-left" />
      </VueFlow>
    </div>

    <!-- 右侧节点详情检查器 -->
    <div class="flex h-[540px] flex-col rounded-xl border border-[#1E293B] bg-[#0F172A]/90 p-4 lg:col-span-4">
      <div class="mb-3 flex items-center justify-between border-b border-[#1E293B] pb-3">
        <div class="flex items-center gap-2 text-xs font-semibold text-slate-200">
          <Info class="h-4 w-4 text-cyan-400" />
          <span>节点详情与证据锚点</span>
        </div>
        <span class="font-mono-code text-[11px] text-slate-500">{{ nodes.length }} 节点 · {{ edges.length }} 边</span>
      </div>

      <div v-if="!selectedNode" class="flex flex-1 flex-col items-center justify-center text-center text-xs text-slate-500">
        点击左侧图谱中的任意节点，查看详细推理摘要与关联的资产/流量证据。
      </div>

      <div v-else class="flex-1 space-y-4 overflow-y-auto pr-1 text-xs">
        <div class="space-y-2">
          <div class="flex flex-wrap items-center gap-2">
            <Badge :variant="(KIND_STYLE[selectedNode.kind]?.badge ?? 'default')">
              {{ KIND_STYLE[selectedNode.kind]?.label || selectedNode.kind }}
            </Badge>
            <Badge v-if="selectedNode.status" variant="slate">{{ selectedNode.status }}</Badge>
            <Badge v-if="selectedNode.severity" variant="coral">{{ selectedNode.severity }}</Badge>
          </div>
          <h4 class="text-sm font-semibold text-slate-100">{{ selectedNode.label }}</h4>
          <p class="font-mono-code text-[11px] text-slate-500">ID: {{ selectedNode.id }}</p>
        </div>

        <div v-if="selectedNode.summary" class="rounded-lg border border-[#1E293B] bg-[#020617]/80 p-3 leading-relaxed text-slate-300">
          {{ selectedNode.summary }}
        </div>

        <div v-if="selectedNode.traffic_id" class="rounded-lg border border-cyan-500/30 bg-cyan-500/8 p-3">
          <div class="mb-1.5 text-[11px] font-medium text-cyan-300">关联染色流量证据</div>
          <div class="flex items-center justify-between gap-2">
            <span class="truncate font-mono-code text-[11px] text-slate-300">{{ selectedNode.traffic_id }}</span>
            <Button variant="cyan" size="sm" @click="emit('openTraffic', selectedNode.traffic_id!)">
              <ExternalLink class="h-3 w-3" />
              <span>查看流量</span>
            </Button>
          </div>
        </div>

        <div v-if="selectedNode.asset_id || selectedAnchors.length" class="space-y-1.5">
          <div class="flex items-center gap-1.5 text-[11px] font-medium text-slate-400">
            <Link2 class="h-3.5 w-3.5 text-emerald-400" />
            <span>关联资产锚点</span>
          </div>
          <div
            v-if="selectedNode.asset_id"
            class="rounded-lg border border-[#1E293B] bg-[#020617]/80 px-3 py-2 font-mono-code text-[11px] text-emerald-300"
          >
            {{ selectedNode.asset_id }}
          </div>
          <div
            v-for="anchor in selectedAnchors"
            :key="`${anchor.node_id}-${anchor.asset_id}`"
            class="rounded-lg border border-[#1E293B] bg-[#020617]/80 px-3 py-2 font-mono-code text-[11px] text-emerald-300"
          >
            {{ anchor.label || anchor.asset_id }}
          </div>
        </div>

        <div v-if="selectedNode.metadata && Object.keys(selectedNode.metadata).length" class="space-y-1.5">
          <div class="text-[11px] font-medium text-slate-400">扩展属性</div>
          <pre
            class="max-h-48 overflow-auto rounded-lg border border-[#1E293B] bg-[#020617] p-2.5 font-mono-code text-[11px] text-slate-300"
          >{{ JSON.stringify(selectedNode.metadata, null, 2) }}</pre>
        </div>
      </div>
    </div>
  </div>
</template>
