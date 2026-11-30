<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  BookOpen,
  Check,
  Plug,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  ShieldCheck,
  Wrench,
  X,
} from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import Input from '@/components/ui/Input.vue'
import PageHeader from '@/components/ui/PageHeader.vue'
import {
  listAgents,
  listLLMProfiles,
  listMCPServers,
  listSkills,
  listTools,
  updateAgent,
} from '@/api/client'
import type { AgentProfile, LLMProfile, MCPServer, SkillItem, ToolSpec } from '@/api/types'
import { getToolCategoryLabel, sortToolCategories } from '@/lib/toolCategories'

type DetailTab = 'prompt' | 'tools' | 'mcp' | 'skills'
type BindingMode = 'all' | 'custom'

const loading = ref(false)
const saving = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')

const agents = ref<AgentProfile[]>([])
const llmProfiles = ref<LLMProfile[]>([])
const tools = ref<ToolSpec[]>([])
const mcpServers = ref<MCPServer[]>([])
const skills = ref<SkillItem[]>([])

const selectedAgentId = ref<string>('')
const activeTab = ref<DetailTab>('prompt')

// 编辑草稿状态
const editName = ref('')
const editDescription = ref('')
const editSystemPrompt = ref('')
const editLlmProfileId = ref('')
const editMaxTurns = ref(0)
const editEnabledTools = ref<string[]>([])
const editMcpMode = ref<BindingMode>('custom')
const editEnabledMcpServers = ref<string[]>([])
const editSkillMode = ref<BindingMode>('custom')
const editEnabledSkills = ref<string[]>([])
const editEnabled = ref(true)

// 筛选状态
const toolKeyword = ref('')
const toolCategoryFilter = ref('all')
const skillKeyword = ref('')

const ROLE_META: Record<
  string,
  {
    label: string
    shortLabel: string
    badge: 'purple' | 'cyan' | 'emerald' | 'amber' | 'coral' | 'slate'
    dotClass: string
  }
> = {
  mainagent: {
    label: '主控指挥 (MainAgent)',
    shortLabel: '主控指挥',
    badge: 'amber',
    dotClass: 'bg-amber-500',
  },
  goals: {
    label: '目标拆解 (Goals)',
    shortLabel: '目标拆解',
    badge: 'coral',
    dotClass: 'bg-red-500',
  },
  planner: {
    label: '主控规划 (Planner)',
    shortLabel: '主控规划',
    badge: 'purple',
    dotClass: 'bg-neutral-700',
  },
  worker: {
    label: '并发执行 (Worker)',
    shortLabel: '并发执行',
    badge: 'cyan',
    dotClass: 'bg-neutral-950',
  },
  retester: {
    label: '复测专家 (Retester)',
    shortLabel: '复测专家',
    badge: 'emerald',
    dotClass: 'bg-emerald-600',
  },
}

function getRoleMeta(agent: AgentProfile) {
  return (
    ROLE_META[agent.role] ??
    ROLE_META[agent.id] ?? {
      label: agent.role || agent.id,
      shortLabel: agent.role || agent.id,
      badge: 'slate' as const,
      dotClass: 'bg-neutral-400',
    }
  )
}

const selectedAgent = computed<AgentProfile | null>(() => {
  return agents.value.find((a) => a.id === selectedAgentId.value) ?? null
})

const enabledProfiles = computed(() => llmProfiles.value.filter((p) => p.enabled))

function sameStringList(a: string[], b: string[]): boolean {
  const sa = [...a].sort()
  const sb = [...b].sort()
  if (sa.length !== sb.length) return false
  for (let i = 0; i < sa.length; i++) {
    if (sa[i] !== sb[i]) return false
  }
  return true
}

function effectiveMcpPayload(): string[] {
  return editMcpMode.value === 'all' ? ['*'] : [...editEnabledMcpServers.value]
}

function effectiveSkillPayload(): string[] {
  return editSkillMode.value === 'all' ? ['*'] : [...editEnabledSkills.value]
}

function formatBindingLabel(list: string[] | undefined, unit: string): string {
  if (!list) return `0 ${unit}`
  if (list.includes('*')) return `全部${unit}`
  return `${list.length} ${unit}`
}

const isDirty = computed(() => {
  const a = selectedAgent.value
  if (!a) return false
  if (editName.value !== a.name) return true
  if (editDescription.value !== (a.description || '')) return true
  if (editSystemPrompt.value !== (a.system_prompt || '')) return true
  if (editLlmProfileId.value !== (a.llm_profile_id || '')) return true
  if (editMaxTurns.value !== (a.max_turns ?? 0)) return true
  if (editEnabled.value !== a.enabled) return true
  if (!sameStringList(a.enabled_tools || [], editEnabledTools.value)) return true
  if (!sameStringList(a.enabled_mcp_servers || [], effectiveMcpPayload())) return true
  if (!sameStringList(a.enabled_skills || [], effectiveSkillPayload())) return true
  return false
})

const filteredSkills = computed(() => {
  const kw = skillKeyword.value.trim().toLowerCase()
  if (!kw) return skills.value
  return skills.value.filter(
    (s) =>
      s.name.toLowerCase().includes(kw) ||
      s.id.toLowerCase().includes(kw) ||
      (s.description || '').toLowerCase().includes(kw) ||
      (s.category || '').toLowerCase().includes(kw),
  )
})

const promptStats = computed(() => {
  const text = editSystemPrompt.value || ''
  const chars = text.length
  const lines = text ? text.split('\n').length : 0
  return { chars, lines }
})

const toolCategories = computed(() => {
  const set = new Set<string>()
  for (const t of tools.value) {
    if (t.category) set.add(t.category)
  }
  return sortToolCategories(Array.from(set))
})

const filteredTools = computed(() => {
  const kw = toolKeyword.value.trim().toLowerCase()
  return tools.value.filter((t) => {
    if (toolCategoryFilter.value !== 'all' && t.category !== toolCategoryFilter.value) return false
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

function syncDraftFromAgent(agent: AgentProfile) {
  editName.value = agent.name
  editDescription.value = agent.description || ''
  editSystemPrompt.value = agent.system_prompt || ''
  editLlmProfileId.value = agent.llm_profile_id || ''
  editMaxTurns.value = agent.max_turns ?? 0
  editEnabledTools.value = [...(agent.enabled_tools || [])]
  const rawMcp = agent.enabled_mcp_servers || []
  if (rawMcp.includes('*')) {
    editMcpMode.value = 'all'
    editEnabledMcpServers.value = []
  } else {
    editMcpMode.value = 'custom'
    editEnabledMcpServers.value = [...rawMcp]
  }
  const rawSkills = agent.enabled_skills || []
  if (rawSkills.includes('*')) {
    editSkillMode.value = 'all'
    editEnabledSkills.value = []
  } else {
    editSkillMode.value = 'custom'
    editEnabledSkills.value = [...rawSkills]
  }
  editEnabled.value = agent.enabled
}

function toggleMcpServer(serverId: string) {
  editMcpMode.value = 'custom'
  if (editEnabledMcpServers.value.includes(serverId)) {
    editEnabledMcpServers.value = editEnabledMcpServers.value.filter((id) => id !== serverId)
  } else {
    editEnabledMcpServers.value = [...editEnabledMcpServers.value, serverId]
  }
}

function toggleSkill(skillId: string) {
  editSkillMode.value = 'custom'
  if (editEnabledSkills.value.includes(skillId)) {
    editEnabledSkills.value = editEnabledSkills.value.filter((id) => id !== skillId)
  } else {
    editEnabledSkills.value = [...editEnabledSkills.value, skillId]
  }
}

function selectAllFilteredSkills() {
  editSkillMode.value = 'custom'
  const set = new Set(editEnabledSkills.value)
  for (const s of filteredSkills.value) {
    set.add(s.id)
  }
  editEnabledSkills.value = Array.from(set)
}

function clearFilteredSkills() {
  editSkillMode.value = 'custom'
  const toRemove = new Set(filteredSkills.value.map((s) => s.id))
  editEnabledSkills.value = editEnabledSkills.value.filter((id) => !toRemove.has(id))
}

function selectAgent(agent: AgentProfile) {
  if (agent.id === selectedAgentId.value) return
  if (isDirty.value && !window.confirm('当前 Agent 有未保存的修改，切换将放弃更改，是否继续？')) {
    return
  }
  selectedAgentId.value = agent.id
  syncDraftFromAgent(agent)
  errorMsg.value = ''
  feedbackMsg.value = ''
}

function resetDraft() {
  if (!selectedAgent.value) return
  syncDraftFromAgent(selectedAgent.value)
  errorMsg.value = ''
}

function toggleTool(toolName: string) {
  if (editEnabledTools.value.includes(toolName)) {
    editEnabledTools.value = editEnabledTools.value.filter((t) => t !== toolName)
  } else {
    editEnabledTools.value = [...editEnabledTools.value, toolName]
  }
}

function selectAllFilteredTools() {
  const set = new Set(editEnabledTools.value)
  for (const t of filteredTools.value) {
    set.add(t.name)
  }
  editEnabledTools.value = Array.from(set)
}

function clearFilteredTools() {
  const toRemove = new Set(filteredTools.value.map((t) => t.name))
  editEnabledTools.value = editEnabledTools.value.filter((name) => !toRemove.has(name))
}

async function loadAll(preserveSelection = true) {
  loading.value = true
  errorMsg.value = ''
  try {
    const [agentList, poolRes, toolList, mcpList, skillList] = await Promise.all([
      listAgents(),
      listLLMProfiles().catch(() => ({
        profiles: [],
        routing: { default_chain: [], planner_profile_id: '', worker_profile_id: '', retester_profile_id: '' },
      })),
      listTools().catch(() => []),
      listMCPServers().catch(() => []),
      listSkills().catch(() => []),
    ])
    agents.value = agentList
    llmProfiles.value = poolRes.profiles
    tools.value = toolList
    mcpServers.value = mcpList
    skills.value = skillList

    if (agentList.length > 0) {
      const target =
        (preserveSelection && agentList.find((a) => a.id === selectedAgentId.value)) || agentList[0]
      selectedAgentId.value = target.id
      syncDraftFromAgent(target)
    } else {
      selectedAgentId.value = ''
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载 Agent 配置失败'
  } finally {
    loading.value = false
  }
}

async function handleSave() {
  if (!selectedAgent.value) return
  saving.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  const targetId = selectedAgent.value.id
  const nextName = editName.value.trim() || targetId
  try {
    await updateAgent(targetId, {
      name: nextName,
      description: editDescription.value.trim(),
      system_prompt: editSystemPrompt.value,
      llm_profile_id: editLlmProfileId.value,
      max_turns: Math.max(0, Math.min(100, Number(editMaxTurns.value) || 0)),
      enabled_tools: editEnabledTools.value,
      enabled_mcp_servers: effectiveMcpPayload(),
      enabled_skills: effectiveSkillPayload(),
      enabled: editEnabled.value,
    })
    feedbackMsg.value = `已保存 Agent「${nextName}」配置并同步至运行引擎`
    await loadAll(true)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '保存 Agent 配置失败'
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  loadAll(false)
})
</script>

<template>
  <div class="space-y-4">
    <!-- 统一页头 -->
    <PageHeader
      title="Agent 角色管理"
      subtitle="统一编排各内置 Agent 的系统提示词、运行轮数上限与结构化工具调用权限"
    >
      <template #badge>
        <Badge variant="slate" class="font-mono-code text-[11px] tabular-nums">
          {{ agents.length }} 个内置角色
        </Badge>
      </template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadAll(true)">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
      </template>
    </PageHeader>

    <!-- 反馈提示条 -->
    <div
      v-if="errorMsg"
      class="flex items-center justify-between gap-2 rounded-lg border border-red-300 bg-red-50 px-3.5 py-2 text-xs text-red-700"
    >
      <span>{{ errorMsg }}</span>
      <button
        type="button"
        class="rounded p-0.5 text-red-600/80 hover:bg-red-100 hover:text-red-800 cursor-pointer"
        aria-label="关闭错误提示"
        @click="errorMsg = ''"
      >
        <X class="h-3.5 w-3.5" />
      </button>
    </div>
    <div
      v-if="feedbackMsg"
      class="flex items-center justify-between gap-2 rounded-lg border border-emerald-300 bg-emerald-50 px-3.5 py-2 text-xs text-emerald-800"
    >
      <span>{{ feedbackMsg }}</span>
      <button
        type="button"
        class="rounded p-0.5 text-emerald-700/80 hover:bg-emerald-100 hover:text-emerald-900 cursor-pointer"
        aria-label="关闭反馈提示"
        @click="feedbackMsg = ''"
      >
        <X class="h-3.5 w-3.5" />
      </button>
    </div>

    <EmptyState
      v-if="!agents.length && !loading"
      title="暂无 Agent 角色配置"
      description="当前未加载到内置 Agent 角色配置，可点击右上角「刷新」重试。"
    />

    <!-- 主从分栏工作台 -->
    <div v-else class="flex flex-col gap-4 lg:flex-row lg:items-start">
      <!-- 左侧角色列表轨（桌面 w-72，移动端横向滚动选择） -->
      <aside class="w-full lg:w-72 lg:shrink-0">
        <div class="rounded-xl border border-neutral-200/90 bg-white p-2 shadow-[0_1px_2px_rgba(9,9,11,0.05)]">
          <div class="hidden px-2 pt-1 pb-2 text-[11px] font-semibold tracking-wider text-neutral-500 lg:block">
            角色列表
          </div>
          <div class="flex gap-2 overflow-x-auto pb-1 lg:flex-col lg:gap-1 lg:overflow-visible lg:pb-0">
            <button
              v-for="agent in agents"
              :key="agent.id"
              type="button"
              class="group relative flex min-w-[200px] shrink-0 flex-col gap-1.5 rounded-lg border px-3 py-2.5 text-left transition-all duration-150 lg:min-w-0 lg:w-full cursor-pointer"
              :class="
                selectedAgentId === agent.id
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-transparent bg-transparent text-neutral-700 hover:border-neutral-200 hover:bg-neutral-50'
              "
              @click="selectAgent(agent)"
            >
              <div class="flex items-center justify-between gap-2">
                <div class="flex min-w-0 items-center gap-2">
                  <span
                    class="h-2 w-2 shrink-0 rounded-full"
                    :class="selectedAgentId === agent.id ? 'bg-white' : getRoleMeta(agent).dotClass"
                  />
                  <span
                    class="truncate text-sm font-semibold"
                    :class="selectedAgentId === agent.id ? 'text-white' : 'text-neutral-950'"
                  >
                    {{ agent.name }}
                  </span>
                </div>
                <span
                  v-if="selectedAgentId === agent.id && isDirty"
                  class="h-1.5 w-1.5 shrink-0 rounded-full bg-amber-400"
                  title="有未保存修改"
                />
                <span
                  v-else-if="!agent.enabled"
                  class="shrink-0 rounded border px-1.5 py-0.5 text-[10px]"
                  :class="
                    selectedAgentId === agent.id
                      ? 'border-white/25 bg-white/10 text-neutral-200'
                      : 'border-neutral-200 bg-neutral-100 text-neutral-500'
                  "
                >
                  已停用
                </span>
              </div>

              <div
                class="flex flex-wrap items-center justify-between gap-1.5 text-xs"
                :class="selectedAgentId === agent.id ? 'text-neutral-300' : 'text-neutral-500'"
              >
                <span class="truncate">{{ getRoleMeta(agent).shortLabel }}</span>
                <div class="flex shrink-0 items-center gap-1.5 font-mono-code text-xs tabular-nums">
                  <span>{{ (agent.enabled_tools || []).length }} 工具</span>
                  <span :class="selectedAgentId === agent.id ? 'text-neutral-500' : 'text-neutral-300'">·</span>
                  <span>{{ formatBindingLabel(agent.enabled_mcp_servers, 'MCP') }}</span>
                  <span :class="selectedAgentId === agent.id ? 'text-neutral-500' : 'text-neutral-300'">·</span>
                  <span>{{ formatBindingLabel(agent.enabled_skills, '技能') }}</span>
                </div>
              </div>
            </button>
          </div>
        </div>
      </aside>

      <!-- 右侧内联详情与编辑面板 -->
      <section
        v-if="selectedAgent"
        class="min-w-0 flex-1 overflow-hidden rounded-xl border border-neutral-200/90 bg-white shadow-[0_1px_2px_rgba(9,9,11,0.05)]"
      >
        <!-- 顶部操作栏 -->
        <div class="flex flex-wrap items-center justify-between gap-3 border-b border-neutral-200 bg-neutral-50/80 px-5 py-3.5">
          <div class="flex flex-wrap items-center gap-2.5">
            <h2 class="text-base font-semibold text-neutral-950">{{ selectedAgent.name }}</h2>
            <Badge :variant="getRoleMeta(selectedAgent).badge" class="text-[11px]">
              {{ getRoleMeta(selectedAgent).label }}
            </Badge>

            <div class="ml-1 flex items-center gap-2 border-l border-neutral-200 pl-3">
              <button
                type="button"
                role="switch"
                :aria-checked="editEnabled"
                aria-label="启停当前 Agent"
                class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors duration-150 cursor-pointer"
                :class="
                  editEnabled
                    ? 'border-neutral-950 bg-neutral-950'
                    : 'border-neutral-300 bg-neutral-200'
                "
                @click="editEnabled = !editEnabled"
              >
                <span
                  class="inline-block h-3.5 w-3.5 rounded-full bg-white shadow-xs transition-transform duration-150"
                  :class="editEnabled ? 'translate-x-4' : 'translate-x-0.5'"
                />
              </button>
              <span class="text-xs font-medium" :class="editEnabled ? 'text-neutral-950' : 'text-neutral-500'">
                {{ editEnabled ? '已启用' : '已停用' }}
              </span>
            </div>

            <Badge v-if="isDirty" variant="amber" class="text-[11px]">
              有未保存修改
            </Badge>
          </div>

          <div class="flex items-center gap-2">
            <Button variant="outline" size="sm" :disabled="!isDirty || saving" @click="resetDraft">
              <RotateCcw class="h-3.5 w-3.5" />
              <span>重置</span>
            </Button>
            <Button variant="primary" size="sm" :disabled="!isDirty || saving" @click="handleSave">
              <Save class="h-3.5 w-3.5" />
              <span>{{ saving ? '保存中...' : '保存配置' }}</span>
            </Button>
          </div>
        </div>

        <!-- 基础配置表单区 -->
        <div class="border-b border-neutral-200 px-5 py-4">
          <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-xs font-medium text-neutral-700">显示名称</label>
              <Input v-model="editName" class="h-8.5 text-xs" />
            </div>
            <div>
              <label class="mb-1.5 block text-xs font-medium text-neutral-700">
                最大轮数（0 = 不限轮数，按运行时间控制）
              </label>
              <Input
                :model-value="String(editMaxTurns)"
                type="number"
                class="h-8.5 font-mono-code text-xs tabular-nums"
                @update:model-value="(v) => (editMaxTurns = Math.max(0, Math.min(100, Number(v) || 0)))"
              />
            </div>
            <div :class="enabledProfiles.length > 0 ? 'sm:col-span-1' : 'sm:col-span-2'">
              <label class="mb-1.5 block text-xs font-medium text-neutral-700">职责描述</label>
              <Input v-model="editDescription" placeholder="简述该 Agent 的核心职责与协作定位" class="h-8.5 text-xs" />
            </div>
            <div v-if="enabledProfiles.length > 0">
              <label class="mb-1.5 block text-xs font-medium text-neutral-700">默认模型（可选）</label>
              <select
                v-model="editLlmProfileId"
                class="h-8.5 w-full rounded-lg border border-neutral-300 bg-white px-3 text-xs text-neutral-950 transition-colors focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
              >
                <option value="">跟随默认模型链</option>
                <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                  {{ p.name }} ({{ p.model }})
                </option>
              </select>
            </div>
          </div>
        </div>

        <!-- 内层标签栏：系统提示词 | 内置工具 | MCP 服务 | 攻防技能 -->
        <div class="flex flex-wrap items-center justify-between gap-3 border-b border-neutral-200 bg-neutral-50/60 px-5">
          <div class="flex flex-wrap items-center gap-1">
            <button
              type="button"
              class="relative inline-flex items-center gap-1.5 px-3 py-2.5 text-[13px] font-medium transition-colors duration-150 cursor-pointer"
              :class="activeTab === 'prompt' ? 'text-neutral-950' : 'text-neutral-500 hover:text-neutral-900'"
              @click="activeTab = 'prompt'"
            >
              <ShieldCheck class="h-3.5 w-3.5" />
              <span>系统提示词</span>
              <span
                v-if="activeTab === 'prompt'"
                class="absolute right-0 bottom-0 left-0 h-0.5 rounded-full bg-neutral-950"
              />
            </button>

            <button
              type="button"
              class="relative inline-flex items-center gap-1.5 px-3 py-2.5 text-[13px] font-medium transition-colors duration-150 cursor-pointer"
              :class="activeTab === 'tools' ? 'text-neutral-950' : 'text-neutral-500 hover:text-neutral-900'"
              @click="activeTab = 'tools'"
            >
              <Wrench class="h-3.5 w-3.5" />
              <span class="tabular-nums">内置工具（{{ editEnabledTools.length }}/{{ tools.length }}）</span>
              <span
                v-if="activeTab === 'tools'"
                class="absolute right-0 bottom-0 left-0 h-0.5 rounded-full bg-neutral-950"
              />
            </button>

            <button
              type="button"
              class="relative inline-flex items-center gap-1.5 px-3 py-2.5 text-[13px] font-medium transition-colors duration-150 cursor-pointer"
              :class="activeTab === 'mcp' ? 'text-neutral-950' : 'text-neutral-500 hover:text-neutral-900'"
              @click="activeTab = 'mcp'"
            >
              <Plug class="h-3.5 w-3.5" />
              <span class="tabular-nums">
                MCP 服务（{{ editMcpMode === 'all' ? '全部' : `${editEnabledMcpServers.length}/${mcpServers.length}` }}）
              </span>
              <span
                v-if="activeTab === 'mcp'"
                class="absolute right-0 bottom-0 left-0 h-0.5 rounded-full bg-neutral-950"
              />
            </button>

            <button
              type="button"
              class="relative inline-flex items-center gap-1.5 px-3 py-2.5 text-[13px] font-medium transition-colors duration-150 cursor-pointer"
              :class="activeTab === 'skills' ? 'text-neutral-950' : 'text-neutral-500 hover:text-neutral-900'"
              @click="activeTab = 'skills'"
            >
              <BookOpen class="h-3.5 w-3.5" />
              <span class="tabular-nums">
                攻防技能（{{ editSkillMode === 'all' ? '全部' : `${editEnabledSkills.length}/${skills.length}` }}）
              </span>
              <span
                v-if="activeTab === 'skills'"
                class="absolute right-0 bottom-0 left-0 h-0.5 rounded-full bg-neutral-950"
              />
            </button>
          </div>

          <div v-if="activeTab === 'prompt'" class="font-mono-code text-xs text-neutral-500 tabular-nums">
            {{ promptStats.chars.toLocaleString() }} 字符 · {{ promptStats.lines }} 行
          </div>
        </div>

        <!-- Tab 1: 系统提示词编辑器 -->
        <div v-if="activeTab === 'prompt'" class="p-5">
          <textarea
            v-model="editSystemPrompt"
            placeholder="输入该 Agent 的系统提示词（System Prompt）..."
            class="min-h-[360px] w-full resize-y rounded-xl border border-neutral-300 bg-white p-4 font-mono-code text-xs leading-relaxed text-neutral-950 placeholder:text-neutral-400 transition-colors focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
          />
        </div>

        <!-- Tab 2: 结构化工具权限选择器 -->
        <div v-else-if="activeTab === 'tools'" class="space-y-3.5 p-5">
          <!-- 工具筛选与批量操作栏 -->
          <div class="flex flex-wrap items-center justify-between gap-2.5">
            <div class="relative w-full sm:w-64">
              <Search class="pointer-events-none absolute top-2.5 left-2.5 h-3.5 w-3.5 text-neutral-400" />
              <Input
                v-model="toolKeyword"
                placeholder="筛选工具名称或标识符..."
                class="h-8 pl-8 pr-7 text-xs"
              />
              <button
                v-if="toolKeyword"
                type="button"
                class="absolute top-2 right-2 rounded p-0.5 text-neutral-400 hover:text-neutral-700 cursor-pointer"
                aria-label="清空工具搜索"
                @click="toolKeyword = ''"
              >
                <X class="h-3 w-3" />
              </button>
            </div>

            <div class="flex items-center gap-1.5">
              <Button variant="outline" size="sm" :disabled="!filteredTools.length" @click="selectAllFilteredTools">
                全选当前
              </Button>
              <Button variant="ghost" size="sm" :disabled="!filteredTools.length" @click="clearFilteredTools">
                清空当前
              </Button>
            </div>
          </div>

          <!-- 分类胶囊 -->
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              class="rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors duration-150 cursor-pointer"
              :class="
                toolCategoryFilter === 'all'
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-neutral-200 bg-neutral-50 text-neutral-700 hover:border-neutral-300 hover:bg-neutral-100 hover:text-neutral-950'
              "
              @click="toolCategoryFilter = 'all'"
            >
              全部分类 ({{ tools.length }})
            </button>
            <button
              v-for="cat in toolCategories"
              :key="cat"
              type="button"
              class="rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors duration-150 cursor-pointer"
              :class="
                toolCategoryFilter === cat
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-neutral-200 bg-neutral-50 text-neutral-700 hover:border-neutral-300 hover:bg-neutral-100 hover:text-neutral-950'
              "
              @click="toolCategoryFilter = cat"
            >
              {{ getToolCategoryLabel(cat) }}
            </button>
          </div>

          <!-- 2-3 列紧凑可选工具网格 -->
          <EmptyState
            v-if="!filteredTools.length"
            compact
            title="当前筛选条件下无匹配工具"
          />

          <div v-else class="grid grid-cols-1 gap-2 sm:grid-cols-2 xl:grid-cols-3">
            <button
              v-for="tool in filteredTools"
              :key="tool.name"
              type="button"
              class="flex items-start gap-2.5 rounded-lg border px-3 py-2 text-left transition-all duration-150 cursor-pointer"
              :class="
                editEnabledTools.includes(tool.name)
                  ? 'border-neutral-950 bg-neutral-50 text-neutral-950'
                  : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400 hover:text-neutral-950'
              "
              @click="toggleTool(tool.name)"
            >
              <span
                class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors"
                :class="
                  editEnabledTools.includes(tool.name)
                    ? 'border-neutral-950 bg-neutral-950 text-white'
                    : 'border-neutral-300 bg-white'
                "
              >
                <Check v-if="editEnabledTools.includes(tool.name)" class="h-3 w-3 stroke-[3]" />
              </span>

              <div class="min-w-0 flex-1">
                <div class="flex items-center justify-between gap-1.5">
                  <span class="truncate text-xs font-medium text-neutral-950">
                    {{ tool.display_name || tool.name }}
                  </span>
                  <span
                    v-if="tool.read_only"
                    class="shrink-0 rounded border border-neutral-300 bg-white px-1.5 py-0.2 text-[10px] text-neutral-700"
                  >
                    只读
                  </span>
                </div>
                <div class="mt-0.5 truncate font-mono-code text-[10px] text-neutral-500">
                  {{ tool.name }}
                </div>
              </div>
            </button>
          </div>
        </div>

        <!-- Tab 3: MCP 服务绑定 -->
        <div v-else-if="activeTab === 'mcp'" class="space-y-4 p-5">
          <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-neutral-200 bg-neutral-50 px-4 py-3">
            <div>
              <div class="text-sm font-medium text-neutral-950">MCP 远端工具挂载策略</div>
              <p class="mt-0.5 text-xs text-neutral-500">
                控制该 Agent 运行时可发现并调用哪些已启用的 MCP 服务（当前引擎对 Worker 角色自动挂载远端 MCP 工具）
              </p>
            </div>
            <div class="inline-flex items-center gap-1 rounded-lg border border-neutral-200 bg-white p-1">
              <button
                type="button"
                class="rounded-md px-3 py-1 text-xs font-medium transition-colors cursor-pointer"
                :class="editMcpMode === 'all' ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
                @click="editMcpMode = 'all'"
              >
                继承全部已启用
              </button>
              <button
                type="button"
                class="rounded-md px-3 py-1 text-xs font-medium transition-colors cursor-pointer"
                :class="editMcpMode === 'custom' ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
                @click="editMcpMode = 'custom'"
              >
                仅绑定指定服务
              </button>
            </div>
          </div>

          <EmptyState
            v-if="!mcpServers.length"
            compact
            title="尚未接入任何 MCP 服务"
            description="前往左侧菜单「MCP 服务」添加外部 MCP Server 并同步工具后，即可在此处按 Agent 角色精细绑定。"
          >
            <template #icon><Plug class="h-5 w-5" /></template>
          </EmptyState>

          <div v-else class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <button
              v-for="srv in mcpServers"
              :key="srv.id"
              type="button"
              class="flex items-start gap-3 rounded-xl border p-3.5 text-left transition-colors cursor-pointer"
              :class="
                editMcpMode === 'all'
                  ? srv.enabled
                    ? 'border-neutral-300 bg-neutral-50/70 text-neutral-900'
                    : 'border-neutral-200 bg-white opacity-60'
                  : editEnabledMcpServers.includes(srv.id)
                    ? 'border-neutral-950 bg-neutral-50 text-neutral-950'
                    : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400'
              "
              @click="toggleMcpServer(srv.id)"
            >
              <span
                class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors"
                :class="
                  editMcpMode === 'all'
                    ? srv.enabled
                      ? 'border-neutral-700 bg-neutral-700 text-white'
                      : 'border-neutral-300 bg-white'
                    : editEnabledMcpServers.includes(srv.id)
                      ? 'border-neutral-950 bg-neutral-950 text-white'
                      : 'border-neutral-300 bg-white'
                "
              >
                <Check
                  v-if="(editMcpMode === 'all' && srv.enabled) || (editMcpMode === 'custom' && editEnabledMcpServers.includes(srv.id))"
                  class="h-3 w-3 stroke-[3]"
                />
              </span>

              <div class="min-w-0 flex-1 space-y-1">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span class="truncate text-sm font-medium text-neutral-950">{{ srv.name }}</span>
                  <Badge :variant="srv.enabled ? 'emerald' : 'slate'">
                    {{ srv.enabled ? '全局已启用' : '全局已停用' }}
                  </Badge>
                  <Badge variant="slate" class="font-mono-code tabular-nums">
                    {{ (srv.tools || []).length }} 工具
                  </Badge>
                </div>
                <div class="truncate font-mono-code text-xs text-neutral-500" :title="srv.url">
                  {{ srv.url }}
                </div>
                <div class="flex items-center gap-2 text-xs text-neutral-500">
                  <span>传输协议：{{ srv.transport }}</span>
                  <span>·</span>
                  <span>{{ srv.healthy ? '连接正常' : '未连通' }}</span>
                </div>
              </div>
            </button>
          </div>
        </div>

        <!-- Tab 4: 攻防技能（Skill）绑定 -->
        <div v-else class="space-y-4 p-5">
          <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-neutral-200 bg-neutral-50 px-4 py-3">
            <div>
              <div class="text-sm font-medium text-neutral-950">攻防技能（Skill）注入策略</div>
              <p class="mt-0.5 text-xs text-neutral-500">
                绑定后的已启用技能将在任务运行时自动拼接到该 Agent 的 System Prompt 中，并在上下文压缩时持久保留
              </p>
            </div>
            <div class="inline-flex items-center gap-1 rounded-lg border border-neutral-200 bg-white p-1">
              <button
                type="button"
                class="rounded-md px-3 py-1 text-xs font-medium transition-colors cursor-pointer"
                :class="editSkillMode === 'all' ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
                @click="editSkillMode = 'all'"
              >
                继承全部已启用
              </button>
              <button
                type="button"
                class="rounded-md px-3 py-1 text-xs font-medium transition-colors cursor-pointer"
                :class="editSkillMode === 'custom' ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
                @click="editSkillMode = 'custom'"
              >
                仅绑定指定技能
              </button>
            </div>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2.5">
            <div class="relative w-full sm:w-64">
              <Search class="pointer-events-none absolute top-2.5 left-2.5 h-3.5 w-3.5 text-neutral-400" />
              <Input
                v-model="skillKeyword"
                placeholder="搜索技能名称、分类或说明..."
                class="h-8 pl-8 pr-7 text-xs"
              />
              <button
                v-if="skillKeyword"
                type="button"
                class="absolute top-2 right-2 rounded p-0.5 text-neutral-400 hover:text-neutral-700 cursor-pointer"
                aria-label="清空技能搜索"
                @click="skillKeyword = ''"
              >
                <X class="h-3 w-3" />
              </button>
            </div>

            <div class="flex items-center gap-1.5">
              <Button variant="outline" size="sm" :disabled="!filteredSkills.length" @click="selectAllFilteredSkills">
                全选当前
              </Button>
              <Button variant="ghost" size="sm" :disabled="!filteredSkills.length" @click="clearFilteredSkills">
                清空当前
              </Button>
            </div>
          </div>

          <EmptyState
            v-if="!filteredSkills.length"
            compact
            title="暂无匹配的攻防技能"
            description="可在左侧菜单「技能管理」中创建或启用攻防技能 Playbook。"
          >
            <template #icon><BookOpen class="h-5 w-5" /></template>
          </EmptyState>

          <div v-else class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <button
              v-for="skill in filteredSkills"
              :key="skill.id"
              type="button"
              class="flex items-start gap-3 rounded-xl border p-3.5 text-left transition-colors cursor-pointer"
              :class="
                editSkillMode === 'all'
                  ? skill.enabled
                    ? 'border-neutral-300 bg-neutral-50/70 text-neutral-900'
                    : 'border-neutral-200 bg-white opacity-60'
                  : editEnabledSkills.includes(skill.id)
                    ? 'border-neutral-950 bg-neutral-50 text-neutral-950'
                    : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400'
              "
              @click="toggleSkill(skill.id)"
            >
              <span
                class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors"
                :class="
                  editSkillMode === 'all'
                    ? skill.enabled
                      ? 'border-neutral-700 bg-neutral-700 text-white'
                      : 'border-neutral-300 bg-white'
                    : editEnabledSkills.includes(skill.id)
                      ? 'border-neutral-950 bg-neutral-950 text-white'
                      : 'border-neutral-300 bg-white'
                "
              >
                <Check
                  v-if="(editSkillMode === 'all' && skill.enabled) || (editSkillMode === 'custom' && editEnabledSkills.includes(skill.id))"
                  class="h-3 w-3 stroke-[3]"
                />
              </span>

              <div class="min-w-0 flex-1 space-y-1">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span class="truncate text-sm font-medium text-neutral-950">{{ skill.name }}</span>
                  <Badge variant="slate">{{ skill.category }}</Badge>
                  <Badge :variant="skill.enabled ? 'emerald' : 'slate'">
                    {{ skill.enabled ? '全局已启用' : '全局已停用' }}
                  </Badge>
                </div>
                <p v-if="skill.description" class="line-clamp-2 text-xs text-neutral-500">
                  {{ skill.description }}
                </p>
                <div class="truncate font-mono-code text-xs text-neutral-400">
                  {{ skill.id }}
                </div>
              </div>
            </button>
          </div>
        </div>
      </section>
    </div>
  </div>
</template>
