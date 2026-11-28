<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { VueFlow, type Edge, type Node } from '@vue-flow/core'
import { Background } from '@vue-flow/background'
import { Controls } from '@vue-flow/controls'
import { List, Network, RefreshCw, Search, Upload } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Table from '@/components/ui/Table.vue'
import ImportAssetsModal from '@/components/ImportAssetsModal.vue'
import { getAssetGraph } from '@/api/client'
import type { AssetEdge, AssetNode, ImportAssetResult } from '@/api/types'

const viewMode = ref<'graph' | 'list'>('graph')
const loading = ref(false)
const importOpen = ref(false)
const keyword = ref('')
const kindFilter = ref('all')
const feedbackMsg = ref('')

const nodes = ref<AssetNode[]>([])
const edges = ref<AssetEdge[]>([])
const selectedNodeId = ref<string | null>(null)

const ASSET_KIND_META: Record<
  string,
  { label: string; border: string; bg: string; badge: 'cyan' | 'emerald' | 'amber' | 'coral' | 'slate'; rank: number }
> = {
  entry_point: {
    label: '注册入口',
    border: '#06B6D4',
    bg: 'rgba(6, 182, 212, 0.14)',
    badge: 'cyan',
    rank: 0,
  },
  endpoint: {
    label: '注册接口',
    border: '#38BDF8',
    bg: 'rgba(56, 189, 248, 0.12)',
    badge: 'cyan',
    rank: 1,
  },
  auth_method: {
    label: '验证方式',
    border: '#F59E0B',
    bg: 'rgba(245, 158, 11, 0.13)',
    badge: 'amber',
    rank: 2,
  },
  defense_control: {
    label: '防护组件',
    border: '#10B981',
    bg: 'rgba(16, 185, 129, 0.14)',
    badge: 'emerald',
    rank: 3,
  },
}

async function loadAssets() {
  loading.value = true
  try {
    const res = await getAssetGraph()
    nodes.value = res.nodes
    edges.value = res.edges
  } finally {
    loading.value = false
  }
}

const filteredNodes = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return nodes.value.filter((n) => {
    if (kindFilter.value !== 'all' && n.kind !== kindFilter.value) return false
    if (!kw) return true
    return (
      n.label.toLowerCase().includes(kw) ||
      (n.url || '').toLowerCase().includes(kw) ||
      (n.auth_method || '').toLowerCase().includes(kw) ||
      (n.defense_type || '').toLowerCase().includes(kw)
    )
  })
})

const flowNodes = computed<Node[]>(() => {
  const rankCounters: Record<number, number> = {}
  return filteredNodes.value.map((node) => {
    const meta = ASSET_KIND_META[node.kind] ?? {
      label: node.kind || '资产',
      border: '#475569',
      bg: 'rgba(30, 41, 59, 0.7)',
      badge: 'slate' as const,
      rank: 1,
    }
    const idx = rankCounters[meta.rank] ?? 0
    rankCounters[meta.rank] = idx + 1

    const position = node.position ?? {
      x: meta.rank * 290 + 40,
      y: idx * 108 + 40,
    }

    const isSelected = selectedNodeId.value === node.id

    return {
      id: node.id,
      position,
      data: {
        label: `[${meta.label}] ${node.label}`,
      },
      style: {
        background: meta.bg,
        border: `${isSelected ? '2px' : '1px'} solid ${meta.border}`,
        borderRadius: '12px',
        color: '#F1F5F9',
        fontSize: '12px',
        padding: '10px 14px',
        width: '235px',
        boxShadow: isSelected ? `0 0 0 3px ${meta.border}44` : '0 8px 20px rgba(2,6,23,0.6)',
      },
    }
  })
})

const visibleNodeIds = computed(() => new Set(filteredNodes.value.map((n) => n.id)))

const flowEdges = computed<Edge[]>(() =>
  edges.value
    .filter((e) => visibleNodeIds.value.has(e.source) && visibleNodeIds.value.has(e.target))
    .map((e) => ({
      id: e.id,
      source: e.source,
      target: e.target,
      label: e.label || e.relation || '',
      style: { stroke: '#475569', strokeWidth: 1.5 },
    })),
)

const selectedNode = computed(() => nodes.value.find((n) => n.id === selectedNodeId.value) ?? null)

const summaryCounts = computed(() => ({
  entry_point: nodes.value.filter((n) => n.kind === 'entry_point').length,
  endpoint: nodes.value.filter((n) => n.kind === 'endpoint').length,
  auth_method: nodes.value.filter((n) => n.kind === 'auth_method').length,
  defense_control: nodes.value.filter((n) => n.kind === 'defense_control').length,
}))

function onImported(result: ImportAssetResult) {
  feedbackMsg.value =
    result.message ||
    `导入成功，已新增 ${result.imported_count ?? result.endpoints_added ?? 1} 项注册资产线索`
  loadAssets()
}

onMounted(() => {
  loadAssets()
})
</script>

<template>
  <div class="space-y-5">
    <!-- 顶部栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">全局注册资产图</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          汇总 AI 自主发现与手动导入的注册入口、接口、注册方式与防护组件覆盖视图
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <div class="inline-flex rounded-lg border border-[#1E293B] bg-[#020617] p-1">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-md px-3 py-1 text-xs font-medium cursor-pointer"
            :class="viewMode === 'graph' ? 'bg-[#1E293B] text-cyan-300' : 'text-slate-400 hover:text-slate-200'"
            @click="viewMode = 'graph'"
          >
            <Network class="h-3.5 w-3.5" />
            <span>资产图谱</span>
          </button>
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-md px-3 py-1 text-xs font-medium cursor-pointer"
            :class="viewMode === 'list' ? 'bg-[#1E293B] text-cyan-300' : 'text-slate-400 hover:text-slate-200'"
            @click="viewMode = 'list'"
          >
            <List class="h-3.5 w-3.5" />
            <span>列表视图</span>
          </button>
        </div>

        <Button variant="outline" size="sm" :disabled="loading" @click="loadAssets">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="importOpen = true">
          <Upload class="h-4 w-4" />
          <span>导入 HAR / cURL</span>
        </Button>
      </div>
    </div>

    <div
      v-if="feedbackMsg"
      class="rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-2.5 text-xs text-emerald-300"
    >
      {{ feedbackMsg }}
    </div>

    <!-- 分类统计与搜索 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          v-for="item in [
            { id: 'all', label: `全部资产 (${nodes.length})` },
            { id: 'entry_point', label: `注册入口 (${summaryCounts.entry_point})` },
            { id: 'endpoint', label: `注册接口 (${summaryCounts.endpoint})` },
            { id: 'auth_method', label: `验证方式 (${summaryCounts.auth_method})` },
            { id: 'defense_control', label: `防护组件 (${summaryCounts.defense_control})` },
          ]"
          :key="item.id"
          type="button"
          class="rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
          :class="
            kindFilter === item.id
              ? 'border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
              : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:text-slate-200'
          "
          @click="kindFilter = item.id"
        >
          {{ item.label }}
        </button>
      </div>

      <div class="relative w-full sm:w-72">
        <Search class="pointer-events-none absolute top-2.5 left-3 h-4 w-4 text-slate-500" />
        <Input v-model="keyword" placeholder="搜索入口、URL 或防护组件..." class="pl-9" />
      </div>
    </div>

    <!-- 图谱视图 -->
    <div v-if="viewMode === 'graph'" class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <div class="relative h-[560px] overflow-hidden rounded-xl border border-[#1E293B] bg-[#020617] lg:col-span-9">
        <div v-if="!filteredNodes.length" class="flex h-full flex-col items-center justify-center p-8 text-center">
          <Network class="mb-3 h-10 w-10 text-slate-600" />
          <div class="text-sm font-medium text-slate-300">暂无注册资产节点</div>
          <p class="mt-1 max-w-sm text-xs text-slate-500">
            运行自主探索任务或点击右上角「导入 HAR / cURL」即可构建全局注册入口与防护资产覆盖图。
          </p>
        </div>
        <VueFlow
          v-else
          :nodes="flowNodes"
          :edges="flowEdges"
          :fit-view-on-init="true"
          :min-zoom="0.3"
          :max-zoom="1.8"
          @node-click="(p) => (selectedNodeId = p.node.id)"
        >
          <Background pattern-color="#1E293B" :gap="22" />
          <Controls position="bottom-left" />
        </VueFlow>
      </div>

      <Card class="h-[560px] overflow-y-auto lg:col-span-3">
        <h3 class="border-b border-[#1E293B] pb-3 text-xs font-semibold text-slate-200">资产节点属性</h3>
        <div v-if="!selectedNode" class="py-12 text-center text-xs text-slate-500">
          点击左侧画布节点查看接口路径、认证方式与防护详情。
        </div>
        <div v-else class="mt-3 space-y-3 text-xs">
          <Badge :variant="ASSET_KIND_META[selectedNode.kind]?.badge ?? 'slate'">
            {{ ASSET_KIND_META[selectedNode.kind]?.label ?? selectedNode.kind }}
          </Badge>
          <div class="text-sm font-semibold text-slate-100">{{ selectedNode.label }}</div>
          <div v-if="selectedNode.url" class="space-y-1">
            <div class="text-[11px] text-slate-500">接口地址</div>
            <div class="break-all rounded-lg bg-[#020617] p-2 font-mono-code text-[11px] text-cyan-300">
              {{ selectedNode.method ? `${selectedNode.method} ` : '' }}{{ selectedNode.url }}
            </div>
          </div>
          <div v-if="selectedNode.auth_method" class="space-y-1">
            <div class="text-[11px] text-slate-500">验证方式</div>
            <div class="text-slate-200">{{ selectedNode.auth_method }}</div>
          </div>
          <div v-if="selectedNode.defense_type" class="space-y-1">
            <div class="text-[11px] text-slate-500">防护机制</div>
            <div class="text-emerald-300">{{ selectedNode.defense_type }}</div>
          </div>
          <div v-if="selectedNode.metadata && Object.keys(selectedNode.metadata).length" class="space-y-1">
            <div class="text-[11px] text-slate-500">元数据</div>
            <pre class="overflow-auto rounded-lg bg-[#020617] p-2 font-mono-code text-[11px] text-slate-300">{{
              JSON.stringify(selectedNode.metadata, null, 2)
            }}</pre>
          </div>
        </div>
      </Card>
    </div>

    <!-- 列表视图 -->
    <div v-else>
      <Card v-if="!filteredNodes.length" class="py-14 text-center text-xs text-slate-500">
        暂无匹配的注册资产记录。
      </Card>
      <Table v-else>
        <thead class="bg-[#0F172A] text-xs text-slate-400">
          <tr class="border-b border-[#1E293B]">
            <th class="px-4 py-3 font-medium">类型</th>
            <th class="px-4 py-3 font-medium">名称</th>
            <th class="px-4 py-3 font-medium">URL / 路径</th>
            <th class="px-4 py-3 font-medium">验证方式</th>
            <th class="px-4 py-3 font-medium">防护组件</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-[#1E293B] bg-[#020617]/70 text-xs">
          <tr v-for="node in filteredNodes" :key="node.id" class="hover:bg-[#0F172A]/70">
            <td class="px-4 py-3">
              <Badge :variant="ASSET_KIND_META[node.kind]?.badge ?? 'slate'">
                {{ ASSET_KIND_META[node.kind]?.label ?? node.kind }}
              </Badge>
            </td>
            <td class="px-4 py-3 font-medium text-slate-100">{{ node.label }}</td>
            <td class="max-w-md truncate px-4 py-3 font-mono-code text-cyan-400">
              {{ node.method ? `${node.method} ` : '' }}{{ node.url || '—' }}
            </td>
            <td class="px-4 py-3 text-slate-300">{{ node.auth_method || '—' }}</td>
            <td class="px-4 py-3 text-emerald-300">{{ node.defense_type || '—' }}</td>
          </tr>
        </tbody>
      </Table>
    </div>

    <ImportAssetsModal
      :open="importOpen"
      @close="importOpen = false"
      @imported="onImported"
    />
  </div>
</template>
