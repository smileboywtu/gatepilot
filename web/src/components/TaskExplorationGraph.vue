<script setup lang="ts">
import { computed, ref } from 'vue'
import { Handle, MarkerType, Position, VueFlow, useVueFlow, type Edge, type Node } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import dagre from '@dagrejs/dagre'
import {
  CheckCircle2,
  Compass,
  ExternalLink,
  Flag,
  GitBranch,
  Info,
  Lightbulb,
  Link2,
  Maximize2,
  MessageSquarePlus,
  ShieldAlert,
  X,
} from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import type { ExplorationEdge, ExplorationNode, GraphAnchor } from '@/api/types'

const props = defineProps<{
  nodes: ExplorationNode[]
  edges: ExplorationEdge[]
  anchors: GraphAnchor[]
  rootLabel?: string
}>()

const emit = defineEmits<{
  openTraffic: [trafficId: string]
}>()

const { fitView } = useVueFlow()
const layoutDir = ref<'LR' | 'TB'>('LR')
const selectedNodeId = ref<string | null>(null)

type PrunedKind = 'root' | 'intent' | 'hint' | 'fact' | 'finding' | 'goal'

interface KindVisual {
  label: string
  accent: string
  border: string
  bg: string
  text: string
  badge: 'cyan' | 'amber' | 'emerald' | 'coral' | 'purple' | 'default'
}

const KIND_STYLE: Record<PrunedKind, KindVisual> = {
  root: {
    label: '任务起点',
    accent: '#06B6D4',
    border: 'rgba(6, 182, 212, 0.55)',
    bg: '#091926',
    text: '#67E8F9',
    badge: 'cyan',
  },
  intent: {
    label: '探索意图',
    accent: '#38BDF8',
    border: 'rgba(56, 189, 248, 0.45)',
    bg: '#0B1628',
    text: '#BAE6FD',
    badge: 'cyan',
  },
  hint: {
    label: '人工提示',
    accent: '#F59E0B',
    border: 'rgba(245, 158, 11, 0.5)',
    bg: '#1C160A',
    text: '#FCD34D',
    badge: 'amber',
  },
  fact: {
    label: '关键事实',
    accent: '#10B981',
    border: 'rgba(16, 185, 129, 0.45)',
    bg: '#081D18',
    text: '#6EE7B7',
    badge: 'emerald',
  },
  finding: {
    label: '确认短板',
    accent: '#EF4444',
    border: 'rgba(239, 68, 68, 0.55)',
    bg: '#210E13',
    text: '#FCA5A5',
    badge: 'coral',
  },
  goal: {
    label: '已证目标',
    accent: '#A855F7',
    border: 'rgba(168, 85, 247, 0.6)',
    bg: '#19102A',
    text: '#D8B4FE',
    badge: 'purple',
  },
}

function normalizeNodeKind(node: ExplorationNode): string {
  return String(node.kind || node.data?.kind || '').toLowerCase().trim()
}

function isGoalProven(node: ExplorationNode): boolean {
  const s = String(node.status || node.data?.status || '').toLowerCase().trim()
  return s === 'proven' || s === 'completed' || s === 'done'
}

function isIntentRunning(node: ExplorationNode | null): boolean {
  if (!node) return false
  const k = normalizeNodeKind(node)
  if (k !== 'intent') return false
  const s = String(node.status || node.data?.status || '').toLowerCase().trim()
  return s === 'running' || s === 'in_progress'
}

// 1. 严格裁剪：仅保留 起点(root)、意图(intent)、人工提示(hint)、关键事实(fact)、短板(finding) 与 已证明目标(proven goal)
const prunedGraph = computed(() => {
  const ROOT_ID = '__task_root__'
  const keptNodes: Array<{ id: string; kind: PrunedKind; label: string; raw: ExplorationNode | null }> = [
    {
      id: ROOT_ID,
      kind: 'root',
      label: props.rootLabel || '任务目标起点',
      raw: null,
    },
  ]

  const keptIds = new Set<string>([ROOT_ID])
  const nodeById = new Map<string, ExplorationNode>()

  for (const n of props.nodes) {
    const kind = normalizeNodeKind(n)
    if (kind === 'goal') {
      if (!isGoalProven(n)) continue
    } else if (kind !== 'intent' && kind !== 'hint' && kind !== 'fact' && kind !== 'finding') {
      continue
    }
    keptIds.add(n.id)
    nodeById.set(n.id, n)
    keptNodes.push({
      id: n.id,
      kind: kind as PrunedKind,
      label: n.label || String(n.data?.label || n.id),
      raw: n,
    })
  }

  // 2. 边去重与主因果链归一，杜绝无意义飞线
  const edgeDedup = new Set<string>()
  const keptEdges: Array<{ id: string; source: string; target: string; relation: string }> = []
  const incomingCount = new Map<string, number>()

  const addEdge = (source: string, target: string, relation: string, id?: string) => {
    if (!keptIds.has(source) || !keptIds.has(target) || source === target) return
    const key = `${source}->${target}`
    if (edgeDedup.has(key)) return
    edgeDedup.add(key)
    keptEdges.push({
      id: id || `e_${source}_${target}`,
      source,
      target,
      relation,
    })
    incomingCount.set(target, (incomingCount.get(target) || 0) + 1)
  }

  for (const e of props.edges) {
    if (!keptIds.has(e.source) || !keptIds.has(e.target)) continue
    const sourceNode = nodeById.get(e.source)
    const sourceKind = sourceNode ? normalizeNodeKind(sourceNode) : ''
    // 裁剪从已证目标出发指回 Intent/其他节点的回边（如 goal -> intent），
    // 保留 fact/finding --(proves)--> goal 的正向证明链路，使已证目标自然落在最右侧叶子节点
    if (sourceKind === 'goal') {
      continue
    }
    addEdge(e.source, e.target, e.relation || e.label || '', e.id)
  }

  // 为孤立节点挂接清晰的上游因果父节点（优先 metadata.intent_id，其次 root）
  const firstEvidenceId =
    keptNodes.find((n) => n.kind === 'finding')?.id || keptNodes.find((n) => n.kind === 'fact')?.id
  for (const item of keptNodes) {
    if (item.id === ROOT_ID) continue
    if ((incomingCount.get(item.id) || 0) > 0) continue

    const meta = (item.raw?.metadata || item.raw?.data || {}) as Record<string, unknown>
    const intentRef = typeof meta.intent_id === 'string' ? meta.intent_id : ''

    if ((item.kind === 'fact' || item.kind === 'finding') && intentRef && keptIds.has(intentRef)) {
      addEdge(intentRef, item.id, 'yields')
    } else if (item.kind === 'goal' && firstEvidenceId) {
      addEdge(firstEvidenceId, item.id, 'proves')
    } else {
      addEdge(ROOT_ID, item.id, item.kind === 'hint' ? 'starts' : 'spawns')
    }
  }

  return { nodes: keptNodes, edges: keptEdges, nodeById }
})

// 统计各类型节点数量（用于顶部紧凑图例）
const kindCounts = computed(() => {
  const counts: Record<PrunedKind, number> = { root: 1, intent: 0, hint: 0, fact: 0, finding: 0, goal: 0 }
  for (const n of prunedGraph.value.nodes) {
    if (n.kind !== 'root') counts[n.kind]++
  }
  return counts
})

// 点击节点后计算上下游完整因果链路（用于高亮路径、淡化无关节点）
const highlightedIds = computed<Set<string> | null>(() => {
  const sel = selectedNodeId.value
  if (!sel) return null
  const set = new Set<string>([sel])
  const edges = prunedGraph.value.edges

  // 向上溯源
  const upQueue = [sel]
  while (upQueue.length) {
    const cur = upQueue.shift()!
    for (const e of edges) {
      if (e.target === cur && !set.has(e.source)) {
        set.add(e.source)
        upQueue.push(e.source)
      }
    }
  }
  // 向下追踪
  const downQueue = [sel]
  while (downQueue.length) {
    const cur = downQueue.shift()!
    for (const e of edges) {
      if (e.source === cur && !set.has(e.target)) {
        set.add(e.target)
        downQueue.push(e.target)
      }
    }
  }
  return set
})

// 3. Dagre 自动分层有向无环图布局（自动最小化交叉边）
const layouted = computed(() => {
  const g = new dagre.graphlib.Graph()
  g.setDefaultEdgeLabel(() => ({}))
  const isLR = layoutDir.value === 'LR'
  g.setGraph({
    rankdir: layoutDir.value,
    nodesep: isLR ? 28 : 40,
    ranksep: isLR ? 92 : 76,
    marginx: 32,
    marginy: 32,
  })

  const NODE_W = 240
  const NODE_H = 78

  for (const item of prunedGraph.value.nodes) {
    g.setNode(item.id, { width: NODE_W, height: NODE_H })
  }
  for (const e of prunedGraph.value.edges) {
    g.setEdge(e.source, e.target)
  }

  dagre.layout(g)

  const runningNodeIds = new Set<string>()
  for (const item of prunedGraph.value.nodes) {
    if (isIntentRunning(item.raw)) {
      runningNodeIds.add(item.id)
    }
  }

  const hl = highlightedIds.value
  const nodes: Node[] = prunedGraph.value.nodes.map((item) => {
    const pos = g.node(item.id)
    const dimmed = hl !== null && !hl.has(item.id)
    return {
      id: item.id,
      type: 'causal',
      position: {
        x: Math.round((pos?.x ?? 0) - NODE_W / 2),
        y: Math.round((pos?.y ?? 0) - NODE_H / 2),
      },
      data: {
        kind: item.kind,
        label: item.label,
        status: item.raw?.status || '',
        running: runningNodeIds.has(item.id),
        raw: item.raw,
        dimmed,
        selected: selectedNodeId.value === item.id,
      },
    }
  })

  const edges: Edge[] = prunedGraph.value.edges.map((e) => {
    const active = hl === null || (hl.has(e.source) && hl.has(e.target))
    const isProve = e.relation === 'proves'
    const isYield = e.relation === 'yields'
    const isRunningEdge = runningNodeIds.has(e.target)
    const stroke = !active
      ? '#1E293B'
      : isRunningEdge
        ? '#06B6D4'
        : isProve
          ? '#A855F7'
          : isYield
            ? '#10B981'
            : '#38BDF8'
    return {
      id: e.id,
      source: e.source,
      target: e.target,
      type: 'default',
      animated: isRunningEdge && active,
      markerEnd: {
        type: MarkerType.ArrowClosed,
        width: 16,
        height: 16,
        color: stroke,
      },
      style: {
        stroke,
        strokeWidth: active ? (isRunningEdge || isProve ? 2.2 : 1.5) : 1,
        opacity: active ? 0.88 : 0.18,
      },
    }
  })

  return { nodes, edges }
})

const selectedNode = computed<ExplorationNode | null>(() => {
  if (!selectedNodeId.value) return null
  return prunedGraph.value.nodeById.get(selectedNodeId.value) ?? null
})

const relatedAnchors = computed(() => {
  if (!selectedNodeId.value) return []
  return props.anchors.filter(
    (a) => a.node_id === selectedNodeId.value || a.asset_id === selectedNodeId.value,
  )
})

function onNodeClick(payload: { node: Node }) {
  if (payload.node.id === '__task_root__') {
    selectedNodeId.value = null
    return
  }
  selectedNodeId.value = selectedNodeId.value === payload.node.id ? null : payload.node.id
}

function toggleLayout() {
  layoutDir.value = layoutDir.value === 'LR' ? 'TB' : 'LR'
  window.setTimeout(() => fitView({ padding: 0.18, duration: 260 }), 40)
}
</script>

<template>
  <div class="space-y-3">
    <!-- 顶部精简图例与布局工具栏 -->
    <div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[#1E293B] bg-[#0F172A]/85 px-3.5 py-2.5">
      <div class="flex flex-wrap items-center gap-2 text-[11px]">
        <span class="font-medium text-slate-300">裁剪因果链路</span>
        <span class="text-slate-600">|</span>
        <span class="inline-flex items-center gap-1.5 text-cyan-300">
          <span class="h-2 w-2 rounded-full bg-cyan-400" />起点
        </span>
        <span class="inline-flex items-center gap-1.5 text-sky-300">
          <span class="h-2 w-2 rounded-full bg-sky-400" />意图 ({{ kindCounts.intent }})
        </span>
        <span class="inline-flex items-center gap-1.5 text-amber-300">
          <span class="h-2 w-2 rounded-full bg-amber-400" />提示 ({{ kindCounts.hint }})
        </span>
        <span class="inline-flex items-center gap-1.5 text-emerald-300">
          <span class="h-2 w-2 rounded-full bg-emerald-400" />事实 ({{ kindCounts.fact }})
        </span>
        <span class="inline-flex items-center gap-1.5 text-red-300">
          <span class="h-2 w-2 rounded-full bg-red-400" />短板 ({{ kindCounts.finding }})
        </span>
        <span class="inline-flex items-center gap-1.5 text-purple-300">
          <span class="h-2 w-2 rounded-full bg-purple-400" />已证目标 ({{ kindCounts.goal }})
        </span>
      </div>

      <div class="flex items-center gap-1.5">
        <Button
          v-if="selectedNodeId"
          variant="ghost"
          size="sm"
          class="h-7 px-2 text-[11px] text-slate-400"
          @click="selectedNodeId = null"
        >
          清除高亮
        </Button>
        <Button variant="outline" size="sm" class="h-7 px-2.5 text-[11px]" @click="toggleLayout">
          <GitBranch class="h-3 w-3" />
          <span>{{ layoutDir === 'LR' ? '切换纵向布局' : '切换横向布局' }}</span>
        </Button>
        <Button
          variant="outline"
          size="sm"
          class="h-7 px-2 text-[11px]"
          title="自适应居中"
          @click="fitView({ padding: 0.18, duration: 250 })"
        >
          <Maximize2 class="h-3 w-3" />
        </Button>
      </div>
    </div>

    <!-- 主画布 + 右侧节点详情面板 -->
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <div
        class="relative h-[560px] overflow-hidden rounded-xl border border-[#1E293B] bg-[#020617]"
        :class="selectedNode ? 'lg:col-span-8' : 'lg:col-span-12'"
      >
        <div
          v-if="prunedGraph.nodes.length <= 1"
          class="flex h-full flex-col items-center justify-center p-6 text-center"
        >
          <GitBranch class="mb-3 h-9 w-9 text-slate-600" />
          <div class="text-sm font-medium text-slate-300">等待因果探索节点生成</div>
          <p class="mt-1 max-w-md text-xs text-slate-500">
            任务启动后，将在此自动绘制精简的「起点 → 意图 / 提示 → 事实 → 短板 → 已证目标」分层 DAG，点击任意节点高亮完整因果链。
          </p>
        </div>

        <VueFlow
          v-else
          :nodes="layouted.nodes"
          :edges="layouted.edges"
          :fit-view-on-init="true"
          :min-zoom="0.25"
          :max-zoom="1.8"
          class="h-full w-full"
          @node-click="onNodeClick"
          @pane-click="selectedNodeId = null"
        >
          <Background pattern-color="#1E293B" :gap="22" :size="1" />
          <Controls position="bottom-left" />

          <!-- 自定义高颜值暗黑卡片节点 -->
          <template #node-causal="{ data }">
            <div
              class="group relative w-[240px] rounded-xl border px-3 py-2.5 transition-all duration-150"
              :style="{
                backgroundColor: KIND_STYLE[data.kind as PrunedKind]?.bg ?? '#0B1628',
                borderColor: data.selected
                  ? KIND_STYLE[data.kind as PrunedKind]?.accent
                  : KIND_STYLE[data.kind as PrunedKind]?.border,
                opacity: data.dimmed ? 0.24 : 1,
                boxShadow: data.selected
                  ? `0 0 0 2px ${KIND_STYLE[data.kind as PrunedKind]?.accent}55, 0 12px 28px rgba(0,0,0,0.65)`
                  : '0 6px 16px rgba(2,6,23,0.55)',
              }"
            >
              <!-- 左侧语义强调条 -->
              <span
                class="absolute bottom-2 left-0 top-2 w-[3px] rounded-r-full"
                :style="{ backgroundColor: KIND_STYLE[data.kind as PrunedKind]?.accent }"
              />

              <Handle
                type="target"
                :position="layoutDir === 'LR' ? Position.Left : Position.Top"
                class="!h-2 !w-2 !border-0 !bg-slate-600"
              />

              <div class="flex items-center justify-between gap-1.5">
                <span
                  class="inline-flex items-center gap-1 text-[10px] font-semibold tracking-wide"
                  :style="{ color: KIND_STYLE[data.kind as PrunedKind]?.text }"
                >
                  <Flag v-if="data.kind === 'root'" class="h-3 w-3" />
                  <Compass v-else-if="data.kind === 'intent'" class="h-3 w-3" />
                  <MessageSquarePlus v-else-if="data.kind === 'hint'" class="h-3 w-3" />
                  <Lightbulb v-else-if="data.kind === 'fact'" class="h-3 w-3" />
                  <ShieldAlert v-else-if="data.kind === 'finding'" class="h-3 w-3" />
                  <CheckCircle2 v-else class="h-3 w-3" />
                  <span>{{ KIND_STYLE[data.kind as PrunedKind]?.label }}</span>
                </span>
                <span
                  v-if="data.running"
                  class="inline-flex items-center gap-1 rounded bg-cyan-500/20 px-1.5 py-0.5 font-mono-code text-[9px] text-cyan-200"
                >
                  <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-cyan-400" />
                  运行中
                </span>
                <span
                  v-else-if="data.status"
                  class="rounded bg-[#020617]/70 px-1.5 py-0.5 font-mono-code text-[9px] text-slate-400"
                >
                  {{ data.status }}
                </span>
              </div>

              <div class="mt-1.5 line-clamp-2 text-xs font-medium leading-snug text-slate-100">
                {{ data.label }}
              </div>

              <Handle
                type="source"
                :position="layoutDir === 'LR' ? Position.Right : Position.Bottom"
                class="!h-2 !w-2 !border-0 !bg-slate-500"
              />
            </div>
          </template>
        </VueFlow>
      </div>

      <!-- 右侧节点详情抽屉卡（点击节点后展开） -->
      <div
        v-if="selectedNode"
        class="flex h-[560px] flex-col rounded-xl border border-[#1E293B] bg-[#0F172A]/95 p-4 lg:col-span-4"
      >
        <div class="flex items-center justify-between border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <Info class="h-4 w-4 text-cyan-400" />
            <span class="text-sm font-semibold text-slate-100">节点详情</span>
          </div>
          <Button variant="ghost" size="sm" class="h-7 w-7 p-0" @click="selectedNodeId = null">
            <X class="h-4 w-4" />
          </Button>
        </div>

        <div class="mt-3 flex-1 space-y-3.5 overflow-y-auto pr-1 text-xs">
          <div class="space-y-1.5">
            <div class="flex flex-wrap items-center gap-1.5">
              <Badge :variant="KIND_STYLE[normalizeNodeKind(selectedNode) as PrunedKind]?.badge ?? 'default'">
                {{ KIND_STYLE[normalizeNodeKind(selectedNode) as PrunedKind]?.label ?? selectedNode.kind }}
              </Badge>
              <Badge v-if="selectedNode.status" variant="slate" class="font-mono-code text-[10px]">
                {{ selectedNode.status }}
              </Badge>
            </div>
            <div class="text-sm font-semibold leading-snug text-slate-100">
              {{ selectedNode.label }}
            </div>
            <div class="font-mono-code text-[10px] text-slate-500">ID: {{ selectedNode.id }}</div>
          </div>

          <div
            v-if="selectedNode.summary"
            class="rounded-lg border border-[#1E293B] bg-[#020617]/80 p-3 leading-relaxed text-slate-300 whitespace-pre-wrap"
          >
            {{ selectedNode.summary }}
          </div>

          <div v-if="relatedAnchors.length" class="space-y-1.5">
            <div class="flex items-center gap-1.5 text-[11px] font-medium text-slate-400">
              <Link2 class="h-3.5 w-3.5 text-cyan-400" />
              <span>关联资产锚点（{{ relatedAnchors.length }}）</span>
            </div>
            <div
              v-for="anc in relatedAnchors"
              :key="`${anc.node_id}-${anc.asset_id}`"
              class="rounded-lg border border-[#1E293B] bg-[#020617]/70 px-2.5 py-1.5 font-mono-code text-[11px] text-cyan-300"
            >
              {{ anc.label || anc.asset_id }}
            </div>
          </div>

          <div v-if="selectedNode.metadata?.traffic_id || selectedNode.traffic_id">
            <Button
              variant="cyan"
              size="sm"
              class="w-full"
              @click="emit('openTraffic', String(selectedNode.metadata?.traffic_id || selectedNode.traffic_id))"
            >
              <ExternalLink class="h-3.5 w-3.5" />
              <span>查看关联原始流量</span>
            </Button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
