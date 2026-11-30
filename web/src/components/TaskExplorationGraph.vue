<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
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
  Minimize2,
  RotateCcw,
  ShieldAlert,
  X,
} from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import { useTheme, type SemanticKind } from '@/lib/themes'
import type { ExplorationEdge, ExplorationNode, GraphAnchor } from '@/api/types'

const { currentTheme, graphTokens } = useTheme()

const props = defineProps<{
  nodes: ExplorationNode[]
  edges: ExplorationEdge[]
  anchors: GraphAnchor[]
  rootLabel?: string
  taskStatus?: string
}>()

const isTaskActive = computed(() => {
  const s = (props.taskStatus || '').toLowerCase().trim()
  return !s || s === 'running' || s === 'wrapping_up'
})

const emit = defineEmits<{
  openTraffic: [trafficId: string]
}>()

const { fitView } = useVueFlow()
const layoutDir = ref<'LR' | 'TB'>('LR')
const selectedNodeId = ref<string | null>(null)
const hoveredNodeId = ref<string | null>(null)
const isFullscreen = ref(false)

function onFullscreenKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && isFullscreen.value) {
    isFullscreen.value = false
  }
}

watch(isFullscreen, async (fs) => {
  if (fs) {
    window.addEventListener('keydown', onFullscreenKeydown)
  } else {
    window.removeEventListener('keydown', onFullscreenKeydown)
  }
  await nextTick()
  window.setTimeout(() => fitView({ padding: 0.16, duration: 220 }), 80)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onFullscreenKeydown)
})

type PrunedKind = SemanticKind

interface KindVisual {
  label: string
  accent: string
  border: string
  bg: string
  text: string
  badgeClass: string
}

const KIND_LABELS: Record<PrunedKind, string> = {
  root: '任务起点',
  intent: '探索意图',
  hint: '人工提示',
  fact: '关键事实',
  finding: '确认短板',
  goal: '已证目标',
}

const kindStyle = computed<Record<PrunedKind, KindVisual>>(() => {
  const sem = currentTheme.value.semantic
  const surface = currentTheme.value.chart.surface
  const make = (k: PrunedKind): KindVisual => ({
    label: KIND_LABELS[k],
    accent: sem[k].accent,
    border: sem[k].border,
    bg: surface,
    text: sem[k].text,
    badgeClass: `gp-kind-badge gp-kind-${k}`,
  })
  return {
    root: make('root'),
    intent: make('intent'),
    hint: make('hint'),
    fact: make('fact'),
    finding: make('finding'),
    goal: make('goal'),
  }
})

function normalizeNodeKind(node: ExplorationNode): string {
  return String(node.kind || node.data?.kind || '').toLowerCase().trim()
}

function isGoalProven(node: ExplorationNode): boolean {
  const s = String(node.status || node.data?.status || '').toLowerCase().trim()
  return s === 'proven' || s === 'completed' || s === 'done'
}

function isIntentRunning(node: ExplorationNode | null): boolean {
  if (!node || !isTaskActive.value) return false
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

// hover 预览或点击锁定后，计算上下游完整因果链路（用于高亮路径、淡化无关节点与边）
const focusNodeId = computed<string | null>(() => hoveredNodeId.value || selectedNodeId.value)

const highlightedPath = computed<{ nodes: Set<string>; edges: Set<string> } | null>(() => {
  const focus = focusNodeId.value
  if (!focus) return null
  const nodeSet = new Set<string>([focus])
  const edgeSet = new Set<string>()
  const edges = prunedGraph.value.edges

  // 向上溯源
  const upQueue = [focus]
  const upVisited = new Set<string>([focus])
  while (upQueue.length) {
    const cur = upQueue.shift()!
    for (const e of edges) {
      if (e.target === cur) {
        edgeSet.add(e.id)
        nodeSet.add(e.source)
        if (!upVisited.has(e.source)) {
          upVisited.add(e.source)
          upQueue.push(e.source)
        }
      }
    }
  }
  // 向下追踪
  const downQueue = [focus]
  const downVisited = new Set<string>([focus])
  while (downQueue.length) {
    const cur = downQueue.shift()!
    for (const e of edges) {
      if (e.source === cur) {
        edgeSet.add(e.id)
        nodeSet.add(e.target)
        if (!downVisited.has(e.target)) {
          downVisited.add(e.target)
          downQueue.push(e.target)
        }
      }
    }
  }
  return { nodes: nodeSet, edges: edgeSet }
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

  const gt = graphTokens.value
  const hl = highlightedPath.value
  const kindById = new Map<string, PrunedKind>()
  for (const item of prunedGraph.value.nodes) {
    kindById.set(item.id, item.kind)
  }

  const nodes: Node[] = prunedGraph.value.nodes.map((item) => {
    const pos = g.node(item.id)
    const dimmed = hl !== null && !hl.nodes.has(item.id)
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
        status:
          !isTaskActive.value &&
          (item.raw?.status === 'running' || item.raw?.status === 'in_progress')
            ? 'cancelled'
            : item.raw?.status || '',
        running: runningNodeIds.has(item.id),
        raw: item.raw,
        dimmed,
        selected: selectedNodeId.value === item.id,
        hovered: hoveredNodeId.value === item.id,
      },
    }
  })

  const edges: Edge[] = prunedGraph.value.edges.map((e) => {
    const active = hl === null || hl.edges.has(e.id)
    const targetKind = kindById.get(e.target)
    const isRunningEdge = runningNodeIds.has(e.target)
    const isProve = e.relation === 'proves' || targetKind === 'goal'
    const isFinding = targetKind === 'finding'
    const isYield = e.relation === 'yields' || targetKind === 'fact'
    const isHint = e.relation === 'starts' || targetKind === 'hint'

    let stroke = gt.edgeDefault
    let baseWidth = gt.widthDefault
    let dashArray: string | undefined

    if (!active) {
      stroke = gt.edgeDimmed
      baseWidth = 1.2
    } else if (isRunningEdge) {
      stroke = gt.edgeRunning
      baseWidth = gt.widthEmphasis
    } else if (isFinding) {
      stroke = gt.edgeFinding
      baseWidth = gt.widthEmphasis
    } else if (isProve) {
      stroke = gt.edgeProve
      baseWidth = gt.widthEmphasis
    } else if (isYield) {
      stroke = gt.edgeTested
      baseWidth = gt.widthDomain
    } else if (isHint) {
      stroke = gt.edgeHint
      baseWidth = gt.widthDefault
      dashArray = '6 4'
    }

    const strokeWidth = active && hl !== null ? Number((baseWidth + 0.6).toFixed(1)) : baseWidth
    const opacity = active ? (hl !== null ? 1 : gt.edgeOpacity) : gt.edgeDimOpacity

    return {
      id: e.id,
      source: e.source,
      target: e.target,
      type: 'default',
      animated: isRunningEdge && active,
      markerEnd: {
        type: MarkerType.ArrowClosed,
        width: 18,
        height: 18,
        color: stroke,
      },
      style: {
        stroke,
        strokeWidth,
        strokeDasharray: dashArray,
        opacity,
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

function onNodeMouseEnter(payload: { node: Node }) {
  hoveredNodeId.value = payload.node.id
}

function onNodeMouseLeave(payload: { node: Node }) {
  if (hoveredNodeId.value === payload.node.id) {
    hoveredNodeId.value = null
  }
}

function toggleLayout() {
  layoutDir.value = layoutDir.value === 'LR' ? 'TB' : 'LR'
  window.setTimeout(() => fitView({ padding: 0.18, duration: 260 }), 40)
}
</script>

<template>
  <div
    :class="
      isFullscreen
        ? 'fixed inset-0 z-[60] flex flex-col gap-3 bg-[#F3F4F6] p-4'
        : 'space-y-3'
    "
  >
    <!-- 顶部精简图例与布局工具栏 -->
    <div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-neutral-200/90 bg-white px-3.5 py-2.5 shadow-[0_1px_2px_rgba(9,9,11,0.05)]">
      <div class="flex flex-wrap items-center gap-2.5 text-xs">
        <span class="font-semibold text-neutral-900">裁剪因果链路</span>
        <span class="text-neutral-300">|</span>
        <span class="inline-flex items-center gap-1.5 font-medium" :style="{ color: kindStyle.root.text }">
          <span class="h-2.5 w-2.5 rounded-full" :style="{ backgroundColor: kindStyle.root.accent }" />起点
        </span>
        <span class="inline-flex items-center gap-1.5 font-medium" :style="{ color: kindStyle.intent.text }">
          <span class="h-2.5 w-2.5 rounded-full" :style="{ backgroundColor: kindStyle.intent.accent }" />意图 ({{ kindCounts.intent }})
        </span>
        <span class="inline-flex items-center gap-1.5 font-medium" :style="{ color: kindStyle.hint.text }">
          <span class="h-2.5 w-2.5 rounded-full" :style="{ backgroundColor: kindStyle.hint.accent }" />提示 ({{ kindCounts.hint }})
        </span>
        <span class="inline-flex items-center gap-1.5 font-medium" :style="{ color: kindStyle.fact.text }">
          <span class="h-2.5 w-2.5 rounded-full" :style="{ backgroundColor: kindStyle.fact.accent }" />事实 ({{ kindCounts.fact }})
        </span>
        <span class="inline-flex items-center gap-1.5 font-medium" :style="{ color: kindStyle.finding.text }">
          <span class="h-2.5 w-2.5 rounded-full" :style="{ backgroundColor: kindStyle.finding.accent }" />短板 ({{ kindCounts.finding }})
        </span>
        <span class="inline-flex items-center gap-1.5 font-medium" :style="{ color: kindStyle.goal.text }">
          <span class="h-2.5 w-2.5 rounded-full" :style="{ backgroundColor: kindStyle.goal.accent }" />已证目标 ({{ kindCounts.goal }})
        </span>
      </div>

      <div class="flex items-center gap-1.5">
        <Button
          v-if="selectedNodeId"
          variant="ghost"
          size="sm"
          class="h-7 px-2 text-[11px] text-neutral-600"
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
          class="h-7 px-2 text-xs"
          title="重置并自适应居中"
          @click="fitView({ padding: 0.18, duration: 250 })"
        >
          <RotateCcw class="h-3.5 w-3.5" />
        </Button>
        <Button
          variant="outline"
          size="sm"
          class="h-7 px-2.5 text-xs"
          :title="isFullscreen ? '退出全屏 (Esc)' : '全屏查看'"
          @click="isFullscreen = !isFullscreen"
        >
          <Minimize2 v-if="isFullscreen" class="h-3.5 w-3.5" />
          <Maximize2 v-else class="h-3.5 w-3.5" />
          <span>{{ isFullscreen ? '退出全屏' : '全屏' }}</span>
        </Button>
      </div>
    </div>

    <!-- 主画布 + 右侧节点详情面板 -->
    <div
      class="grid grid-cols-1 gap-4 lg:grid-cols-12"
      :class="isFullscreen && 'min-h-0 flex-1'"
    >
      <div
        class="relative overflow-hidden rounded-xl border border-neutral-200/90 shadow-[0_1px_2px_rgba(9,9,11,0.05)]"
        :class="[
          selectedNode ? 'lg:col-span-8' : 'lg:col-span-12',
          isFullscreen ? 'h-full min-h-0' : 'h-[560px]',
        ]"
        :style="{ backgroundColor: graphTokens.bg }"
      >
        <div
          v-if="prunedGraph.nodes.length <= 1"
          class="flex h-full flex-col items-center justify-center p-6 text-center"
        >
          <GitBranch class="mb-3 h-9 w-9 text-neutral-400" />
          <div class="text-sm font-medium text-neutral-900">等待因果探索节点生成</div>
          <p class="mt-1 max-w-md text-xs text-neutral-500">
            任务启动后，将在此自动绘制精简的「起点 → 意图 / 提示 → 事实 → 短板 → 已证目标」分层 DAG，悬停预览或点击锁定高亮完整因果链。
          </p>
        </div>

        <VueFlow
          v-else
          :nodes="layouted.nodes"
          :edges="layouted.edges"
          :fit-view-on-init="true"
          :min-zoom="0.25"
          :max-zoom="1.8"
          class="exploration-flow h-full w-full"
          @node-click="onNodeClick"
          @node-mouse-enter="onNodeMouseEnter"
          @node-mouse-leave="onNodeMouseLeave"
          @pane-click="selectedNodeId = null"
        >
          <Background :pattern-color="graphTokens.gridDot" :gap="22" :size="1.2" />
          <Controls position="bottom-left" />

          <!-- 自定义高对比主题感知卡片节点 -->
          <template #node-causal="{ data }">
            <div
              class="group relative w-[240px] rounded-xl border px-3 py-2.5 transition-all duration-150"
              :style="{
                backgroundColor: kindStyle[data.kind as PrunedKind]?.bg ?? graphTokens.surface,
                borderWidth: data.selected || data.hovered ? '1.5px' : '1px',
                borderColor:
                  data.selected || data.hovered
                    ? kindStyle[data.kind as PrunedKind]?.accent
                    : kindStyle[data.kind as PrunedKind]?.border,
                opacity: data.dimmed ? Math.min(0.32, graphTokens.edgeDimOpacity + 0.08) : 1,
                boxShadow: data.selected
                  ? `0 0 0 2px ${kindStyle[data.kind as PrunedKind]?.accent}55, 0 8px 20px rgba(9,9,11,0.18)`
                  : data.hovered
                    ? `0 0 0 1.5px ${kindStyle[data.kind as PrunedKind]?.accent}40, 0 4px 12px rgba(9,9,11,0.12)`
                    : '0 1px 3px rgba(9,9,11,0.08)',
              }"
            >
              <!-- 左侧语义强调条 -->
              <span
                class="absolute bottom-2 left-0 top-2 w-[3px] rounded-r-full"
                :style="{ backgroundColor: kindStyle[data.kind as PrunedKind]?.accent }"
              />

              <Handle
                type="target"
                :position="layoutDir === 'LR' ? Position.Left : Position.Top"
                class="!h-2.5 !w-2.5 !border-[1.5px]"
              />

              <div class="flex items-center justify-between gap-1.5">
                <span
                  class="inline-flex items-center gap-1 text-xs font-semibold tracking-wide"
                  :style="{ color: kindStyle[data.kind as PrunedKind]?.text }"
                >
                  <Flag v-if="data.kind === 'root'" class="h-3 w-3" />
                  <Compass v-else-if="data.kind === 'intent'" class="h-3 w-3" />
                  <MessageSquarePlus v-else-if="data.kind === 'hint'" class="h-3 w-3" />
                  <Lightbulb v-else-if="data.kind === 'fact'" class="h-3 w-3" />
                  <ShieldAlert v-else-if="data.kind === 'finding'" class="h-3 w-3" />
                  <CheckCircle2 v-else class="h-3 w-3" />
                  <span>{{ kindStyle[data.kind as PrunedKind]?.label }}</span>
                </span>
                <span
                  v-if="data.running"
                  class="inline-flex items-center gap-1 rounded bg-neutral-950 px-1.5 py-0.5 font-mono-code text-[9px] text-white"
                >
                  <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-400" />
                  运行中
                </span>
                <span
                  v-else-if="data.status"
                  class="rounded border border-neutral-200 bg-neutral-100 px-1.5 py-0.5 font-mono-code text-[9px] text-neutral-600"
                >
                  {{ data.status }}
                </span>
              </div>

              <div class="mt-1.5 line-clamp-2 text-xs font-medium leading-snug text-neutral-950">
                {{ data.label }}
              </div>

              <Handle
                type="source"
                :position="layoutDir === 'LR' ? Position.Right : Position.Bottom"
                class="!h-2.5 !w-2.5 !border-[1.5px]"
              />
            </div>
          </template>
        </VueFlow>
      </div>

      <!-- 右侧节点详情抽屉卡（点击节点后展开） -->
      <div
        v-if="selectedNode"
        class="flex flex-col rounded-xl border border-neutral-200/90 bg-white p-4 shadow-[0_1px_2px_rgba(9,9,11,0.05)] lg:col-span-4"
        :class="isFullscreen ? 'h-full min-h-0' : 'h-[560px]'"
      >
        <div class="flex items-center justify-between border-b border-neutral-200 pb-3">
          <div class="flex items-center gap-2">
            <Info class="h-4 w-4 text-neutral-700" />
            <span class="text-sm font-semibold text-neutral-950">节点详情</span>
          </div>
          <Button variant="ghost" size="sm" class="h-7 w-7 p-0" @click="selectedNodeId = null">
            <X class="h-4 w-4" />
          </Button>
        </div>

        <div class="mt-3 flex-1 space-y-3.5 overflow-y-auto pr-1 text-xs">
          <div class="space-y-1.5">
            <div class="flex flex-wrap items-center gap-1.5">
              <span :class="kindStyle[normalizeNodeKind(selectedNode) as PrunedKind]?.badgeClass ?? 'gp-kind-badge gp-kind-root'">
                {{ kindStyle[normalizeNodeKind(selectedNode) as PrunedKind]?.label ?? selectedNode.kind }}
              </span>
              <Badge v-if="selectedNode.status" variant="slate" class="font-mono-code">
                {{ selectedNode.status }}
              </Badge>
            </div>
            <div class="text-sm font-semibold leading-snug text-neutral-950">
              {{ selectedNode.label }}
            </div>
            <div class="font-mono-code text-[10px] text-neutral-500">ID: {{ selectedNode.id }}</div>
          </div>

          <div
            v-if="selectedNode.summary"
            class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 leading-relaxed text-neutral-800 whitespace-pre-wrap"
          >
            {{ selectedNode.summary }}
          </div>

          <div v-if="relatedAnchors.length" class="space-y-1.5">
            <div class="flex items-center gap-1.5 text-[11px] font-medium text-neutral-600">
              <Link2 class="h-3.5 w-3.5 text-neutral-700" />
              <span>关联资产锚点（{{ relatedAnchors.length }}）</span>
            </div>
            <div
              v-for="anc in relatedAnchors"
              :key="`${anc.node_id}-${anc.asset_id}`"
              class="rounded-lg border border-neutral-200 bg-neutral-50 px-2.5 py-1.5 font-mono-code text-[11px] text-neutral-900"
            >
              {{ anc.label || anc.asset_id }}
            </div>
          </div>

          <div v-if="selectedNode.metadata?.traffic_id || selectedNode.traffic_id">
            <Button
              variant="primary"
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

<style scoped>
.exploration-flow :deep(.vue-flow__controls) {
  overflow: hidden;
  border: 1px solid var(--gp-border);
  border-radius: 0.5rem;
  background: var(--gp-surface);
  box-shadow: var(--gp-card-shadow);
}

.exploration-flow :deep(.vue-flow__controls-button) {
  border-bottom: 1px solid var(--gp-border);
  background: var(--gp-surface);
  color: var(--gp-ink-secondary);
  fill: var(--gp-ink-secondary);
}

.exploration-flow :deep(.vue-flow__controls-button:last-child) {
  border-bottom: 0;
}

.exploration-flow :deep(.vue-flow__controls-button:hover) {
  background: var(--gp-surface-hover);
  color: var(--gp-ink);
  fill: var(--gp-ink);
}

.exploration-flow :deep(.vue-flow__minimap) {
  border: 1px solid var(--gp-border);
  border-radius: 0.5rem;
  background: var(--gp-surface);
}
</style>
