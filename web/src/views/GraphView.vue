<script setup lang="ts">
import { computed, ref } from 'vue'
import { VueFlow, MarkerType, type Edge, type Node } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import { ArrowUpRight, GitBranch, Network } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Tabs from '@/components/ui/Tabs.vue'
import type { GraphNodeData, ProjectGraphs } from '@/api/types'

const props = defineProps<{
  graphs: ProjectGraphs
}>()

const emit = defineEmits<{
  openEvidence: [payload: { recordId?: string; filter?: string }]
}>()

const activeMode = ref<'asset' | 'exploration'>('asset')
const selectedNode = ref<GraphNodeData | null>(null)

const currentGraph = computed(() =>
  activeMode.value === 'asset' ? props.graphs.asset_graph : props.graphs.exploration_graph,
)

function statusBorderColor(status?: string): string {
  switch (status) {
    case 'strong':
    case 'blocked':
      return '#10B981'
    case 'weak':
      return '#F59E0B'
    case 'bypassed':
      return '#EF4444'
    default:
      return '#06B6D4'
  }
}

function statusBadgeVariant(status?: string) {
  switch (status) {
    case 'strong':
    case 'blocked':
      return 'emerald' as const
    case 'weak':
      return 'amber' as const
    case 'bypassed':
      return 'coral' as const
    default:
      return 'cyan' as const
  }
}

function columnForType(type: GraphNodeData['type']): number {
  switch (type) {
    case 'entry':
    case 'run':
      return 0
    case 'auth':
    case 'playbook':
      return 1
    case 'endpoint':
    case 'outcome':
      return 2
    case 'defense':
    case 'evidence':
      return 3
    default:
      return 0
  }
}

const flowNodes = computed<Node[]>(() => {
  const buckets = new Map<number, GraphNodeData[]>()
  for (const node of currentGraph.value.nodes) {
    const col = columnForType(node.type)
    const list = buckets.get(col) ?? []
    list.push(node)
    buckets.set(col, list)
  }

  const result: Node[] = []
  for (const [col, list] of buckets.entries()) {
    const x = 40 + col * 270
    list.forEach((item, idx) => {
      const y = 40 + idx * 116
      const accent = statusBorderColor(item.status)
      result.push({
        id: item.id,
        position: { x, y },
        data: item,
        label: item.label,
        style: {
          background: '#0F172A',
          color: '#F1F5F9',
          border: `1.5px solid ${accent}`,
          borderRadius: '12px',
          padding: '10px 12px',
          width: '220px',
          boxShadow: `0 0 0 1px rgba(15,23,42,0.9), 0 8px 24px rgba(2,6,23,0.65)`,
        },
      })
    })
  }
  return result
})

const flowEdges = computed<Edge[]>(() =>
  currentGraph.value.edges.map((e) => {
    const stroke = statusBorderColor(e.status)
    return {
      id: e.id,
      source: e.source,
      target: e.target,
      label: e.label,
      animated: Boolean(e.animated),
      style: {
        stroke,
        strokeWidth: e.status === 'bypassed' ? 2.2 : 1.5,
      },
      markerEnd: {
        type: MarkerType.ArrowClosed,
        color: stroke,
      },
    }
  }),
)

function handleNodeClick(event: { node: Node }) {
  selectedNode.value = (event.node.data as GraphNodeData) ?? null
}
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 class="text-lg font-semibold text-slate-100">Dual Graph View</h2>
        <p class="text-xs text-slate-400">
          Switch between Registration Asset Graph (entries, auth, controls) and Playbook Exploration Graph (outcomes &amp; evidence).
        </p>
      </div>

      <Tabs
        :model-value="activeMode"
        :items="[
          { id: 'asset', label: 'Asset Graph', badge: graphs.asset_graph.nodes.length },
          { id: 'exploration', label: 'Exploration Graph', badge: graphs.exploration_graph.nodes.length },
        ]"
        @update:model-value="
          (v) => {
            activeMode = v as 'asset' | 'exploration'
            selectedNode = null
          }
        "
      />
    </div>

    <div class="grid gap-4 lg:grid-cols-12">
      <!-- Vue Flow Canvas -->
      <Card :padded="false" class="lg:col-span-9 overflow-hidden">
        <div class="flex items-center justify-between border-b border-[#1E293B] bg-[#0F172A] px-4 py-2.5 text-xs">
          <div class="flex items-center gap-2 text-slate-300">
            <Network v-if="activeMode === 'asset'" class="h-4 w-4 text-cyan-400" />
            <GitBranch v-else class="h-4 w-4 text-cyan-400" />
            <span class="font-medium">
              {{ activeMode === 'asset' ? 'Registration Asset Topology' : 'PB-01 ~ PB-07 Exploration & Evidence Graph' }}
            </span>
          </div>
          <div class="flex items-center gap-2">
            <Badge variant="emerald">Strong / Blocked</Badge>
            <Badge variant="amber">Weak</Badge>
            <Badge variant="coral">Bypassed</Badge>
          </div>
        </div>

        <div class="h-[540px] w-full bg-[#020617]">
          <VueFlow
            :key="activeMode"
            :nodes="flowNodes"
            :edges="flowEdges"
            :fit-view-on-init="true"
            :min-zoom="0.4"
            :max-zoom="1.6"
            @node-click="handleNodeClick"
          >
            <Background pattern-color="#1E293B" :gap="22" />
            <Controls />

            <template #node-default="{ data }">
              <div class="text-left">
                <div class="flex items-center justify-between gap-1.5">
                  <span class="font-mono-code text-[10px] uppercase tracking-wider text-slate-400">
                    {{ data.type }}
                  </span>
                  <span
                    class="h-2 w-2 rounded-full"
                    :style="{ backgroundColor: statusBorderColor(data.status) }"
                  />
                </div>
                <div class="mt-1 text-xs font-semibold text-slate-100 leading-snug">
                  {{ data.label }}
                </div>
                <div v-if="data.subtitle" class="mt-0.5 truncate font-mono-code text-[10px] text-slate-400">
                  {{ data.subtitle }}
                </div>
              </div>
            </template>
          </VueFlow>
        </div>
      </Card>

      <!-- Node Inspector -->
      <Card class="lg:col-span-3 flex flex-col justify-between">
        <div v-if="selectedNode" class="space-y-4">
          <div>
            <div class="flex items-center justify-between gap-2">
              <Badge variant="slate" class="font-mono-code uppercase">{{ selectedNode.type }}</Badge>
              <Badge v-if="selectedNode.status" :variant="statusBadgeVariant(selectedNode.status)">
                {{ selectedNode.status }}
              </Badge>
            </div>
            <h3 class="mt-3 text-sm font-semibold text-slate-100">{{ selectedNode.label }}</h3>
            <p v-if="selectedNode.subtitle" class="mt-1 font-mono-code text-xs text-slate-400">
              {{ selectedNode.subtitle }}
            </p>
          </div>

          <div v-if="selectedNode.meta" class="rounded-lg border border-[#1E293B] bg-[#020617] p-3 space-y-1.5">
            <div class="text-[11px] font-semibold uppercase tracking-wider text-slate-500">Metadata</div>
            <div
              v-for="(val, key) in selectedNode.meta"
              :key="key"
              class="flex items-center justify-between font-mono-code text-xs"
            >
              <span class="text-slate-400">{{ key }}</span>
              <span class="text-cyan-300">{{ val }}</span>
            </div>
          </div>

          <div v-if="selectedNode.evidence_id" class="pt-2">
            <Button
              variant="cyan"
              size="sm"
              class="w-full"
              @click="emit('openEvidence', { recordId: selectedNode.evidence_id })"
            >
              Replay Evidence {{ selectedNode.evidence_id }}
              <ArrowUpRight class="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>

        <div v-else class="flex flex-1 flex-col items-center justify-center py-12 text-center">
          <Network class="h-8 w-8 text-slate-600" />
          <p class="mt-3 text-xs font-medium text-slate-300">Select a Graph Node</p>
          <p class="mt-1 text-xs text-slate-500">
            Click any entry, endpoint, playbook, or evidence node to inspect its details and jump to dyed traffic.
          </p>
        </div>

        <div class="mt-4 border-t border-[#1E293B] pt-3 text-[11px] text-slate-500">
          Tip: Drag to pan, scroll to zoom, or click evidence nodes to open the Traffic Replay Drawer.
        </div>
      </Card>
    </div>
  </div>
</template>
