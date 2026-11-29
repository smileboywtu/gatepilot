<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Bot, Check, Edit3, RefreshCw, Save, ShieldCheck, Wrench } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Dialog from '@/components/ui/Dialog.vue'
import { listAgents, listLLMProfiles, listTools, updateAgent } from '@/api/client'
import type { AgentProfile, LLMProfile, ToolSpec } from '@/api/types'

const loading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')

const agents = ref<AgentProfile[]>([])
const llmProfiles = ref<LLMProfile[]>([])
const tools = ref<ToolSpec[]>([])

const editModalOpen = ref(false)
const saving = ref(false)
const modalError = ref('')

const editId = ref('')
const editName = ref('')
const editRole = ref('')
const editDescription = ref('')
const editSystemPrompt = ref('')
const editLlmProfileId = ref('')
const editMaxTurns = ref(0)
const editEnabledTools = ref<string[]>([])
const editEnabled = ref(true)

const ROLE_META: Record<
  string,
  { label: string; badge: 'purple' | 'cyan' | 'emerald' | 'amber' | 'coral' | 'slate' }
> = {
  mainagent: { label: '主控指挥 (MainAgent)', badge: 'amber' },
  goals: { label: '目标拆解 (Goals)', badge: 'coral' },
  planner: { label: '主控规划 (Planner)', badge: 'purple' },
  worker: { label: '并发执行 (Worker)', badge: 'cyan' },
  retester: { label: '复测专家 (Retester)', badge: 'emerald' },
}

function getRoleMeta(agent: AgentProfile) {
  return ROLE_META[agent.role] ?? ROLE_META[agent.id] ?? { label: agent.role || agent.id, badge: 'slate' as const }
}

const enabledProfiles = computed(() => llmProfiles.value.filter((p) => p.enabled))

function getProfileName(profileId: string): string {
  if (!profileId) return '跟随默认 LLM 链'
  const found = llmProfiles.value.find((p) => p.id === profileId)
  return found ? `${found.name} (${found.model})` : profileId
}

async function loadAll() {
  loading.value = true
  errorMsg.value = ''
  try {
    const [agentList, poolRes, toolList] = await Promise.all([
      listAgents(),
      listLLMProfiles().catch(() => ({
        profiles: [],
        routing: { default_chain: [], planner_profile_id: '', worker_profile_id: '', retester_profile_id: '' },
      })),
      listTools().catch(() => []),
    ])
    agents.value = agentList
    llmProfiles.value = poolRes.profiles
    tools.value = toolList
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载 Agent 配置失败'
  } finally {
    loading.value = false
  }
}

function openEdit(agent: AgentProfile) {
  editId.value = agent.id
  editName.value = agent.name
  editRole.value = agent.role
  editDescription.value = agent.description
  editSystemPrompt.value = agent.system_prompt
  editLlmProfileId.value = agent.llm_profile_id || ''
  editMaxTurns.value = agent.max_turns ?? 0
  editEnabledTools.value = [...(agent.enabled_tools || [])]
  editEnabled.value = agent.enabled
  modalError.value = ''
  editModalOpen.value = true
}

function toggleTool(toolName: string) {
  if (editEnabledTools.value.includes(toolName)) {
    editEnabledTools.value = editEnabledTools.value.filter((t) => t !== toolName)
  } else {
    editEnabledTools.value = [...editEnabledTools.value, toolName]
  }
}

async function handleSave() {
  if (!editId.value) return
  saving.value = true
  modalError.value = ''
  feedbackMsg.value = ''
  try {
    await updateAgent(editId.value, {
      name: editName.value.trim() || editId.value,
      description: editDescription.value.trim(),
      system_prompt: editSystemPrompt.value,
      llm_profile_id: editLlmProfileId.value,
      max_turns: Math.max(0, Math.min(100, Number(editMaxTurns.value) || 0)),
      enabled_tools: editEnabledTools.value,
      enabled: editEnabled.value,
    })
    editModalOpen.value = false
    feedbackMsg.value = `已保存 Agent「${editName.value}」配置并同步至运行引擎`
    await loadAll()
  } catch (err) {
    modalError.value = err instanceof Error ? err.message : '保存 Agent 配置失败'
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  loadAll()
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">Agent 角色管理</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          统一管理 MainAgent（主控指挥）、Goals（目标与约束拆解）、Planner（规划者）、Worker（执行者）与 Retester（复测专家）的系统提示词、专属模型、最大轮数与工具权限
        </p>
      </div>
      <Button variant="outline" size="sm" :disabled="loading" @click="loadAll">
        <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
        <span>刷新</span>
      </Button>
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

    <div v-if="!agents.length && !loading" class="rounded-2xl border border-dashed border-[#1E293B] py-14 text-center text-xs text-slate-500">
      暂无 Agent 角色配置。
    </div>

    <div v-else class="grid grid-cols-1 gap-4 lg:grid-cols-3">
      <Card
        v-for="agent in agents"
        :key="agent.id"
        class="flex flex-col justify-between space-y-4 hover:border-cyan-500/35"
      >
        <div class="space-y-3.5">
          <div class="flex items-start justify-between gap-2">
            <div class="space-y-1">
              <div class="flex items-center gap-2">
                <Bot class="h-4 w-4 text-cyan-400" />
                <h2 class="text-sm font-semibold text-slate-100">{{ agent.name }}</h2>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <Badge :variant="getRoleMeta(agent).badge" class="text-[10px]">
                  {{ getRoleMeta(agent).label }}
                </Badge>
                <Badge :variant="agent.enabled ? 'emerald' : 'slate'" class="text-[10px]">
                  {{ agent.enabled ? '已启用' : '已停用' }}
                </Badge>
              </div>
            </div>
            <Button variant="outline" size="sm" @click="openEdit(agent)">
              <Edit3 class="h-3.5 w-3.5" />
              <span>配置</span>
            </Button>
          </div>

          <p class="text-xs leading-relaxed text-slate-400">{{ agent.description }}</p>

          <div class="space-y-1.5 rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3 text-[11px]">
            <div class="flex items-center justify-between gap-2">
              <span class="text-slate-500">绑定 LLM</span>
              <span class="truncate font-mono-code text-cyan-300">{{ getProfileName(agent.llm_profile_id) }}</span>
            </div>
            <div class="flex items-center justify-between gap-2">
              <span class="text-slate-500">最大轮数</span>
              <span class="font-mono-code text-slate-200">
                {{ agent.max_turns === 0 ? '不限轮数（按运行时间控制）' : `${agent.max_turns} 轮` }}
              </span>
            </div>
            <div class="flex items-center justify-between gap-2">
              <span class="text-slate-500">可用工具数</span>
              <span class="font-mono-code text-emerald-300">{{ (agent.enabled_tools || []).length }} 个</span>
            </div>
          </div>

          <!-- 工具徽章 -->
          <div v-if="agent.enabled_tools?.length" class="flex flex-wrap gap-1">
            <Badge
              v-for="t in agent.enabled_tools"
              :key="t"
              variant="slate"
              class="font-mono-code text-[10px]"
            >
              {{ t }}
            </Badge>
          </div>

          <!-- System Prompt 预览 -->
          <div class="space-y-1">
            <div class="text-[11px] font-medium text-slate-500">系统提示词（System Prompt）预览</div>
            <pre class="max-h-28 overflow-hidden rounded-lg border border-[#1E293B] bg-[#020617]/80 p-2.5 whitespace-pre-wrap font-mono-code text-[11px] text-slate-400">{{
              agent.system_prompt
            }}</pre>
          </div>
        </div>
      </Card>
    </div>

    <!-- 编辑 Agent 弹窗 -->
    <Dialog
      :open="editModalOpen"
      :title="`配置 Agent · ${editName}`"
      description="修改后的系统提示词、绑定模型、轮数上限与工具权限将立即作用于新派发的探索轮次"
      max-width-class="max-w-3xl"
      @close="editModalOpen = false"
    >
      <div class="space-y-4">
        <div
          v-if="modalError"
          class="rounded-lg border border-red-500/40 bg-red-500/10 px-3.5 py-2.5 text-xs text-red-300"
        >
          {{ modalError }}
        </div>

        <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">显示名称</label>
            <Input v-model="editName" />
          </div>
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">最大轮数（0 = 不限轮数，按运行时间控制）</label>
            <Input
              :model-value="String(editMaxTurns)"
              type="number"
              class="font-mono-code"
              @update:model-value="(v) => (editMaxTurns = Math.max(0, Math.min(100, Number(v) || 0)))"
            />
          </div>
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">专属 LLM 模型绑定（同步至全局路由）</label>
            <select
              v-model="editLlmProfileId"
              class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-3 py-2 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
            >
              <option value="">跟随默认 LLM 故障转移链</option>
              <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                {{ p.name }} ({{ p.model }})
              </option>
            </select>
          </div>
        </div>

        <!-- 启用工具多选 -->
        <div class="space-y-2">
          <div class="flex items-center gap-1.5 text-xs font-medium text-slate-200">
            <Wrench class="h-3.5 w-3.5 text-cyan-400" />
            <span>允许调用的工具列表（已选 {{ editEnabledTools.length }} 项）</span>
          </div>
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <button
              v-for="tool in tools"
              :key="tool.name"
              type="button"
              class="flex items-start gap-2.5 rounded-lg border p-2.5 text-left transition-colors cursor-pointer"
              :class="
                editEnabledTools.includes(tool.name)
                  ? 'border-cyan-500/50 bg-cyan-500/10 text-slate-100'
                  : 'border-[#1E293B] bg-[#020617]/70 text-slate-400 hover:border-slate-600'
              "
              @click="toggleTool(tool.name)"
            >
              <span
                class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded border"
                :class="
                  editEnabledTools.includes(tool.name)
                    ? 'border-cyan-400 bg-cyan-500 text-slate-950'
                    : 'border-slate-600 bg-[#0F172A]'
                "
              >
                <Check v-if="editEnabledTools.includes(tool.name)" class="h-3 w-3 stroke-[3]" />
              </span>
              <div class="min-w-0">
                <div class="text-xs font-medium">{{ tool.display_name || tool.name }}</div>
                <div class="truncate font-mono-code text-[10px] text-slate-500">{{ tool.name }}</div>
              </div>
            </button>
          </div>
        </div>

        <!-- System Prompt 编辑 -->
        <div>
          <label class="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-slate-200">
            <ShieldCheck class="h-3.5 w-3.5 text-emerald-400" />
            <span>系统提示词（System Prompt）</span>
          </label>
          <textarea
            v-model="editSystemPrompt"
            rows="10"
            class="w-full rounded-xl border border-[#1E293B] bg-[#020617] p-3 font-mono-code text-xs leading-relaxed text-slate-100 focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20"
          />
        </div>
      </div>

      <template #footer>
        <Button variant="outline" @click="editModalOpen = false">取消</Button>
        <Button variant="primary" :disabled="saving" @click="handleSave">
          <Save class="h-4 w-4" />
          <span>{{ saving ? '保存中...' : '保存 Agent 配置' }}</span>
        </Button>
      </template>
    </Dialog>
  </div>
</template>
