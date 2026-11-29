<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  Bot,
  Brain,
  Check,
  CheckCircle2,
  ChevronDown,
  Edit3,
  Globe,
  Play,
  Plus,
  RefreshCw,
  Save,
  Search,
  Sparkles,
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
  activateLLMProfile,
  createLLMProfile,
  deleteLLMProfile,
  fetchLLMModels,
  getLLMUsage,
  listLLMProfiles,
  testLLMProfile,
  updateLLMProfile,
} from '@/api/client'
import { REASONING_EFFORT_META } from '@/api/fallbackData'
import type {
  LLMModelOption,
  LLMProfile,
  LLMProvider,
  LLMTestResult,
  LLMUsageResponse,
  ReasoningEffort,
} from '@/api/types'

const emit = defineEmits<{
  updated: [configured: boolean]
}>()

type LLMTab = 'pool' | 'usage'
const activeTab = ref<LLMTab>('pool')

const loading = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')

const profiles = ref<LLMProfile[]>([])
const activeProfileId = ref<string>('')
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

const testingId = ref<string | null>(null)
const activatingId = ref<string | null>(null)
const togglingId = ref<string | null>(null)
const deletingId = ref<string | null>(null)
const testResults = ref<Record<string, LLMTestResult>>({})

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
const formProxyUrl = ref('')
const formModel = ref('gpt-4o')
const formMaxTokens = ref(16384)
const formContextWindow = ref(128000)
const formThinkingEnabled = ref(false)
const formReasoningEffort = ref<ReasoningEffort>('off')
const formEnabled = ref(true)

// 模型列表拉取与可搜索下拉
const fetchingModels = ref(false)
const fetchedModels = ref<LLMModelOption[]>([])
const modelDropdownOpen = ref(false)
const modelSearchQuery = ref('')
const fetchModelsHint = ref('')
const fetchModelsError = ref('')

const MAX_TOKEN_QUICK = [8192, 16384, 32768, 65536]
const CONTEXT_WINDOW_QUICK = [64000, 128000, 200000]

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
    name: 'DeepSeek Chat',
    provider: 'openai',
    baseUrl: 'https://api.deepseek.com',
    model: 'deepseek-chat',
    thinking: false,
    effort: 'off',
  },
  {
    label: 'DeepSeek 思考',
    name: 'DeepSeek Reasoner',
    provider: 'openai',
    baseUrl: 'https://api.deepseek.com',
    model: 'deepseek-reasoner',
    thinking: true,
    effort: 'medium',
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

const configuredCount = computed(
  () => profiles.value.filter((p) => p.enabled && Boolean(p.masked_key || p.api_key)).length,
)

const activeProfile = computed(() => profiles.value.find((p) => p.id === activeProfileId.value) ?? null)

const filteredFetchedModels = computed(() => {
  const q = modelSearchQuery.value.trim().toLowerCase()
  if (!q) return fetchedModels.value
  return fetchedModels.value.filter(
    (m) =>
      m.id.toLowerCase().includes(q) ||
      (m.name && m.name.toLowerCase().includes(q)) ||
      (m.owned_by && m.owned_by.toLowerCase().includes(q)),
  )
})

function isCooldown(profile: LLMProfile): boolean {
  if (profile.healthy === false) return true
  if (!profile.cooldown_until) return false
  return new Date(profile.cooldown_until).getTime() > Date.now()
}

function resetModelPickerState() {
  fetchedModels.value = []
  modelDropdownOpen.value = false
  modelSearchQuery.value = ''
  fetchModelsHint.value = ''
  fetchModelsError.value = ''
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
  resetModelPickerState()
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
  resetModelPickerState()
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
  formProxyUrl.value = ''
  formModel.value = 'gpt-4o'
  formMaxTokens.value = 16384
  formContextWindow.value = 128000
  formThinkingEnabled.value = false
  formReasoningEffort.value = 'off'
  formEnabled.value = true
  resetModelPickerState()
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
  formProxyUrl.value = profile.proxy_url || ''
  formModel.value = profile.model
  formMaxTokens.value = profile.max_tokens || 16384
  formContextWindow.value = profile.context_window || 128000
  formThinkingEnabled.value = Boolean(profile.thinking_enabled)
  formReasoningEffort.value = profile.reasoning_effort || (profile.thinking_enabled ? 'medium' : 'off')
  formEnabled.value = profile.enabled
  resetModelPickerState()
  modalOpen.value = true
}

async function handleFetchModels() {
  fetchModelsError.value = ''
  fetchModelsHint.value = ''
  if (!formBaseUrl.value.trim()) {
    fetchModelsError.value = '请先填写 Base URL 再刷新模型列表'
    return
  }
  fetchingModels.value = true
  try {
    const list = await fetchLLMModels({
      provider: formProvider.value,
      base_url: formBaseUrl.value.trim(),
      api_key: formApiKey.value.trim() || undefined,
      profile_id: editingId.value || undefined,
      proxy_url: formProxyUrl.value.trim(),
    })
    fetchedModels.value = list
    modelSearchQuery.value = ''
    if (list.length > 0) {
      modelDropdownOpen.value = true
      fetchModelsHint.value = `已拉取 ${list.length} 个可用模型，可在下方搜索选择或继续手填自定义模型名`
    } else {
      modelDropdownOpen.value = false
      fetchModelsHint.value = '接口返回成功，但未列出模型，可直接手动输入模型名称'
    }
  } catch (err) {
    fetchModelsError.value = err instanceof Error ? err.message : '拉取模型列表失败，请检查接口地址、API Key 或代理设置'
  } finally {
    fetchingModels.value = false
  }
}

function selectFetchedModel(modelId: string) {
  formModel.value = modelId
  modelDropdownOpen.value = false
}

async function loadAll() {
  loading.value = true
  errorMsg.value = ''
  try {
    const [poolRes, usageRes] = await Promise.all([
      listLLMProfiles(),
      getLLMUsage().catch(() => ({
        total: { requests: 0, failed_requests: 0, prompt_tokens: 0, completion_tokens: 0, total_tokens: 0 },
        by_model: [],
        by_role: [],
      })),
    ])
    profiles.value = poolRes.profiles
    activeProfileId.value = poolRes.active_profile_id || ''
    usage.value = usageRes
    emit('updated', configuredCount.value > 0)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载 LLM 模型配置池失败'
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
      proxy_url: formProxyUrl.value.trim(),
      model: formModel.value.trim(),
      max_tokens: Math.max(512, Number(formMaxTokens.value) || 16384),
      context_window: Math.max(4096, Number(formContextWindow.value) || 128000),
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

async function handleActivateProfile(profile: LLMProfile) {
  activatingId.value = profile.id
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const res = await activateLLMProfile(profile.id)
    activeProfileId.value = res.active_profile_id || profile.id
    feedbackMsg.value = `已将「${profile.name}」设为当前激活模型，新建任务将默认优先选用`
    await loadAll()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '切换激活模型失败'
  } finally {
    activatingId.value = null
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

onMounted(() => {
  loadAll()
})
</script>

<template>
  <div class="space-y-6">
    <!-- 顶部标题栏 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">LLM 模型配置池</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          统一管理多模型接入、切换当前激活模型、一键拉取模型列表与用量监控；角色模型与故障转移链请在「新建评估任务」中按任务灵活配置
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <Badge v-if="activeProfile" variant="emerald">
          <Sparkles class="h-3 w-3" />
          <span>当前激活：{{ activeProfile.name }}</span>
        </Badge>
        <Badge :variant="configuredCount > 0 ? 'cyan' : 'amber'">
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

    <!-- 顶部双页签切换 -->
    <div class="flex flex-wrap items-center gap-2 border-b border-[#1E293B] pb-3">
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-xl border px-3.5 py-2 text-xs font-semibold transition-all cursor-pointer"
        :class="
          activeTab === 'pool'
            ? 'border-cyan-500/60 bg-cyan-500/15 text-cyan-200 shadow-[0_0_16px_rgba(6,182,212,0.12)]'
            : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:border-slate-600 hover:text-slate-200'
        "
        @click="activeTab = 'pool'"
      >
        <Bot class="h-3.5 w-3.5" />
        <span>模型配置池</span>
        <Badge variant="slate" class="font-mono-code text-[10px]">{{ profiles.length }}</Badge>
      </button>

      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-xl border px-3.5 py-2 text-xs font-semibold transition-all cursor-pointer"
        :class="
          activeTab === 'usage'
            ? 'border-purple-500/60 bg-purple-500/15 text-purple-200 shadow-[0_0_16px_rgba(168,85,247,0.12)]'
            : 'border-[#1E293B] bg-[#0F172A]/60 text-slate-400 hover:border-slate-600 hover:text-slate-200'
        "
        @click="activeTab = 'usage'"
      >
        <Activity class="h-3.5 w-3.5" />
        <span>用量统计</span>
        <Badge v-if="usage.total.requests > 0" variant="purple" class="font-mono-code text-[10px]">
          {{ usage.total.requests }} 次
        </Badge>
      </button>
    </div>

    <!-- 页签 2：LLM 用量统计（总计 + 按模型分类） -->
    <Card v-if="activeTab === 'usage'" class="space-y-4">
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

    <!-- 页签 1：多模型配置池（默认首屏展示） -->
    <section v-if="activeTab === 'pool'" class="space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <Bot class="h-4 w-4 text-cyan-400" />
          <h2 class="text-sm font-semibold text-slate-100">多模型配置池（{{ profiles.length }}）</h2>
        </div>
        <span class="text-[11px] text-slate-500">
          点击「设为激活模型」指定默认首选模型；密钥仅服务端保存并脱敏展示
        </span>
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
          :class="`${!profile.enabled ? 'opacity-65 ' : ''}${
            activeProfileId === profile.id
              ? 'border-emerald-500/60 bg-emerald-500/[0.04] shadow-[0_0_24px_rgba(16,185,129,0.12)]'
              : 'hover:border-cyan-500/35'
          }`"
        >
          <div class="space-y-3">
            <!-- 头部：名称 + 已激活徽章 + 启用开关 -->
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="truncate text-sm font-semibold text-slate-100">{{ profile.name }}</span>
                  <Badge
                    v-if="activeProfileId === profile.id"
                    variant="emerald"
                    class="border-emerald-400/50 bg-emerald-500/20 text-[10px] font-semibold text-emerald-200"
                  >
                    <CheckCircle2 class="h-3 w-3 text-emerald-300" />
                    <span>已激活</span>
                  </Badge>
                </div>
                <div class="mt-1.5 flex flex-wrap items-center gap-1.5">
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
                  <Badge
                    v-if="profile.proxy_url"
                    variant="slate"
                    class="text-[10px]"
                    :title="`代理：${profile.proxy_url}`"
                  >
                    <Globe class="h-3 w-3 text-cyan-400" />
                    <span>独立代理</span>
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
                <span class="text-slate-500">上下文窗口</span>
                <span class="font-mono-code text-purple-300">{{ (profile.context_window || 128000).toLocaleString() }}</span>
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
              <div v-if="profile.proxy_url" class="flex items-center justify-between gap-2">
                <span class="text-slate-500">代理地址</span>
                <span class="max-w-[180px] truncate font-mono-code text-cyan-300/90" :title="profile.proxy_url">
                  {{ profile.proxy_url }}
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
          <div class="space-y-2 border-t border-[#1E293B] pt-3">
            <div class="flex items-center justify-between gap-2">
              <Button
                v-if="activeProfileId !== profile.id"
                variant="emerald"
                size="sm"
                class="flex-1"
                :disabled="!profile.enabled || activatingId === profile.id"
                @click="handleActivateProfile(profile)"
              >
                <Sparkles class="h-3.5 w-3.5" />
                <span>{{ activatingId === profile.id ? '切换中...' : '设为激活模型' }}</span>
              </Button>
              <div
                v-else
                class="flex flex-1 items-center justify-center gap-1.5 rounded-lg border border-emerald-500/40 bg-emerald-500/12 px-3 py-1.5 text-xs font-medium text-emerald-300"
              >
                <Check class="h-3.5 w-3.5" />
                <span>当前已激活</span>
              </div>

              <Button
                variant="outline"
                size="sm"
                :disabled="testingId === profile.id"
                @click="handleTestProfile(profile)"
              >
                <Play class="h-3 w-3" />
                <span>{{ testingId === profile.id ? '测试中...' : '测试连通' }}</span>
              </Button>
            </div>

            <div class="flex items-center justify-end gap-1.5">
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

    <!-- 新增 / 编辑模型配置弹窗 -->
    <Dialog
      :open="modalOpen"
      :title="editingId ? '编辑模型配置' : '新增模型配置'"
      description="支持 OpenAI 兼容与 Anthropic 原生协议，支持一键拉取远端模型列表并按需开启深度思考"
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

          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">
              代理地址（可选，如 http://127.0.0.1:7890 或 socks5://...）
            </label>
            <Input
              v-model="formProxyUrl"
              placeholder="留空直连；仅对该模型配置生效（支持 http://、https://、socks5://）"
              class="font-mono-code text-xs"
            />
          </div>

          <!-- 模型名称 + 一键刷新下拉选择 -->
          <div class="sm:col-span-2 space-y-2">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <label class="block text-xs font-medium text-slate-200">
                模型名称（Model）<span class="text-red-400">*</span>
              </label>
              <div class="flex items-center gap-1.5">
                <Button
                  v-if="fetchedModels.length > 0"
                  variant="ghost"
                  size="sm"
                  class="h-7 px-2 text-[11px] text-cyan-300"
                  @click="modelDropdownOpen = !modelDropdownOpen"
                >
                  <span>{{ modelDropdownOpen ? '收起列表' : `展开列表 (${fetchedModels.length})` }}</span>
                  <ChevronDown class="h-3 w-3 transition-transform" :class="modelDropdownOpen && 'rotate-180'" />
                </Button>
                <Button
                  variant="cyan"
                  size="sm"
                  class="h-7 px-2.5 text-[11px]"
                  :disabled="fetchingModels"
                  @click="handleFetchModels"
                >
                  <RefreshCw class="h-3 w-3" :class="fetchingModels && 'animate-spin'" />
                  <span>{{ fetchingModels ? '拉取中...' : '刷新模型列表' }}</span>
                </Button>
              </div>
            </div>

            <Input
              v-model="formModel"
              placeholder="支持直接手填自定义模型名（如 gpt-4o / deepseek-chat），或点击上方刷新列表选择"
            />

            <p v-if="fetchModelsHint" class="text-[11px] text-emerald-400">
              {{ fetchModelsHint }}
            </p>
            <p v-if="fetchModelsError" class="text-[11px] text-red-400">
              {{ fetchModelsError }}
            </p>

            <!-- 可搜索下拉列表 -->
            <div
              v-if="modelDropdownOpen && fetchedModels.length > 0"
              class="rounded-xl border border-cyan-500/35 bg-[#020617] p-2.5 shadow-lg space-y-2"
            >
              <div class="flex items-center gap-2 rounded-lg border border-[#1E293B] bg-[#0F172A]/80 px-2.5 py-1.5">
                <Search class="h-3.5 w-3.5 shrink-0 text-slate-400" />
                <input
                  v-model="modelSearchQuery"
                  type="text"
                  placeholder="搜索模型 ID 或名称..."
                  class="w-full bg-transparent text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none"
                />
                <button
                  v-if="modelSearchQuery"
                  type="button"
                  class="text-slate-500 hover:text-slate-200 cursor-pointer"
                  @click="modelSearchQuery = ''"
                >
                  <X class="h-3.5 w-3.5" />
                </button>
              </div>

              <div class="max-h-48 space-y-1 overflow-y-auto pr-1">
                <button
                  v-for="m in filteredFetchedModels"
                  :key="m.id"
                  type="button"
                  class="flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs transition-colors cursor-pointer"
                  :class="
                    formModel === m.id
                      ? 'bg-cyan-500/15 text-cyan-200'
                      : 'text-slate-300 hover:bg-[#0F172A] hover:text-slate-100'
                  "
                  @click="selectFetchedModel(m.id)"
                >
                  <div class="min-w-0">
                    <div class="truncate font-mono-code font-medium">{{ m.id }}</div>
                    <div v-if="m.name && m.name !== m.id" class="truncate text-[10px] text-slate-400">
                      {{ m.name }}
                    </div>
                  </div>
                  <Check v-if="formModel === m.id" class="h-3.5 w-3.5 shrink-0 text-cyan-400" />
                </button>
                <div
                  v-if="!filteredFetchedModels.length"
                  class="py-3 text-center text-[11px] text-slate-500"
                >
                  未匹配到包含「{{ modelSearchQuery }}」的模型，您仍可在上方输入框手填自定义模型名
                </div>
              </div>
            </div>
          </div>

          <!-- 最大输出 Token -->
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">最大输出 Token（默认 16384）</label>
            <div class="flex flex-wrap items-center gap-2">
              <Input
                :model-value="String(formMaxTokens)"
                type="number"
                class="w-36 font-mono-code"
                @update:model-value="(v) => (formMaxTokens = Math.max(512, Number(v) || 16384))"
              />
              <div class="flex flex-wrap gap-1.5">
                <button
                  v-for="tk in MAX_TOKEN_QUICK"
                  :key="tk"
                  type="button"
                  class="rounded-md border px-2.5 py-1 font-mono-code text-xs transition-colors cursor-pointer"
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
          </div>

          <!-- 上下文窗口 Context Window -->
          <div class="sm:col-span-2">
            <div class="mb-1.5 flex flex-wrap items-center justify-between gap-1">
              <label class="block text-xs font-medium text-slate-200">上下文窗口（Context Window，默认 128000）</label>
              <span class="text-[11px] text-slate-500">用于自动上下文压缩（Compaction）阈值计算</span>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <Input
                :model-value="String(formContextWindow)"
                type="number"
                class="w-36 font-mono-code"
                @update:model-value="(v) => (formContextWindow = Math.max(4096, Number(v) || 128000))"
              />
              <div class="flex flex-wrap gap-1.5">
                <button
                  v-for="cw in CONTEXT_WINDOW_QUICK"
                  :key="cw"
                  type="button"
                  class="rounded-md border px-2.5 py-1 font-mono-code text-xs transition-colors cursor-pointer"
                  :class="
                    formContextWindow === cw
                      ? 'border-purple-500/60 bg-purple-500/15 text-purple-300'
                      : 'border-[#1E293B] bg-[#020617] text-slate-400 hover:text-slate-200'
                  "
                  @click="formContextWindow = cw"
                >
                  {{ cw }}
                </button>
              </div>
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
