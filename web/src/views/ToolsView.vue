<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Check,
  ChevronRight,
  Code2,
  Copy,
  RefreshCw,
  Search,
  Wrench,
  X,
} from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Drawer from '@/components/ui/Drawer.vue'
import Input from '@/components/ui/Input.vue'
import { listTools, updateTool } from '@/api/client'
import type { ToolSpec } from '@/api/types'
import { getToolCategoryLabel, sortToolCategories } from '@/lib/toolCategories'

type ReadOnlyFilter = 'all' | 'readonly' | 'mutating'

const loading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')
const tools = ref<ToolSpec[]>([])
const keyword = ref('')
const categoryFilter = ref('all')
const readOnlyFilter = ref<ReadOnlyFilter>('all')
const togglingName = ref<string | null>(null)

const selectedToolName = ref<string | null>(null)
const copiedSchema = ref(false)
let copyTimer: ReturnType<typeof setTimeout> | null = null

const selectedTool = computed<ToolSpec | null>(() => {
  if (!selectedToolName.value) return null
  return tools.value.find((t) => t.name === selectedToolName.value) ?? null
})

const enabledCount = computed(() => tools.value.filter((t) => t.enabled).length)

const categories = computed(() => {
  const set = new Set<string>()
  for (const t of tools.value) {
    if (t.category) set.add(t.category)
  }
  return sortToolCategories(Array.from(set))
})

const categoryCounts = computed<Record<string, number>>(() => {
  const counts: Record<string, number> = {}
  for (const t of tools.value) {
    if (!t.category) continue
    counts[t.category] = (counts[t.category] || 0) + 1
  }
  return counts
})

const filteredTools = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return tools.value.filter((t) => {
    if (categoryFilter.value !== 'all' && t.category !== categoryFilter.value) return false
    if (readOnlyFilter.value === 'readonly' && !t.read_only) return false
    if (readOnlyFilter.value === 'mutating' && Boolean(t.read_only)) return false
    if (!kw) return true
    const catLabel = getToolCategoryLabel(t.category).toLowerCase()
    return (
      t.name.toLowerCase().includes(kw) ||
      (t.display_name || '').toLowerCase().includes(kw) ||
      (t.description || '').toLowerCase().includes(kw) ||
      catLabel.includes(kw)
    )
  })
})

const hasActiveFilters = computed(
  () => categoryFilter.value !== 'all' || readOnlyFilter.value !== 'all' || keyword.value.trim() !== '',
)

async function loadTools() {
  loading.value = true
  errorMsg.value = ''
  try {
    tools.value = await listTools()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载工具列表失败'
  } finally {
    loading.value = false
  }
}

function clearFilters() {
  categoryFilter.value = 'all'
  readOnlyFilter.value = 'all'
  keyword.value = ''
}

function openInspector(tool: ToolSpec) {
  selectedToolName.value = tool.name
  copiedSchema.value = false
}

function closeInspector() {
  selectedToolName.value = null
  copiedSchema.value = false
}

function formatSchema(schema?: Record<string, unknown> | string): string {
  if (!schema) return '{}'
  if (typeof schema === 'string') {
    try {
      return JSON.stringify(JSON.parse(schema), null, 2)
    } catch {
      return schema
    }
  }
  return JSON.stringify(schema, null, 2)
}

async function copySelectedSchema() {
  if (!selectedTool.value) return
  const text = formatSchema(selectedTool.value.parameters_schema)
  try {
    await navigator.clipboard.writeText(text)
    copiedSchema.value = true
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      copiedSchema.value = false
    }, 2000)
  } catch {
    errorMsg.value = '复制 Schema 失败，请手动复制'
  }
}

async function handleToggle(tool: ToolSpec) {
  if (togglingName.value === tool.name) return
  togglingName.value = tool.name
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const updated = await updateTool(tool.name, { enabled: !tool.enabled })
    tools.value = tools.value.map((t) => (t.name === tool.name ? { ...t, enabled: updated.enabled } : t))
    feedbackMsg.value = `工具「${tool.display_name || tool.name}」已${updated.enabled ? '启用' : '禁用'}`
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '更新工具状态失败'
  } finally {
    togglingName.value = null
  }
}

onMounted(() => {
  loadTools()
})
</script>

<template>
  <div class="space-y-4">
    <!-- 单行紧凑标题栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex min-w-0 items-center gap-3">
        <div class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-cyan-500/30 bg-cyan-500/10 text-cyan-400">
          <Wrench class="h-4 w-4" />
        </div>
        <div class="min-w-0">
          <div class="flex items-center gap-2.5">
            <h1 class="text-lg font-semibold tracking-tight text-slate-100">红队探测工具列表</h1>
            <Badge variant="cyan" class="font-mono-code text-[11px] tabular-nums">
              已启用 {{ enabledCount }} / {{ tools.length }}
            </Badge>
          </div>
          <p class="truncate text-xs text-slate-400">
            集中管理探测工具的启停状态、并发属性与参数 Schema，点击任意行展开右侧详情抽屉
          </p>
        </div>
      </div>

      <Button variant="outline" size="sm" :disabled="loading" @click="loadTools">
        <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
        <span>刷新</span>
      </Button>
    </div>

    <!-- 反馈提示条 -->
    <div
      v-if="errorMsg"
      class="flex items-center justify-between gap-2 rounded-lg border border-red-500/40 bg-red-500/10 px-3.5 py-2 text-xs text-red-300"
    >
      <span>{{ errorMsg }}</span>
      <button
        type="button"
        class="rounded p-0.5 text-red-300/80 hover:bg-red-500/20 hover:text-red-200 cursor-pointer"
        aria-label="关闭错误提示"
        @click="errorMsg = ''"
      >
        <X class="h-3.5 w-3.5" />
      </button>
    </div>
    <div
      v-if="feedbackMsg"
      class="flex items-center justify-between gap-2 rounded-lg border border-emerald-500/40 bg-emerald-500/10 px-3.5 py-2 text-xs text-emerald-300"
    >
      <span>{{ feedbackMsg }}</span>
      <button
        type="button"
        class="rounded p-0.5 text-emerald-300/80 hover:bg-emerald-500/20 hover:text-emerald-200 cursor-pointer"
        aria-label="关闭反馈提示"
        @click="feedbackMsg = ''"
      >
        <X class="h-3.5 w-3.5" />
      </button>
    </div>

    <!-- 单行筛选工具栏 -->
    <div class="flex flex-wrap items-center justify-between gap-2.5 rounded-xl border border-[#1E293B] bg-[#0F172A]/70 px-3 py-2.5">
      <!-- 分类筛选胶囊 -->
      <div class="flex flex-wrap items-center gap-1">
        <button
          type="button"
          class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs font-medium transition-colors duration-150 cursor-pointer"
          :class="
            categoryFilter === 'all'
              ? 'border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
              : 'border-transparent text-slate-400 hover:bg-[#1E293B]/70 hover:text-slate-200'
          "
          @click="categoryFilter = 'all'"
        >
          <span>全部</span>
          <span class="font-mono-code text-[10px] opacity-75 tabular-nums">{{ tools.length }}</span>
        </button>

        <button
          v-for="cat in categories"
          :key="cat"
          type="button"
          class="inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs font-medium transition-colors duration-150 cursor-pointer"
          :class="
            categoryFilter === cat
              ? 'border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
              : 'border-transparent text-slate-400 hover:bg-[#1E293B]/70 hover:text-slate-200'
          "
          @click="categoryFilter = cat"
        >
          <span>{{ getToolCategoryLabel(cat) }}</span>
          <span class="font-mono-code text-[10px] opacity-75 tabular-nums">{{ categoryCounts[cat] || 0 }}</span>
        </button>
      </div>

      <!-- 并发属性切换 + 搜索框 -->
      <div class="flex flex-wrap items-center gap-2">
        <div class="inline-flex items-center rounded-lg border border-[#1E293B] bg-[#020617] p-0.5 text-xs">
          <button
            v-for="opt in [
              { id: 'all', label: '全部' },
              { id: 'readonly', label: '只读' },
              { id: 'mutating', label: '变更' },
            ] as const"
            :key="opt.id"
            type="button"
            class="rounded-md px-2.5 py-1 font-medium transition-colors duration-150 cursor-pointer"
            :class="
              readOnlyFilter === opt.id
                ? 'bg-[#1E293B] text-cyan-300'
                : 'text-slate-400 hover:text-slate-200'
            "
            @click="readOnlyFilter = opt.id"
          >
            {{ opt.label }}
          </button>
        </div>

        <div class="relative w-56">
          <Search class="pointer-events-none absolute top-2.5 left-2.5 h-3.5 w-3.5 text-slate-500" />
          <Input
            v-model="keyword"
            placeholder="搜索名称、标识符或说明..."
            class="h-8 pl-8 pr-7 text-xs"
          />
          <button
            v-if="keyword"
            type="button"
            class="absolute top-2 right-2 rounded p-0.5 text-slate-500 hover:text-slate-200 cursor-pointer"
            aria-label="清空搜索"
            @click="keyword = ''"
          >
            <X class="h-3 w-3" />
          </button>
        </div>
      </div>
    </div>

    <!-- 高密度数据表 -->
    <div class="overflow-hidden rounded-xl border border-[#1E293B] bg-[#0F172A]/60">
      <div class="overflow-x-auto">
        <table class="w-full min-w-[780px] border-collapse text-left">
          <thead>
            <tr class="border-b border-[#1E293B] bg-[#020617]/75 text-[11px] font-medium tracking-wider text-slate-400">
              <th class="py-2.5 pr-3 pl-4">工具名称 / 标识符</th>
              <th class="w-28 px-3 py-2.5">分类</th>
              <th class="w-28 px-3 py-2.5">并发属性</th>
              <th class="w-24 px-3 py-2.5 text-right">调用次数</th>
              <th class="w-24 px-3 py-2.5 text-center">状态开关</th>
              <th class="w-14 py-2.5 pr-4 pl-2 text-right">详情</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-[#1E293B]/80 text-xs">
            <tr v-if="!filteredTools.length && !loading">
              <td colspan="6" class="px-4 py-12 text-center text-slate-500">
                <div class="space-y-2">
                  <p>{{ hasActiveFilters ? '当前筛选条件下未找到匹配的工具' : '暂无已注册的探测工具' }}</p>
                  <Button v-if="hasActiveFilters" variant="outline" size="sm" @click="clearFilters">
                    清除筛选条件
                  </Button>
                </div>
              </td>
            </tr>

            <tr
              v-for="tool in filteredTools"
              :key="tool.name"
              tabindex="0"
              class="group transition-colors duration-150 cursor-pointer"
              :class="[
                selectedToolName === tool.name
                  ? 'bg-cyan-500/10'
                  : 'hover:bg-[#1E293B]/45',
                !tool.enabled && 'opacity-60',
              ]"
              @click="openInspector(tool)"
              @keydown.enter.prevent="openInspector(tool)"
            >
              <!-- 工具名称 / 标识符 + 单行截断说明 -->
              <td class="max-w-md py-2.5 pr-3 pl-4">
                <div class="flex items-center gap-2">
                  <span class="truncate text-[13px] font-medium text-slate-100 group-hover:text-cyan-200 transition-colors">
                    {{ tool.display_name || tool.name }}
                  </span>
                  <span class="shrink-0 font-mono-code text-[11px] text-cyan-400/85">
                    {{ tool.name }}
                  </span>
                </div>
                <p class="mt-0.5 truncate text-[11px] text-slate-400">
                  {{ tool.description || '暂无说明' }}
                </p>
              </td>

              <!-- 分类 -->
              <td class="px-3 py-2.5 whitespace-nowrap">
                <Badge variant="slate" class="text-[11px]">
                  {{ getToolCategoryLabel(tool.category) }}
                </Badge>
              </td>

              <!-- 并发属性 -->
              <td class="px-3 py-2.5 whitespace-nowrap">
                <Badge :variant="tool.read_only ? 'cyan' : 'slate'" class="text-[11px]">
                  {{ tool.read_only ? '只读并发' : '变更串行' }}
                </Badge>
              </td>

              <!-- 调用次数 -->
              <td class="px-3 py-2.5 text-right font-mono-code text-slate-300 tabular-nums whitespace-nowrap">
                {{ tool.call_count ?? 0 }}
              </td>

              <!-- 状态开关 -->
              <td class="px-3 py-2.5 text-center whitespace-nowrap">
                <button
                  type="button"
                  role="switch"
                  :aria-checked="tool.enabled"
                  :aria-label="`${tool.enabled ? '禁用' : '启用'} ${tool.display_name || tool.name}`"
                  :disabled="togglingName === tool.name"
                  class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors duration-150 disabled:cursor-not-allowed disabled:opacity-50 cursor-pointer"
                  :class="
                    tool.enabled
                      ? 'border-emerald-500/60 bg-emerald-500/25'
                      : 'border-[#334155] bg-[#020617]'
                  "
                  @click.stop="handleToggle(tool)"
                >
                  <span
                    class="inline-block h-3.5 w-3.5 rounded-full transition-transform duration-150"
                    :class="tool.enabled ? 'translate-x-4 bg-emerald-300' : 'translate-x-0.5 bg-slate-500'"
                  />
                </button>
              </td>

              <!-- 详情指示箭头 -->
              <td class="py-2.5 pr-4 pl-2 text-right whitespace-nowrap">
                <ChevronRight
                  class="ml-auto h-4 w-4 text-slate-500 transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-cyan-400"
                />
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- 底部统计行 -->
      <div class="flex items-center justify-between border-t border-[#1E293B] bg-[#020617]/50 px-4 py-2 text-[11px] text-slate-500">
        <span class="tabular-nums">
          显示 {{ filteredTools.length }} / {{ tools.length }} 项工具
        </span>
        <span>点击任意工具行查看完整说明与参数 Schema</span>
      </div>
    </div>

    <!-- 右侧滑出详情抽屉 -->
    <Drawer
      :open="Boolean(selectedTool)"
      :title="selectedTool ? (selectedTool.display_name || selectedTool.name) : ''"
      :subtitle="selectedTool?.name || ''"
      max-width-class="max-w-2xl"
      @close="closeInspector"
    >
      <div v-if="selectedTool" class="space-y-5">
        <!-- 元数据条与启停开关 -->
        <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#1E293B] bg-[#0F172A]/80 px-4 py-3">
          <div class="flex flex-wrap items-center gap-2">
            <Badge variant="slate" class="text-xs">
              {{ getToolCategoryLabel(selectedTool.category) }}
            </Badge>
            <Badge :variant="selectedTool.read_only ? 'cyan' : 'slate'" class="text-xs">
              {{ selectedTool.read_only ? '只读并发' : '变更串行' }}
            </Badge>
            <Badge variant="outline" class="font-mono-code text-xs tabular-nums">
              累计调用 {{ selectedTool.call_count ?? 0 }} 次
            </Badge>
          </div>

          <div class="flex items-center gap-2.5">
            <span class="text-xs font-medium" :class="selectedTool.enabled ? 'text-emerald-300' : 'text-slate-400'">
              {{ selectedTool.enabled ? '已启用' : '已禁用' }}
            </span>
            <button
              type="button"
              role="switch"
              :aria-checked="selectedTool.enabled"
              :disabled="togglingName === selectedTool.name"
              class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors duration-150 disabled:opacity-50 cursor-pointer"
              :class="
                selectedTool.enabled
                  ? 'border-emerald-500/60 bg-emerald-500/25'
                  : 'border-[#334155] bg-[#020617]'
              "
              @click="handleToggle(selectedTool)"
            >
              <span
                class="inline-block h-3.5 w-3.5 rounded-full transition-transform duration-150"
                :class="selectedTool.enabled ? 'translate-x-4 bg-emerald-300' : 'translate-x-0.5 bg-slate-500'"
              />
            </button>
          </div>
        </div>

        <!-- 完整功能说明 -->
        <div class="space-y-1.5">
          <div class="text-xs font-medium text-slate-400">功能说明</div>
          <div class="rounded-xl border border-[#1E293B] bg-[#0F172A]/50 p-4 text-xs leading-relaxed text-slate-200 whitespace-pre-wrap">
            {{ selectedTool.description || '该工具暂无详细说明。' }}
          </div>
        </div>

        <!-- 参数 Schema -->
        <div class="space-y-2">
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-1.5 text-xs font-medium text-slate-300">
              <Code2 class="h-3.5 w-3.5 text-cyan-400" />
              <span>参数定义（JSON Schema）</span>
            </div>
            <Button variant="outline" size="sm" @click="copySelectedSchema">
              <Check v-if="copiedSchema" class="h-3.5 w-3.5 text-emerald-400" />
              <Copy v-else class="h-3.5 w-3.5" />
              <span>{{ copiedSchema ? '已复制' : '复制 Schema' }}</span>
            </Button>
          </div>

          <pre class="max-h-[460px] overflow-auto rounded-xl border border-[#1E293B] bg-[#0F172A]/70 p-4 font-mono-code text-xs leading-relaxed text-slate-200">{{
            formatSchema(selectedTool.parameters_schema)
          }}</pre>
        </div>
      </div>
    </Drawer>
  </div>
</template>
