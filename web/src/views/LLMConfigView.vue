<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  Bot,
  Brain,
  CheckCircle2,
  Clock,
  Cpu,
  Edit3,
  GitBranch,
  Play,
  Plus,
  RefreshCw,
  Save,
  Sliders,
  Trash2,
  X,
  XCircle,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Dialog from '@/components/ui/Dialog.vue'
import Table from '@/components/ui/Table.vue'
import {
  createLLMProfile,
  deleteLLMProfile,
  getLLMUsage,
  getSystemSettings,
  listLLMProfiles,
  testLLMProfile,
  updateLLMProfile,
  updateLLMRouting,
  updateSystemSettings,
} from '@/api/client'
import { REASONING_EFFORT_META } from '@/api/fallbackData'
import type {
  LLMProfile,
  LLMProvider,
  LLMRouting,
  LLMTestResult,
  LLMUsageResponse,
  ReasoningEffort,
  SystemSettings,
} from '@/api/types'

const emit = defineEmits<{
  updated: [configured: boolean]
}>()

const loading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')

const profiles = ref<LLMProfile[]>([])
const routing = ref<LLMRouting>({
  default_chain: [],
  planner_profile_id: '',
  worker_profile_id: '',
  retester_profile_id: '',
})
const settings = ref<SystemSettings>({
  default_worker_concurrency: 3,
  default_timeout_minutes: 30,
  wrapup_grace_seconds: 15,
})
const usage = ref<LLMUsageResponse>({
  total: {
    requests: 0,
    failed_requests: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    total_tokens: 0,
  },
  by_model: [],
  by_role: [],
})

function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return String(n)
}

const savingRouting = ref(false)
const savingSettings = ref(false)
const testingId = ref<string | null>(null)
const togglingId = ref<string | null>(null)
const deletingId = ref<string | null>(null)
const testResults = ref<Record<string, LLMTestResult>>({})
const addChainProfileId = ref('')

// 新增/编辑弹窗状态
const modalOpen = ref(false)
const editingId = ref<string | null>(null)
const savingProfile = ref(false)
const modalError = ref('')

const formName = ref('')
const formProvider = ref<LLMProvider>('openai')
const formBaseUrl = ref('https://api.openai.com/v1')
const formApiKey = ref('')
const formMaskedKey = ref('')
const formModel = ref('gpt-4o')
const formMaxTokens = ref(16384)
const formThinkingEnabled = ref(false)
const formReasoningEffort = ref<ReasoningEffort>('off')
const formEnabled = ref(true)

const MAX_TOKEN_QUICK = [8192, 16384, 32768, 65536]
const TIMEOUT_QUICK = [10, 30, 60, 120]

const EFFORT_OPTIONS: Array<{ value: ReasoningEffort; label: string; desc: string }> = [
  { value: 'off', label: '关闭 (off)', desc: '标准快速响应' },
  { value: 'low', label: '低 (low)', desc: '轻量推理' },
  { value: 'medium', label: '中 (medium)', desc: '均衡深度与耗时' },
  { value: 'high', label: '高 (high)', desc: '复杂链路深思' },
  { value: 'max', label: '极高 (max)', desc: '最大思考预算' },
]

const PRESETS: Array<{
  label: string
  name: string
  provider: LLMProvider
  baseUrl: string
  model: string
  thinking: boolean
  effort: ReasoningEffort
}> = [
  {
    label: 'OpenAI GPT-4o',
    name: 'OpenAI 主力模型',
    provider: 'openai',
    baseUrl: 'https://api.openai.com/v1',
    model: 'gpt-4o',
    thinking: false,
    effort: 'off',
  },
  {
    label: 'OpenAI o3 / 推理',
    name: 'OpenAI 深度推理',
    provider: 'openai',
    baseUrl: 'https://api.openai.com/v1',
    model: 'o3-mini',
    thinking: true,
    effort: 'medium',
  },
  {
    label: 'DeepSeek',
    name: 'DeepSeek 通用',
    provider: 'openai',
    baseUrl: 'https://api.deepseek.com/v1',
    model: 'deepseek-chat',
    thinking: false,
    effort: 'off',
  },
  {
    label: 'Anthropic Claude',
    name: 'Claude Sonnet',
    provider: 'anthropic',
    baseUrl: 'https://api.anthropic.com',
    model: 'claude-3-7-sonnet-latest',
    thinking: true,
    effort: 'medium',
  },
  {
    label: '本地 Ollama',
    name: '本地 Ollama',
    provider: 'openai',
    baseUrl: 'http://127.0.0.1:11434/v1',
    model: 'qwen2.5:14b',
    thinking: false,
    effort: 'off',
  },
]

const enabledProfiles = computed(() => profiles.value.filter((p) => p.enabled))

const configuredCount = computed(
  () => profiles.value.filter((p) => p.enabled && Boolean(p.masked_key || p.api_key)).length,
)

const availableForChain = computed(() =>
  profiles.value.filter((p) => !routing.value.default_chain.includes(p.id)),
)

function getProfileById(id: string): LLMProfile | undefined {
  return profiles.value.find((p) => p.id === id)
}

function isCooldown(profile: LLMProfile): boolean {
  if (profile.healthy === false) return true
  if (!profile.cooldown_until) return false
  return new Date(profile.cooldown_until).getTime() > Date.now()
}

function applyPreset(p: (typeof PRESETS)[number]) {
  if (!formName.value.trim() || !editingId.value) {
    formName.value = p.name
  }
  formProvider.value = p.provider
  formBaseUrl.value = p.baseUrl
  formModel.value = p.model
  formThinkingEnabled.value = p.thinking
  formReasoningEffort.value = p.effort
}

function switchProvider(next: LLMProvider) {
  formProvider.value = next
  if (next === 'anthropic' && formBaseUrl.value.includes('openai.com')) {
    formBaseUrl.value = 'https://api.anthropic.com'
    if (formModel.value === 'gpt-4o') formModel.value = 'claude-3-7-sonnet-latest'
  }
  if (next === 'openai' && formBaseUrl.value.includes('anthropic.com')) {
    formBaseUrl.value = 'https://api.openai.com/v1'
    if (formModel.value.startsWith('claude')) formModel.value = 'gpt-4o'
  }
}

function onToggleThinking(checked: boolean) {
  formThinkingEnabled.value = checked
  if (checked && formReasoningEffort.value === 'off') {
    formReasoningEffort.value = 'medium'
  } else if (!checked) {
    formReasoningEffort.value = 'off'
  }
}

function onSelectEffort(effort: ReasoningEffort) {
  formReasoningEffort.value = effort
  formThinkingEnabled.value = effort !== 'off'
}

function openCreateModal() {
  editingId.value = null
  modalError.value = ''
  formName.value = ''
  formProvider.value = 'openai'
  formBaseUrl.value = 'https://api.openai.com/v1'
  formApiKey.value = ''
  formMaskedKey.value = ''
  formModel.value = 'gpt-4o'
  formMaxTokens.value = 16384
  formThinkingEnabled.value = false
  formReasoningEffort.value = 'off'
  formEnabled.value = true
  modalOpen.value = true
}

function openEditModal(profile: LLMProfile) {
  editingId.value = profile.id
  modalError.value = ''
  formName.value = profile.name
  formProvider.value = profile.provider === 'anthropic' ? 'anthropic' : 'openai'
  formBaseUrl.value = profile.base_url
  formApiKey.value = ''
  formMaskedKey.value = profile.masked_key || ''
  formModel.value = profile.model
  formMaxTokens.value = profile.max_tokens || 16384
  formThinkingEnabled.value = Boolean(profile.thinking_enabled)
  formReasoningEffort.value = profile.reasoning_effort || (profile.thinking_enabled ? 'medium' : 'off')
  formEnabled.value = profile.enabled
  modalOpen.value = true
}

async function loadAll() {
  loading.value = true
  errorMsg.value = ''
  try {
    const [poolRes, settingsRes, usageRes] = await Promise.all([
      listLLMProfiles(),
      getSystemSettings().catch(() => ({
        default_worker_concurrency: 3,
        default_timeout_minutes: 30,
        wrapup_grace_seconds: 15,
      })),
      getLLMUsage().catch(() => ({
        total: { requests: 0, failed_requests: 0, prompt_tokens: 0, completion_tokens: 0, total_tokens: 0 },
        by_model: [],
        by_role: [],
      })),
    ])
    profiles.value = poolRes.profiles
    routing.value = {
      default_chain: [...(poolRes.routing.default_chain || [])],
      planner_profile_id: poolRes.routing.planner_profile_id || '',
      worker_profile_id: poolRes.routing.worker_profile_id || '',
      retester_profile_id: poolRes.routing.retester_profile_id || '',
    }
    settings.value = settingsRes
    usage.value = usageRes
    emit('updated', configuredCount.value > 0)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载 LLM 模型池与系统设置失败'
  } finally {
    loading.value = false
  }
}

async function handleSaveProfile() {
  modalError.value = ''
  if (!formName.value.trim()) {
    modalError.value = '请填写配置名称'
    return
  }
  if (!formBaseUrl.value.trim() || !formModel.value.trim()) {
    modalError.value = '请填写 Base URL 和模型名称'
    return
  }
  savingProfile.value = true
  try {
    const payload: Partial<LLMProfile> = {
      name: formName.value.trim(),
      provider: formProvider.value,
      base_url: formBaseUrl.value.trim(),
      model: formModel.value.trim(),
      max_tokens: Math.max(512, Number(formMaxTokens.value) || 16384),
      thinking_enabled: formThinkingEnabled.value && formReasoningEffort.value !== 'off',
      reasoning_effort: formThinkingEnabled.value ? formReasoningEffort.value : 'off',
      enabled: formEnabled.value,
    }
    if (formApiKey.value.trim()) {
      payload.api_key = formApiKey.value.trim()
    }
    if (editingId.value) {
      await updateLLMProfile(editingId.value, payload)
      feedbackMsg.value = `已更新模型配置「${payload.name}」`
    } else {
      await createLLMProfile(payload)
      feedbackMsg.value = `已新增模型配置「${payload.name}」`
    }
    modalOpen.value = false
    await loadAll()
  } catch (err) {
    modalError.value = err instanceof Error ? err.message : '保存模型配置失败'
  } finally {
    savingProfile.value = false
  }
}

async function handleToggleEnabled(profile: LLMProfile) {
  togglingId.value = profile.id
  errorMsg.value = ''
  try {
    await updateLLMProfile(profile.id, {
      ...profile,
      enabled: !profile.enabled,
    })
    await loadAll()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '切换模型启用状态失败'
  } finally {
    togglingId.value = null
  }
}

async function handleTestProfile(profile: LLMProfile) {
  testingId.value = profile.id
  errorMsg.value = ''
  try {
    const res = await testLLMProfile(profile.id)
    testResults.value = { ...testResults.value, [profile.id]: res }
  } catch (err) {
    testResults.value = {
      ...testResults.value,
      [profile.id]: {
        ok: false,
        message: err instanceof Error ? err.message : '连通性测试失败',
      },
    }
  } finally {
    testingId.value = null
  }
}

async function handleDeleteProfile(profile: LLMProfile) {
  if (!window.confirm(`确定删除模型配置「${profile.name}」吗？`)) return
  deletingId.value = profile.id
  errorMsg.value = ''
  try {
    await deleteLLMProfile(profile.id)
    feedbackMsg.value = `已删除模型配置「${profile.name}」`
    await loadAll()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '删除模型配置失败'
  } finally {
    deletingId.value = null
  }
}

function addToChain() {
  const id = addChainProfileId.value
  if (!id || routing.value.default_chain.includes(id)) return
  routing.value.default_chain = [...routing.value.default_chain, id]
  addChainProfileId.value = ''
}

function moveChainItem(index: number, delta: -1 | 1) {
  const target = index + delta
  if (target < 0 || target >= routing.value.default_chain.length) return
  const next = [...routing.value.default_chain]
  const tmp = next[index]
  next[index] = next[target]
  next[target] = tmp
  routing.value.default_chain = next
}

function removeChainItem(id: string) {
  routing.value.default_chain = routing.value.default_chain.filter((item) => item !== id)
}

async function handleSaveRouting() {
  savingRouting.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const saved = await updateLLMRouting(routing.value)
    routing.value = {
      default_chain: [...(saved.default_chain || routing.value.default_chain)],
      planner_profile_id: saved.planner_profile_id ?? routing.value.planner_profile_id,
      worker_profile_id: saved.worker_profile_id ?? routing.value.worker_profile_id,
      retester_profile_id: saved.retester_profile_id ?? routing.value.retester_profile_id,
    }
    feedbackMsg.value = '角色模型绑定与故障转移链已保存生效'
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '保存路由策略失败'
  } finally {
    savingRouting.value = false
  }
}

async function handleSaveSettings() {
  savingSettings.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const payload: SystemSettings = {
      default_worker_concurrency: Math.min(8, Math.max(1, Number(settings.value.default_worker_concurrency) || 3)),
      default_timeout_minutes: Math.min(240, Math.max(1, Number(settings.value.default_timeout_minutes) || 30)),
      wrapup_grace_seconds: Math.min(120, Math.max(3, Number(settings.value.wrapup_grace_seconds) || 15)),
    }
    settings.value = await updateSystemSettings(payload)
    feedbackMsg.value = '引擎运行默认参数已保存生效'
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '保存引擎默认参数失败'
  } finally {
    savingSettings.value = false
  }
}

onMounted(() => {
  loadAll()
})
</script>

<template>
  <div class="space-y-6">
    <!-- 顶部标题栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">LLM 模型池与引擎参数</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          配置多模型连接、深度思考强度、角色专属模型绑定、自动故障转移链及并发/超时收尾策略
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <Badge :variant="configuredCount > 0 ? 'emerald' : 'amber'">
          {{ configuredCount > 0 ? `已就绪 ${configuredCount} 个可用模型` : '尚未配置可用 API Key' }}
        </Badge>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadAll">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="openCreateModal">
          <Plus class="h-4 w-4" />
          <span>新增模型配置</span>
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

    <!-- 区块 0：LLM 用量统计（总计 + 按模型分类） -->
    <Card class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
        <div class="flex items-center gap-2">
          <Activity class="h-4 w-4 text-purple-400" />
          <h2 class="text-sm font-semibold text-slate-100">LLM 用量统计（总计与按模型分类）</h2>
        </div>
        <span class="text-[11px] text-slate-500">自动采集 OpenAI 与 Anthropic 响应中的 Token 与耗时指标</span>
      </div>

      <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div class="rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3">
          <div class="text-[11px] text-slate-400">总请求数</div>
          <div class="mt-1 font-mono-code text-xl font-bold text-cyan-300">
            {{ usage.total.requests }}
            <span v-if="usage.total.failed_requests > 0" class="text-xs font-normal text-red-400">
              (失败 {{ usage.total.failed_requests }})
            </span>
          </div>
        </div>
        <div class="rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3">
          <div class="text-[11px] text-slate-400">总 Token 消耗</div>
          <div class="mt-1 font-mono-code text-xl font-bold text-purple-300">
            {{ formatTokens(usage.total.total_tokens) }}
          </div>
        </div>
        <div class="rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3">
          <div class="text-[11px] text-slate-400">输入 Prompt Tokens</div>
          <div class="mt-1 font-mono-code text-xl font-bold text-emerald-300">
            {{ formatTokens(usage.total.prompt_tokens) }}
          </div>
        </div>
        <div class="rounded-xl border border-[#1E293B] bg-[#020617]/75 p-3">
          <div class="text-[11px] text-slate-400">输出 Completion Tokens</div>
          <div class="mt-1 font-mono-code text-xl font-bold text-amber-300">
            {{ formatTokens(usage.total.completion_tokens) }}
          </div>
        </div>
      </div>

      <Table v-if="usage.by_model.length">
        <thead class="bg-[#0F172A] text-[11px] text-slate-400">
          <tr class="border-b border-[#1E293B]">
            <th class="px-3.5 py-2.5 font-medium">配置 / 模型</th>
            <th class="px-3.5 py-2.5 font-medium">协议</th>
            <th class="px-3.5 py-2.5 text-right font-medium">请求 / 失败</th>
            <th class="px-3.5 py-2.5 text-right font-medium">输入 Token</th>
            <th class="px-3.5 py-2.5 text-right font-medium">输出 Token</th>
            <th class="px-3.5 py-2.5 text-right font-medium">总 Token</th>
            <th class="px-3.5 py-2.5 text-right font-medium">平均耗时</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-[#1E293B] bg-[#020617]/70 text-xs">
          <tr v-for="row in usage.by_model" :key="`${row.profile_id}-${row.model}`" class="hover:bg-[#0F172A]/60">
            <td class="px-3.5 py-2.5">
              <div class="font-medium text-slate-100">{{ row.profile_name || row.profile_id }}</div>
              <div class="font-mono-code text-[11px] text-slate-400">{{ row.model }}</div>
            </td>
            <td class="px-3.5 py-2.5">
              <Badge :variant="row.provider === 'anthropic' ? 'purple' : 'cyan'" class="text-[10px]">
                {{ row.provider === 'anthropic' ? 'Anthropic' : 'OpenAI' }}
              </Badge>
            </td>
            <td class="px-3.5 py-2.5 text-right font-mono-code text-slate-200">
              {{ row.requests }}
              <span v-if="row.failed_requests > 0" class="text-red-400"> / {{ row.failed_requests }}</span>
            </td>
            <td class="px-3.5 py-2.5 text-right font-mono-code text-emerald-300">{{ row.prompt_tokens.toLocaleString() }}</td>
            <td class="px-3.5 py-2.5 text-right font-mono-code text-amber-300">{{ row.completion_tokens.toLocaleString() }}</td>
            <td class="px-3.5 py-2.5 text-right font-mono-code font-semibold text-purple-300">{{ row.total_tokens.toLocaleString() }}</td>
            <td class="px-3.5 py-2.5 text-right font-mono-code text-slate-400">{{ Math.round(row.avg_latency_ms || 0) }} ms</td>
          </tr>
        </tbody>
      </Table>
      <div v-else class="rounded-lg border border-dashed border-[#1E293B] py-5 text-center text-xs text-slate-500">
        暂无模型调用统计，运行探索任务或测试模型连通性后将自动汇总用量。
      </div>
    </Card>

    <!-- 区块 1：多模型配置列表 -->
    <section class="space-y-3">
      <div class="flex items-center justify-between">
        <div class="flex items-center gap-2">
          <Bot class="h-4 w-4 text-cyan-400" />
          <h2 class="text-sm font-semibold text-slate-100">多模型配置池（{{ profiles.length }}）</h2>
        </div>
        <span class="text-[11px] text-slate-500">支持 OpenAI 兼容与 Anthropic 原生协议，密钥仅服务端保存脱敏展示</span>
      </div>

      <Card
        v-if="!profiles.length"
        class="flex flex-col items-center justify-center border-dashed py-12 text-center"
      >
        <Bot class="mb-3 h-9 w-9 text-slate-600" />
        <div class="text-sm font-medium text-slate-300">尚未添加任何 LLM 模型配置</div>
        <p class="mt-1 max-w-md text-xs text-slate-500">
          点击右上角「新增模型配置」，接入 OpenAI、DeepSeek、Anthropic Claude 或本地 Ollama，即可开启 AI 自主探索。
        </p>
        <Button variant="primary" size="sm" class="mt-4" @click="openCreateModal">
          <Plus class="h-4 w-4" />
          <span>立即新增模型配置</span>
        </Button>
      </Card>

      <div v-else class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        <Card
          v-for="profile in profiles"
          :key="profile.id"
          class="flex flex-col justify-between space-y-4 transition-colors"
          :class="!profile.enabled ? 'opacity-65' : 'hover:border-cyan-500/35'"
        >
          <div class="space-y-3">
            <!-- 头部：名称 + 启用开关 -->
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0">
                <div class="flex items-center gap-2">
                  <span class="truncate text-sm font-semibold text-slate-100">{{ profile.name }}</span>
                </div>
                <div class="mt-1 flex flex-wrap items-center gap-1.5">
                  <Badge :variant="profile.provider === 'anthropic' ? 'purple' : 'cyan'" class="text-[10px]">
                    {{ profile.provider === 'anthropic' ? 'Anthropic 原生' : 'OpenAI 兼容' }}
                  </Badge>
                  <Badge
                    :variant="isCooldown(profile) ? 'amber' : 'emerald'"
                    class="text-[10px]"
                    :title="profile.last_error || ''"
                  >
                    <span
                      class="h-1.5 w-1.5 rounded-full"
                      :class="isCooldown(profile) ? 'bg-amber-400' : 'bg-emerald-400'"
                    />
                    <span>{{ isCooldown(profile) ? '冷却中' : '健康' }}</span>
                  </Badge>
                  <Badge
                    :variant="
                      profile.thinking_enabled && profile.reasoning_effort !== 'off'
                        ? REASONING_EFFORT_META[profile.reasoning_effort]?.badge ?? 'purple'
                        : 'slate'
                    "
                    class="text-[10px]"
                  >
                    <Brain class="h-3 w-3" />
                    <span>
                      {{
                        profile.thinking_enabled && profile.reasoning_effort !== 'off'
                          ? REASONING_EFFORT_META[profile.reasoning_effort]?.shortLabel ?? profile.reasoning_effort
                          : '标准模式'
                      }}
                    </span>
                  </Badge>
                </div>
              </div>

              <!-- 启用开关 -->
              <button
                type="button"
                role="switch"
                :aria-checked="profile.enabled"
                :disabled="togglingId === profile.id"
                class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors cursor-pointer"
                :class="
                  profile.enabled
                    ? 'border-cyan-500/60 bg-cyan-500/30'
                    : 'border-[#334155] bg-[#020617]'
                "
                :title="profile.enabled ? '点击禁用该模型' : '点击启用该模型'"
                @click="handleToggleEnabled(profile)"
              >
                <span
                  class="inline-block h-3.5 w-3.5 rounded-full transition-transform"
                  :class="
                    profile.enabled
                      ? 'translate-x-4 bg-cyan-300'
                      : 'translate-x-0.5 bg-slate-500'
                  "
                />
              </button>
            </div>

            <!-- 参数明细 -->
            <div class="space-y-1.5 rounded-lg border border-[#1E293B] bg-[#020617]/75 p-2.5 text-[11px]">
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-500">模型</span>
                <span class="truncate font-mono-code text-slate-200">{{ profile.model }}</span>
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-500">Max Tokens</span>
                <span class="font-mono-code text-cyan-300">{{ profile.max_tokens || 16384 }}</span>
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-500">接口地址</span>
                <span class="max-w-[180px] truncate font-mono-code text-slate-400" :title="profile.base_url">
                  {{ profile.base_url }}
                </span>
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-500">API Key</span>
                <span
                  class="font-mono-code"
                  :class="profile.masked_key ? 'text-emerald-400' : 'text-amber-400'"
                >
                  {{ profile.masked_key || '未填写' }}
                </span>
              </div>
            </div>

            <!-- 冷却错误提示 -->
            <div
              v-if="profile.last_error && isCooldown(profile)"
              class="rounded-lg border border-amber-500/30 bg-amber-500/8 px-2.5 py-1.5 text-[11px] text-amber-200"
            >
              最近异常：{{ profile.last_error }}
            </div>

            <!-- 连通性测试结果 -->
            <div
              v-if="testResults[profile.id]"
              class="flex items-start gap-2 rounded-lg border px-2.5 py-2 text-[11px]"
              :class="
                testResults[profile.id].ok
                  ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-200'
                  : 'border-red-500/35 bg-red-500/10 text-red-200'
              "
            >
              <CheckCircle2 v-if="testResults[profile.id].ok" class="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-400" />
              <XCircle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0 text-red-400" />
              <div class="min-w-0 flex-1">
                <span class="font-medium">
                  {{ testResults[profile.id].ok ? '连通正常' : '测试失败' }}
                  <span v-if="testResults[profile.id].latency_ms" class="font-mono-code opacity-80">
                    ({{ testResults[profile.id].latency_ms }}ms)
                  </span>
                </span>
                <p class="mt-0.5 break-all opacity-90">{{ testResults[profile.id].message }}</p>
              </div>
            </div>
          </div>

          <!-- 底部操作按钮 -->
          <div class="flex items-center justify-between gap-2 border-t border-[#1E293B] pt-3">
            <Button
              variant="outline"
              size="sm"
              :disabled="testingId === profile.id"
              @click="handleTestProfile(profile)"
            >
              <Play class="h-3 w-3" />
              <span>{{ testingId === profile.id ? '测试中...' : '测试连通' }}</span>
            </Button>
            <div class="flex items-center gap-1.5">
              <Button variant="ghost" size="sm" @click="openEditModal(profile)">
                <Edit3 class="h-3.5 w-3.5" />
                <span>编辑</span>
              </Button>
              <Button
                variant="ghost"
                size="sm"
                class="text-red-400 hover:bg-red-500/10 hover:text-red-300"
                :disabled="deletingId === profile.id"
                @click="handleDeleteProfile(profile)"
              >
                <Trash2 class="h-3.5 w-3.5" />
                <span>删除</span>
              </Button>
            </div>
          </div>
        </Card>
      </div>
    </section>

    <!-- 区块 2：角色独立模型绑定 & 默认故障转移链 + 引擎运行默认设置 -->
    <div class="grid grid-cols-1 gap-5 lg:grid-cols-12">
      <!-- 角色绑定 & 故障转移链 -->
      <Card class="space-y-5 lg:col-span-7">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <GitBranch class="h-4 w-4 text-cyan-400" />
            <div>
              <h2 class="text-sm font-semibold text-slate-100">角色模型绑定与故障转移链</h2>
              <p class="text-[11px] text-slate-400">按探索角色指定专属模型，并配置全局自动降级顺序</p>
            </div>
          </div>
          <Button variant="primary" size="sm" :disabled="savingRouting" @click="handleSaveRouting">
            <Save class="h-3.5 w-3.5" />
            <span>{{ savingRouting ? '保存中...' : '保存路由策略' }}</span>
          </Button>
        </div>

        <!-- 角色专属绑定 -->
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">Planner（主控规划）</label>
            <select
              v-model="routing.planner_profile_id"
              class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-2 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
            >
              <option value="">跟随默认 LLM 链</option>
              <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                {{ p.name }} ({{ p.model }})
              </option>
            </select>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">Worker（并发执行）</label>
            <select
              v-model="routing.worker_profile_id"
              class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-2 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
            >
              <option value="">跟随默认 LLM 链</option>
              <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                {{ p.name }} ({{ p.model }})
              </option>
            </select>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">Retester（复测）</label>
            <select
              v-model="routing.retester_profile_id"
              class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-2 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
            >
              <option value="">跟随默认 LLM 链</option>
              <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                {{ p.name }} ({{ p.model }})
              </option>
            </select>
          </div>
        </div>

        <div class="flex items-start gap-2 rounded-lg border border-cyan-500/25 bg-cyan-500/8 px-3 py-2 text-[11px] text-cyan-200">
          <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0 text-cyan-400" />
          <span>专属模型失败、超时或触发限流（429/5xx）时，将自动按顺序降级至下方 LLM 故障转移链并在播报板实时预警。</span>
        </div>

        <!-- 默认故障转移链 -->
        <div class="space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-xs font-semibold text-slate-200">默认 LLM 故障转移链（Fallback Chain）</span>
            <div class="flex items-center gap-1.5">
              <select
                v-model="addChainProfileId"
                class="rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1 text-xs text-slate-200 focus:border-cyan-500/60 focus:outline-none"
              >
                <option value="">选择模型加入链...</option>
                <option v-for="p in availableForChain" :key="p.id" :value="p.id">
                  {{ p.name }} ({{ p.model }})
                </option>
              </select>
              <Button variant="outline" size="sm" :disabled="!addChainProfileId" @click="addToChain">
                <Plus class="h-3.5 w-3.5" />
                <span>添加</span>
              </Button>
            </div>
          </div>

          <div
            v-if="!routing.default_chain.length"
            class="rounded-xl border border-dashed border-[#1E293B] bg-[#020617]/50 py-6 text-center text-xs text-slate-500"
          >
            暂未自定义顺序链，系统将按模型池中所有已启用模型的默认顺序自动故障转移。
          </div>

          <div v-else class="space-y-2">
            <div
              v-for="(profileId, idx) in routing.default_chain"
              :key="profileId"
              class="flex items-center justify-between gap-3 rounded-xl border border-[#1E293B] bg-[#020617]/80 px-3.5 py-2.5"
            >
              <div class="flex min-w-0 items-center gap-3">
                <span
                  class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full font-mono-code text-xs font-semibold"
                  :class="
                    idx === 0
                      ? 'bg-cyan-500/20 text-cyan-300 border border-cyan-500/40'
                      : 'bg-[#1E293B] text-slate-300'
                  "
                >
                  {{ idx + 1 }}
                </span>
                <div class="min-w-0">
                  <div class="flex items-center gap-2">
                    <span class="truncate text-xs font-semibold text-slate-100">
                      {{ getProfileById(profileId)?.name || profileId }}
                    </span>
                    <Badge v-if="idx === 0" variant="cyan" class="text-[10px]">首选主节点</Badge>
                    <Badge v-else variant="slate" class="text-[10px]">备选 #{{ idx }}</Badge>
                  </div>
                  <div class="truncate font-mono-code text-[11px] text-slate-400">
                    {{ getProfileById(profileId)?.model || '已删除或未知配置' }}
                  </div>
                </div>
              </div>

              <div class="flex shrink-0 items-center gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  :disabled="idx === 0"
                  title="上移优先级"
                  @click="moveChainItem(idx, -1)"
                >
                  <ArrowUp class="h-3.5 w-3.5" />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  :disabled="idx === routing.default_chain.length - 1"
                  title="下移优先级"
                  @click="moveChainItem(idx, 1)"
                >
                  <ArrowDown class="h-3.5 w-3.5" />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  class="text-red-400 hover:bg-red-500/10"
                  title="从链中移除"
                  @click="removeChainItem(profileId)"
                >
                  <X class="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
          </div>
        </div>
      </Card>

      <!-- 引擎运行默认设置卡片 -->
      <Card class="space-y-5 lg:col-span-5">
        <div class="flex items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <Sliders class="h-4 w-4 text-emerald-400" />
            <div>
              <h2 class="text-sm font-semibold text-slate-100">引擎运行默认设置</h2>
              <p class="text-[11px] text-slate-400">新建任务默认继承以下并发与超时收尾策略</p>
            </div>
          </div>
          <Button variant="emerald" size="sm" :disabled="savingSettings" @click="handleSaveSettings">
            <Save class="h-3.5 w-3.5" />
            <span>{{ savingSettings ? '保存中...' : '保存参数' }}</span>
          </Button>
        </div>

        <!-- 默认 Worker 并发数 -->
        <div class="space-y-2">
          <div class="flex items-center justify-between text-xs">
            <span class="flex items-center gap-1.5 font-medium text-slate-200">
              <Cpu class="h-3.5 w-3.5 text-cyan-400" />
              <span>默认 Worker 并发数</span>
            </span>
            <Badge variant="cyan" class="font-mono-code">{{ settings.default_worker_concurrency }} 个并发 Worker</Badge>
          </div>
          <div class="flex items-center gap-3">
            <input
              v-model.number="settings.default_worker_concurrency"
              type="range"
              min="1"
              max="8"
              step="1"
              class="h-2 flex-1 cursor-pointer accent-cyan-500"
            />
            <Input
              :model-value="String(settings.default_worker_concurrency)"
              type="number"
              class="w-20 text-center font-mono-code"
              @update:model-value="
                (v) => (settings.default_worker_concurrency = Math.min(8, Math.max(1, Number(v) || 3)))
              "
            />
          </div>
          <p class="text-[11px] text-slate-500">范围 1–8，默认 3。并发越高探索越快，但同时消耗更多 QPS 与 LLM 并发配额。</p>
        </div>

        <!-- 默认任务超时时长 -->
        <div class="space-y-2 border-t border-[#1E293B] pt-4">
          <div class="flex items-center justify-between text-xs">
            <span class="flex items-center gap-1.5 font-medium text-slate-200">
              <Clock class="h-3.5 w-3.5 text-amber-400" />
              <span>默认任务超时时长（分钟）</span>
            </span>
            <span class="font-mono-code text-amber-300">{{ settings.default_timeout_minutes }} 分钟</span>
          </div>
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              v-for="m in TIMEOUT_QUICK"
              :key="m"
              type="button"
              class="rounded-md border px-2.5 py-1 font-mono-code text-xs transition-colors cursor-pointer"
              :class="
                settings.default_timeout_minutes === m
                  ? 'border-amber-500/60 bg-amber-500/15 text-amber-200'
                  : 'border-[#1E293B] bg-[#020617] text-slate-400 hover:border-slate-600 hover:text-slate-200'
              "
              @click="settings.default_timeout_minutes = m"
            >
              {{ m }} 分钟
            </button>
            <Input
              :model-value="String(settings.default_timeout_minutes)"
              type="number"
              class="w-24 font-mono-code"
              @update:model-value="
                (v) => (settings.default_timeout_minutes = Math.min(240, Math.max(1, Number(v) || 30)))
              "
            />
          </div>
        </div>

        <!-- 超时优雅收尾窗口 -->
        <div class="space-y-2 border-t border-[#1E293B] pt-4">
          <div class="flex items-center justify-between text-xs">
            <span class="font-medium text-slate-200">超时优雅收尾窗口（秒）</span>
            <span class="font-mono-code text-emerald-300">{{ settings.wrapup_grace_seconds }} 秒</span>
          </div>
          <Input
            :model-value="String(settings.wrapup_grace_seconds)"
            type="number"
            class="font-mono-code"
            @update:model-value="
              (v) => (settings.wrapup_grace_seconds = Math.min(120, Math.max(3, Number(v) || 15)))
            "
          />
          <p class="text-[11px] leading-relaxed text-slate-400">
            任务到达超时上限或请求预算耗尽后，引擎将进入「收尾中」状态：先停止派发新意图，等待在途 Worker 在该窗口内完成当前探测步骤并自动汇总收尾报告，避免粗暴中断丢失已发现短板。
          </p>
        </div>
      </Card>
    </div>

    <!-- 新增 / 编辑模型配置弹窗 -->
    <Dialog
      :open="modalOpen"
      :title="editingId ? '编辑模型配置' : '新增模型配置'"
      description="支持 OpenAI 兼容与 Anthropic 原生协议，可按需开启深度思考强度与大输出 Token"
      max-width-class="max-w-2xl"
      @close="modalOpen = false"
    >
      <div class="space-y-4">
        <div
          v-if="modalError"
          class="rounded-lg border border-red-500/40 bg-red-500/10 px-3.5 py-2.5 text-xs text-red-300"
        >
          {{ modalError }}
        </div>

        <!-- 快捷预设 -->
        <div class="flex flex-wrap items-center gap-1.5">
          <span class="mr-1 text-[11px] text-slate-500">快速填入：</span>
          <button
            v-for="preset in PRESETS"
            :key="preset.label"
            type="button"
            class="rounded-md border border-[#1E293B] bg-[#020617] px-2.5 py-1 text-[11px] text-slate-400 transition-colors hover:border-cyan-500/40 hover:text-cyan-300 cursor-pointer"
            @click="applyPreset(preset)"
          >
            {{ preset.label }}
          </button>
        </div>

        <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">配置名称 <span class="text-red-400">*</span></label>
            <Input v-model="formName" placeholder="例如：主力规划 Claude / 并发探测 DeepSeek" />
          </div>

          <!-- 协议选择 -->
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">协议类型</label>
            <div class="grid grid-cols-2 gap-2.5">
              <button
                type="button"
                class="rounded-xl border p-2.5 text-left transition-all cursor-pointer"
                :class="
                  formProvider === 'openai'
                    ? 'border-cyan-500/60 bg-cyan-500/12 text-slate-100'
                    : 'border-[#1E293B] bg-[#020617]/60 text-slate-400 hover:border-slate-600'
                "
                @click="switchProvider('openai')"
              >
                <div class="text-xs font-semibold">OpenAI 兼容协议</div>
                <p class="mt-0.5 text-[11px] text-slate-400">/chat/completions（OpenAI / DeepSeek / Ollama）</p>
              </button>
              <button
                type="button"
                class="rounded-xl border p-2.5 text-left transition-all cursor-pointer"
                :class="
                  formProvider === 'anthropic'
                    ? 'border-purple-500/60 bg-purple-500/12 text-slate-100'
                    : 'border-[#1E293B] bg-[#020617]/60 text-slate-400 hover:border-slate-600'
                "
                @click="switchProvider('anthropic')"
              >
                <div class="text-xs font-semibold">Anthropic 原生协议</div>
                <p class="mt-0.5 text-[11px] text-slate-400">/v1/messages（Claude 原生 tool_use 与 thinking）</p>
              </button>
            </div>
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">Base URL <span class="text-red-400">*</span></label>
            <Input v-model="formBaseUrl" placeholder="https://api.openai.com/v1" />
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 flex items-center justify-between text-xs font-medium text-slate-200">
              <span>API Key</span>
              <span v-if="formMaskedKey" class="font-mono-code text-[11px] font-normal text-emerald-400">
                当前已保存：{{ formMaskedKey }}
              </span>
            </label>
            <Input
              v-model="formApiKey"
              type="password"
              :placeholder="formMaskedKey ? '留空保留已有密钥，输入新值则覆盖更新' : '请输入模型 API Key（如 sk-...）'"
            />
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">模型名称（Model）<span class="text-red-400">*</span></label>
            <Input v-model="formModel" placeholder="gpt-4o / deepseek-chat / claude-3-7-sonnet-latest" />
          </div>

          <!-- 最大输出 Token -->
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">最大输出 Token（默认 16384）</label>
            <Input
              :model-value="String(formMaxTokens)"
              type="number"
              class="font-mono-code"
              @update:model-value="(v) => (formMaxTokens = Math.max(512, Number(v) || 16384))"
            />
            <div class="mt-1.5 flex flex-wrap gap-1">
              <button
                v-for="tk in MAX_TOKEN_QUICK"
                :key="tk"
                type="button"
                class="rounded border px-2 py-0.5 font-mono-code text-[10px] transition-colors cursor-pointer"
                :class="
                  formMaxTokens === tk
                    ? 'border-cyan-500/60 bg-cyan-500/15 text-cyan-300'
                    : 'border-[#1E293B] bg-[#020617] text-slate-400 hover:text-slate-200'
                "
                @click="formMaxTokens = tk"
              >
                {{ tk }}
              </button>
            </div>
          </div>

          <!-- 深度思考开关与思考强度 -->
          <div class="sm:col-span-2 rounded-xl border border-[#1E293B] bg-[#020617]/70 p-3.5 space-y-3">
            <div class="flex items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <Brain class="h-4 w-4 text-purple-400" />
                <div>
                  <div class="text-xs font-semibold text-slate-100">深度思考（Thinking / Reasoning）</div>
                  <div class="text-[11px] text-slate-400">
                    OpenAI 自动映射 <code class="font-mono-code text-cyan-300">reasoning_effort</code>，Anthropic 自动映射 <code class="font-mono-code text-purple-300">thinking.budget_tokens</code>
                  </div>
                </div>
              </div>
              <button
                type="button"
                role="switch"
                :aria-checked="formThinkingEnabled"
                class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors cursor-pointer"
                :class="
                  formThinkingEnabled
                    ? 'border-purple-500/60 bg-purple-500/30'
                    : 'border-[#334155] bg-[#020617]'
                "
                @click="onToggleThinking(!formThinkingEnabled)"
              >
                <span
                  class="inline-block h-3.5 w-3.5 rounded-full transition-transform"
                  :class="formThinkingEnabled ? 'translate-x-4 bg-purple-300' : 'translate-x-0.5 bg-slate-500'"
                />
              </button>
            </div>

            <div class="grid grid-cols-2 gap-2 sm:grid-cols-5">
              <button
                v-for="opt in EFFORT_OPTIONS"
                :key="opt.value"
                type="button"
                class="rounded-lg border px-2.5 py-2 text-left transition-all cursor-pointer"
                :class="
                  formReasoningEffort === opt.value
                    ? 'border-purple-500/60 bg-purple-500/15 text-purple-200'
                    : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:border-slate-600'
                "
                @click="onSelectEffort(opt.value)"
              >
                <div class="text-[11px] font-semibold">{{ opt.label }}</div>
                <div class="mt-0.5 text-[10px] opacity-75">{{ opt.desc }}</div>
              </button>
            </div>
          </div>
        </div>
      </div>

      <template #footer>
        <Button variant="outline" @click="modalOpen = false">取消</Button>
        <Button variant="primary" :disabled="savingProfile" @click="handleSaveProfile">
          <Save class="h-4 w-4" />
          <span>{{ savingProfile ? '正在保存...' : editingId ? '保存修改' : '确认添加' }}</span>
        </Button>
      </template>
    </Dialog>
  </div>
</template>
