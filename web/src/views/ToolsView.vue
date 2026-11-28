<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ChevronDown, ChevronUp, Code2, RefreshCw, Search, Wrench } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import { listTools, updateTool } from '@/api/client'
import type { ToolSpec } from '@/api/types'

const loading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')
const tools = ref<ToolSpec[]>([])
const keyword = ref('')
const categoryFilter = ref('all')
const togglingName = ref<string | null>(null)
const expandedSchemas = ref<Record<string, boolean>>({})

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

const categories = computed(() => {
  const set = new Set<string>()
  for (const t of tools.value) {
    if (t.category) set.add(t.category)
  }
  return Array.from(set)
})

const filteredTools = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  return tools.value.filter((t) => {
    if (categoryFilter.value !== 'all' && t.category !== categoryFilter.value) return false
    if (!kw) return true
    return (
      t.name.toLowerCase().includes(kw) ||
      (t.display_name || '').toLowerCase().includes(kw) ||
      (t.description || '').toLowerCase().includes(kw)
    )
  })
})

function toggleSchema(name: string) {
  expandedSchemas.value = {
    ...expandedSchemas.value,
    [name]: !expandedSchemas.value[name],
  }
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

async function handleToggle(tool: ToolSpec) {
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
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">红队探测工具列表</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          管理 Worker 可调用的内置注册攻防探测工具，实时查看调用次数、参数 Schema 与启停状态
        </p>
      </div>
      <div class="flex items-center gap-2">
        <Badge variant="cyan">
          已启用 {{ tools.filter((t) => t.enabled).length }} / {{ tools.length }}
        </Badge>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadTools">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
      </div>
    </div>

    <div
      v-if="errorMsg"
      class="rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-3 text-xs text-red-300"
    >
      {{ errorMsg }}
    </div>
    <div
      v-if="feedbackMsg"
      class="rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-3 text-xs text-emerald-300"
    >
      {{ feedbackMsg }}
    </div>

    <!-- 筛选栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          type="button"
          class="rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
          :class="
            categoryFilter === 'all'
              ? 'border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
              : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:text-slate-200'
          "
          @click="categoryFilter = 'all'"
        >
          全部分类 ({{ tools.length }})
        </button>
        <button
          v-for="cat in categories"
          :key="cat"
          type="button"
          class="rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer"
          :class="
            categoryFilter === cat
              ? 'border-cyan-500/40 bg-cyan-500/15 text-cyan-300'
              : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:text-slate-200'
          "
          @click="categoryFilter = cat"
        >
          {{ cat }}
        </button>
      </div>

      <div class="relative w-full sm:w-64">
        <Search class="pointer-events-none absolute top-2.5 left-3 h-3.5 w-3.5 text-slate-500" />
        <Input v-model="keyword" placeholder="搜索工具名称或说明..." class="pl-8" />
      </div>
    </div>

    <!-- 工具卡片列表 -->
    <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
      <Card
        v-for="tool in filteredTools"
        :key="tool.name"
        class="space-y-3 transition-colors"
        :class="!tool.enabled ? 'opacity-65' : 'hover:border-cyan-500/35'"
      >
        <div class="flex items-start justify-between gap-3">
          <div class="min-w-0 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <Wrench class="h-4 w-4 shrink-0 text-cyan-400" />
              <span class="text-sm font-semibold text-slate-100">{{ tool.display_name || tool.name }}</span>
              <Badge variant="slate" class="text-[10px]">{{ tool.category || '内置工具' }}</Badge>
            </div>
            <div class="font-mono-code text-[11px] text-cyan-400/90">{{ tool.name }}</div>
          </div>

          <!-- 实时启停开关 -->
          <div class="flex shrink-0 items-center gap-2.5">
            <Badge variant="outline" class="font-mono-code text-[10px]">
              调用 {{ tool.call_count ?? 0 }} 次
            </Badge>
            <button
              type="button"
              role="switch"
              :aria-checked="tool.enabled"
              :disabled="togglingName === tool.name"
              class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors cursor-pointer"
              :class="
                tool.enabled
                  ? 'border-emerald-500/60 bg-emerald-500/30'
                  : 'border-[#334155] bg-[#020617]'
              "
              @click="handleToggle(tool)"
            >
              <span
                class="inline-block h-3.5 w-3.5 rounded-full transition-transform"
                :class="tool.enabled ? 'translate-x-4 bg-emerald-300' : 'translate-x-0.5 bg-slate-500'"
              />
            </button>
          </div>
        </div>

        <p class="text-xs leading-relaxed text-slate-300">{{ tool.description }}</p>

        <!-- 参数 Schema 折叠预览 -->
        <div class="border-t border-[#1E293B] pt-2.5">
          <button
            type="button"
            class="inline-flex items-center gap-1.5 text-[11px] text-slate-400 hover:text-cyan-300 cursor-pointer"
            @click="toggleSchema(tool.name)"
          >
            <Code2 class="h-3.5 w-3.5" />
            <span>{{ expandedSchemas[tool.name] ? '收起参数 Schema' : '查看参数 Schema' }}</span>
            <ChevronUp v-if="expandedSchemas[tool.name]" class="h-3.5 w-3.5" />
            <ChevronDown v-else class="h-3.5 w-3.5" />
          </button>

          <pre
            v-if="expandedSchemas[tool.name]"
            class="mt-2 max-h-56 overflow-auto rounded-lg border border-[#1E293B] bg-[#020617] p-2.5 font-mono-code text-[11px] text-slate-300"
          >{{ formatSchema(tool.parameters_schema) }}</pre>
        </div>
      </Card>
    </div>
  </div>
</template>
