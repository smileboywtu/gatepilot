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
import EmptyState from '@/components/ui/EmptyState.vue'
import LLMDailyUsageChart from '@/components/LLMDailyUsageChart.vue'
import PageHeader from '@/components/ui/PageHeader.vue'
import StatCard from '@/components/ui/StatCard.vue'
import Table from '@/components/ui/Table.vue'
import Tabs from '@/components/ui/Tabs.vue'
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
import { formatTokens, formatTokensWithExact } from '@/lib/format'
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
const formMaxTokens = ref(0)
const formContextWindow = ref(128000)
const formReasoningEffort = ref<ReasoningEffort>('default')
const formEnabled = ref(true)

// 模型列表拉取与可搜索下拉
const fetchingModels = ref(false)
const fetchedModels = ref<LLMModelOption[]>([])
const modelDropdownOpen = ref(false)
const modelSearchQuery = ref('')
const fetchModelsHint = ref('')
const fetchModelsError = ref('')

const MAX_TOKEN_QUICK: Array<{ label: string; value: number }> = [
  { label: '不限制（默认）', value: 0 },
  { label: '16K', value: 16384 },
  { label: '32K', value: 32768 },
  { label: '64K', value: 65536 },
]
const CONTEXT_WINDOW_QUICK: Array<{ label: string; value: number }> = [
  { label: '128K（默认）', value: 128000 },
  { label: '256K', value: 256000 },
  { label: '512K', value: 512000 },
  { label: '1M', value: 1000000 },
]

const EFFORT_OPTIONS: Array<{ value: ReasoningEffort; label: string; desc: string }> = [
  { value: 'default', label: '默认（不发送）', desc: '不传思考参数，遵循模型默认' },
  { value: 'off', label: '关闭 (off)', desc: '显式关闭扩展思考' },
  { value: 'low', label: '低 (low)', desc: '开启·轻量推理' },
  { value: 'medium', label: '中 (medium)', desc: '开启·均衡深度与耗时' },
  { value: 'high', label: '高 (high)', desc: '开启·复杂链路深思' },
  { value: 'max', label: '极高 (max)', desc: '开启·最大思考预算' },
]

const PRESETS: Array<{
  label: string
  name: string
  provider: LLMProvider
  baseUrl: string
  model: string
  effort: ReasoningEffort
}> = [
  {
    label: 'OpenAI GPT-4o',
    name: 'OpenAI 主力模型',
    provider: 'openai',
    baseUrl: 'https://api.openai.com/v1',
    model: 'gpt-4o',
    effort: 'default',
  },
  {
    label: 'OpenAI o3 / 推理',
    name: 'OpenAI 深度推理',
    provider: 'openai',
    baseUrl: 'https://api.openai.com/v1',
    model: 'o3-mini',
    effort: 'medium',
  },
  {
    label: 'DeepSeek',
    name: 'DeepSeek Chat',
    provider: 'openai',
    baseUrl: 'https://api.deepseek.com',
    model: 'deepseek-chat',
    effort: 'default',
  },
  {
    label: 'DeepSeek 思考',
    name: 'DeepSeek Reasoner',
    provider: 'openai',
    baseUrl: 'https://api.deepseek.com',
    model: 'deepseek-reasoner',
    effort: 'default',
  },
  {
    label: 'Anthropic Claude',
    name: 'Claude Sonnet',
    provider: 'anthropic',
    baseUrl: 'https://api.anthropic.com',
    model: 'claude-3-7-sonnet-latest',
    effort: 'medium',
  },
  {
    label: '本地 Ollama',
    name: '本地 Ollama',
    provider: 'openai',
    baseUrl: 'http://127.0.0.1:11434/v1',
    model: 'qwen2.5:14b',
    effort: 'default',
  },
]

const configuredCount = computed(
  () => profiles.value.filter((p) => p.enabled && Boolean(p.masked_key || p.api_key)).length,
)

const activeProfile = computed(() => profiles.value.find((p) => p.id === activeProfileId.value) ?? null)

const tabItems = computed(() => [
  { id: 'pool', label: '模型配置池', badge: profiles.value.length },
  {
    id: 'usage',
    label: '用量统计',
    badge: usage.value.total.requests > 0 ? `${usage.value.total.requests} 次` : undefined,
  },
])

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

function isThinkingActiveEffort(effort: ReasoningEffort): boolean {
  return effort !== 'default' && effort !== 'off'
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
  formMaxTokens.value = 0
  formContextWindow.value = 128000
  formReasoningEffort.value = 'default'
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
  formMaxTokens.value = Math.max(0, Number(profile.max_tokens) || 0)
  formContextWindow.value = profile.context_window || 128000
  formReasoningEffort.value = profile.reasoning_effort || (profile.thinking_enabled ? 'medium' : 'default')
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
      max_tokens: Math.max(0, Number(formMaxTokens.value) || 0),
      context_window: Math.max(4096, Number(formContextWindow.value) || 128000),
      thinking_enabled: isThinkingActiveEffort(formReasoningEffort.value),
      reasoning_effort: formReasoningEffort.value,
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
    <!-- 统一页头 -->
    <PageHeader
      title="LLM 模型配置池"
      subtitle="统一管理多模型接入、切换当前激活模型、一键拉取模型列表与用量监控；角色模型与故障转移链请在「新建评估任务」中按任务灵活配置"
    >
      <template #badge>
        <Badge v-if="activeProfile" variant="emerald">
          <Sparkles class="h-3 w-3" />
          <span>当前激活：{{ activeProfile.name }}</span>
        </Badge>
        <Badge :variant="configuredCount > 0 ? 'default' : 'amber'">
          {{ configuredCount > 0 ? `已就绪 ${configuredCount} 个可用模型` : '尚未配置可用 API Key' }}
        </Badge>
      </template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadAll">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
        </Button>
        <Button variant="primary" size="sm" @click="openCreateModal">
          <Plus class="h-4 w-4" />
          <span>新增模型配置</span>
        </Button>
      </template>
    </PageHeader>

    <div
      v-if="errorMsg"
      class="rounded-xl border border-red-300 bg-red-50 px-4 py-3 text-xs text-red-700"
    >
      {{ errorMsg }}
    </div>
    <div
      v-if="feedbackMsg"
      class="rounded-xl border border-emerald-300 bg-emerald-50 px-4 py-3 text-xs text-emerald-800"
    >
      {{ feedbackMsg }}
    </div>

    <!-- 顶部双页签切换 -->
    <div>
      <Tabs
        :model-value="activeTab"
        :items="tabItems"
        @update:model-value="(v) => (activeTab = v as LLMTab)"
      />
    </div>

    <!-- 页签 2：LLM 用量统计（总计 + 按模型分类） -->
    <Card v-if="activeTab === 'usage'" class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
        <div class="flex items-center gap-2">
          <Activity class="h-4 w-4 text-neutral-700" />
          <h2 class="text-sm font-semibold text-neutral-950">LLM 用量统计（总计与按模型分类）</h2>
        </div>
        <span class="text-[11px] text-neutral-500">自动采集 OpenAI 与 Anthropic 响应中的 Token 与耗时指标</span>
      </div>

      <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <StatCard
          label="总请求数"
          :value="usage.total.requests"
          :hint="usage.total.failed_requests > 0 ? `失败 ${usage.total.failed_requests} 次` : '全部成功'"
          :tone="usage.total.failed_requests > 0 ? 'red' : 'default'"
        />
        <StatCard
          label="总 Token 消耗"
          :value="formatTokens(usage.total.total_tokens)"
          :value-title="formatTokensWithExact(usage.total.total_tokens)"
          hint="累计 Prompt + Completion"
        />
        <StatCard
          label="输入 Prompt Tokens"
          :value="formatTokens(usage.total.prompt_tokens)"
          :value-title="formatTokensWithExact(usage.total.prompt_tokens)"
          tone="emerald"
        />
        <StatCard
          label="输出 Completion Tokens"
          :value="formatTokens(usage.total.completion_tokens)"
          :value-title="formatTokensWithExact(usage.total.completion_tokens)"
          tone="amber"
        />
      </div>

      <!-- 最近 30 天每日 Token 消耗走势柱状图（Y 轴单位：M） -->
      <div class="rounded-xl border border-neutral-200 bg-neutral-50/50 p-4">
        <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 class="text-xs font-semibold text-neutral-950">最近 30 天每日 Token 消耗走势</h3>
            <p class="mt-0.5 text-[11px] text-neutral-500">按天统计输入 / 输出 Token 堆叠柱状图（Y 轴单位：M）</p>
          </div>
          <Badge variant="slate" class="font-mono-code text-[11px]">近 30 天</Badge>
        </div>
        <LLMDailyUsageChart :items="usage.by_day || []" />
      </div>

      <Table v-if="usage.by_model.length">
        <thead>
          <tr class="border-b border-neutral-200 bg-neutral-100/80 text-xs font-semibold text-neutral-700">
            <th class="px-3.5 py-2.5">配置 / 模型</th>
            <th class="px-3.5 py-2.5">协议</th>
            <th class="px-3.5 py-2.5 text-right">请求 / 失败</th>
            <th class="px-3.5 py-2.5 text-right">输入 Token</th>
            <th class="px-3.5 py-2.5 text-right">输出 Token</th>
            <th class="px-3.5 py-2.5 text-right">总 Token</th>
            <th class="px-3.5 py-2.5 text-right">平均耗时</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-neutral-200 bg-white text-xs">
          <tr v-for="row in usage.by_model" :key="`${row.profile_id}-${row.model}`" class="hover:bg-neutral-50">
            <td class="px-3.5 py-2.5">
              <div class="font-medium text-neutral-950">{{ row.profile_name || row.profile_id }}</div>
              <div class="font-mono-code text-[11px] text-neutral-500">{{ row.model }}</div>
            </td>
            <td class="px-3.5 py-2.5">
              <Badge :variant="row.provider === 'anthropic' ? 'purple' : 'cyan'" class="text-[10px]">
                {{ row.provider === 'anthropic' ? 'Anthropic' : 'OpenAI' }}
              </Badge>
            </td>
            <td class="px-3.5 py-2.5 text-right font-mono-code text-neutral-800">
              {{ row.requests }}
              <span v-if="row.failed_requests > 0" class="text-red-600"> / {{ row.failed_requests }}</span>
            </td>
            <td
              class="px-3.5 py-2.5 text-right font-mono-code text-emerald-700 tabular-nums"
              :title="formatTokensWithExact(row.prompt_tokens)"
            >
              {{ formatTokens(row.prompt_tokens) }}
            </td>
            <td
              class="px-3.5 py-2.5 text-right font-mono-code text-amber-700 tabular-nums"
              :title="formatTokensWithExact(row.completion_tokens)"
            >
              {{ formatTokens(row.completion_tokens) }}
            </td>
            <td
              class="px-3.5 py-2.5 text-right font-mono-code font-semibold text-neutral-950 tabular-nums"
              :title="formatTokensWithExact(row.total_tokens)"
            >
              {{ formatTokens(row.total_tokens) }}
            </td>
            <td class="px-3.5 py-2.5 text-right font-mono-code text-neutral-500">{{ Math.round(row.avg_latency_ms || 0) }} ms</td>
          </tr>
        </tbody>
      </Table>
      <EmptyState
        v-else
        compact
        title="暂无模型调用统计"
        description="运行探索任务或测试模型连通性后将自动汇总用量。"
      />
    </Card>

    <!-- 页签 1：多模型配置池（默认首屏展示） -->
    <section v-if="activeTab === 'pool'" class="space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <Bot class="h-4 w-4 text-neutral-700" />
          <h2 class="text-sm font-semibold text-neutral-950">多模型配置池（{{ profiles.length }}）</h2>
        </div>
        <span class="text-[11px] text-neutral-500">
          点击「设为激活模型」指定默认首选模型；密钥仅服务端保存并脱敏展示
        </span>
      </div>

      <EmptyState
        v-if="!profiles.length"
        title="尚未添加任何 LLM 模型配置"
        description="点击右上角「新增模型配置」，接入 OpenAI、DeepSeek、Anthropic Claude 或本地 Ollama，即可开启 AI 自主探索。"
      >
        <template #icon>
          <Bot class="h-5 w-5" />
        </template>
        <template #action>
          <Button variant="primary" size="sm" @click="openCreateModal">
            <Plus class="h-4 w-4" />
            <span>立即新增模型配置</span>
          </Button>
        </template>
      </EmptyState>

      <div v-else class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        <Card
          v-for="profile in profiles"
          :key="profile.id"
          class="flex flex-col justify-between space-y-4 transition-colors"
          :class="`${!profile.enabled ? 'opacity-60 ' : ''}${
            activeProfileId === profile.id
              ? 'border-neutral-950 ring-1 ring-neutral-950'
              : 'hover:border-neutral-400'
          }`"
        >
          <div class="space-y-3">
            <!-- 头部：名称 + 已激活徽章 + 启用开关 -->
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="truncate text-sm font-semibold text-neutral-950">{{ profile.name }}</span>
                  <Badge
                    v-if="activeProfileId === profile.id"
                    variant="emerald"
                    class="text-[10px] font-semibold"
                  >
                    <CheckCircle2 class="h-3 w-3" />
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
                      :class="isCooldown(profile) ? 'bg-amber-600' : 'bg-emerald-600'"
                    />
                    <span>{{ isCooldown(profile) ? '冷却中' : '健康' }}</span>
                  </Badge>
                  <Badge
                    :variant="
                      REASONING_EFFORT_META[profile.reasoning_effort || (profile.thinking_enabled ? 'medium' : 'default')]?.badge ??
                      'slate'
                    "
                    class="text-[10px]"
                  >
                    <Brain class="h-3 w-3" />
                    <span>
                      {{
                        REASONING_EFFORT_META[profile.reasoning_effort || (profile.thinking_enabled ? 'medium' : 'default')]
                          ?.shortLabel ?? '思考默认'
                      }}
                    </span>
                  </Badge>
                  <Badge
                    v-if="profile.proxy_url"
                    variant="slate"
                    class="text-[10px]"
                    :title="`代理：${profile.proxy_url}`"
                  >
                    <Globe class="h-3 w-3 text-neutral-600" />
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
                    ? 'border-neutral-950 bg-neutral-950'
                    : 'border-neutral-300 bg-neutral-200'
                "
                :title="profile.enabled ? '点击禁用该模型' : '点击启用该模型'"
                @click="handleToggleEnabled(profile)"
              >
                <span
                  class="inline-block h-3.5 w-3.5 rounded-full bg-white shadow-xs transition-transform"
                  :class="profile.enabled ? 'translate-x-4' : 'translate-x-0.5'"
                />
              </button>
            </div>

            <!-- 参数明细 -->
            <div class="space-y-1.5 rounded-xl border border-neutral-200 bg-neutral-50 p-2.5 text-[11px]">
              <div class="flex items-center justify-between gap-2">
                <span class="text-neutral-500">模型</span>
                <span class="truncate font-mono-code font-medium text-neutral-950">{{ profile.model }}</span>
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="text-neutral-500">Max Tokens</span>
                <span
                  class="font-mono-code text-neutral-800 tabular-nums"
                  :title="profile.max_tokens > 0 ? formatTokensWithExact(profile.max_tokens) : '不限制（默认）'"
                >
                  {{ profile.max_tokens > 0 ? formatTokens(profile.max_tokens) : '不限制（默认）' }}
                </span>
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="text-neutral-500">上下文窗口</span>
                <span
                  class="font-mono-code text-neutral-800 tabular-nums"
                  :title="formatTokensWithExact(profile.context_window || 128000)"
                >
                  {{ formatTokens(profile.context_window || 128000) }}
                </span>
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="text-neutral-500">接口地址</span>
                <span class="max-w-[180px] truncate font-mono-code text-neutral-600" :title="profile.base_url">
                  {{ profile.base_url }}
                </span>
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="text-neutral-500">API Key</span>
                <span
                  class="font-mono-code"
                  :class="profile.masked_key ? 'text-emerald-700' : 'text-amber-700'"
                >
                  {{ profile.masked_key || '未填写' }}
                </span>
              </div>
              <div v-if="profile.proxy_url" class="flex items-center justify-between gap-2">
                <span class="text-neutral-500">代理地址</span>
                <span class="max-w-[180px] truncate font-mono-code text-neutral-700" :title="profile.proxy_url">
                  {{ profile.proxy_url }}
                </span>
              </div>
            </div>

            <!-- 冷却错误提示 -->
            <div
              v-if="profile.last_error && isCooldown(profile)"
              class="rounded-lg border border-amber-300 bg-amber-50 px-2.5 py-1.5 text-[11px] text-amber-900"
            >
              最近异常：{{ profile.last_error }}
            </div>

            <!-- 连通性测试结果 -->
            <div
              v-if="testResults[profile.id]"
              class="flex items-start gap-2 rounded-lg border px-2.5 py-2 text-[11px]"
              :class="
                testResults[profile.id].ok
                  ? 'border-emerald-300 bg-emerald-50 text-emerald-800'
                  : 'border-red-300 bg-red-50 text-red-700'
              "
            >
              <CheckCircle2 v-if="testResults[profile.id].ok" class="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-700" />
              <XCircle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0 text-red-600" />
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
          <div class="space-y-2 border-t border-neutral-200 pt-3">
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
                class="flex flex-1 items-center justify-center gap-1.5 rounded-lg border border-emerald-300 bg-emerald-50 px-3 py-1.5 text-xs font-medium text-emerald-800"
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
                class="text-red-600 hover:bg-red-50 hover:text-red-700"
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
          class="rounded-lg border border-red-300 bg-red-50 px-3.5 py-2.5 text-xs text-red-700"
        >
          {{ modalError }}
        </div>

        <!-- 快捷预设 -->
        <div class="flex flex-wrap items-center gap-1.5">
          <span class="mr-1 text-[11px] text-neutral-500">快速填入：</span>
          <button
            v-for="preset in PRESETS"
            :key="preset.label"
            type="button"
            class="rounded-md border border-neutral-200 bg-neutral-50 px-2.5 py-1 text-[11px] text-neutral-700 transition-colors hover:border-neutral-900 hover:bg-neutral-100 hover:text-neutral-950 cursor-pointer"
            @click="applyPreset(preset)"
          >
            {{ preset.label }}
          </button>
        </div>

        <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">配置名称 <span class="text-red-600">*</span></label>
            <Input v-model="formName" placeholder="例如：主力规划 Claude / 并发探测 DeepSeek" />
          </div>

          <!-- 协议选择 -->
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">协议类型</label>
            <div class="grid grid-cols-2 gap-2.5">
              <button
                type="button"
                class="rounded-xl border p-2.5 text-left transition-all cursor-pointer"
                :class="
                  formProvider === 'openai'
                    ? 'border-neutral-950 bg-neutral-50 text-neutral-950 ring-1 ring-neutral-950'
                    : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400'
                "
                @click="switchProvider('openai')"
              >
                <div class="text-xs font-semibold">OpenAI 兼容协议</div>
                <p class="mt-0.5 text-[11px] text-neutral-500">/chat/completions（OpenAI / DeepSeek / Ollama）</p>
              </button>
              <button
                type="button"
                class="rounded-xl border p-2.5 text-left transition-all cursor-pointer"
                :class="
                  formProvider === 'anthropic'
                    ? 'border-neutral-950 bg-neutral-50 text-neutral-950 ring-1 ring-neutral-950'
                    : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400'
                "
                @click="switchProvider('anthropic')"
              >
                <div class="text-xs font-semibold">Anthropic 原生协议</div>
                <p class="mt-0.5 text-[11px] text-neutral-500">/v1/messages（Claude 原生 tool_use 与 thinking）</p>
              </button>
            </div>
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">Base URL <span class="text-red-600">*</span></label>
            <Input v-model="formBaseUrl" placeholder="https://api.openai.com/v1" />
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 flex items-center justify-between text-xs font-medium text-neutral-700">
              <span>API Key</span>
              <span v-if="formMaskedKey" class="font-mono-code text-[11px] font-normal text-emerald-700">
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
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">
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
              <label class="block text-xs font-medium text-neutral-700">
                模型名称（Model）<span class="text-red-600">*</span>
              </label>
              <div class="flex items-center gap-1.5">
                <Button
                  v-if="fetchedModels.length > 0"
                  variant="ghost"
                  size="sm"
                  class="h-7 px-2 text-[11px] text-neutral-700"
                  @click="modelDropdownOpen = !modelDropdownOpen"
                >
                  <span>{{ modelDropdownOpen ? '收起列表' : `展开列表 (${fetchedModels.length})` }}</span>
                  <ChevronDown class="h-3 w-3 transition-transform" :class="modelDropdownOpen && 'rotate-180'" />
                </Button>
                <Button
                  variant="outline"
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

            <p v-if="fetchModelsHint" class="text-[11px] text-emerald-700">
              {{ fetchModelsHint }}
            </p>
            <p v-if="fetchModelsError" class="text-[11px] text-red-700">
              {{ fetchModelsError }}
            </p>

            <!-- 可搜索下拉列表 -->
            <div
              v-if="modelDropdownOpen && fetchedModels.length > 0"
              class="space-y-2 rounded-xl border border-neutral-300 bg-white p-2.5 shadow-md"
            >
              <div class="flex items-center gap-2 rounded-lg border border-neutral-200 bg-neutral-50 px-2.5 py-1.5">
                <Search class="h-3.5 w-3.5 shrink-0 text-neutral-400" />
                <input
                  v-model="modelSearchQuery"
                  type="text"
                  placeholder="搜索模型 ID 或名称..."
                  class="w-full bg-transparent text-xs text-neutral-950 placeholder:text-neutral-400 focus:outline-none"
                />
                <button
                  v-if="modelSearchQuery"
                  type="button"
                  class="text-neutral-400 hover:text-neutral-700 cursor-pointer"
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
                      ? 'bg-neutral-950 text-white'
                      : 'text-neutral-700 hover:bg-neutral-100 hover:text-neutral-950'
                  "
                  @click="selectFetchedModel(m.id)"
                >
                  <div class="min-w-0">
                    <div class="truncate font-mono-code font-medium">{{ m.id }}</div>
                    <div
                      v-if="m.name && m.name !== m.id"
                      class="truncate text-[10px]"
                      :class="formModel === m.id ? 'text-neutral-300' : 'text-neutral-500'"
                    >
                      {{ m.name }}
                    </div>
                  </div>
                  <Check v-if="formModel === m.id" class="h-3.5 w-3.5 shrink-0 text-white" />
                </button>
                <div
                  v-if="!filteredFetchedModels.length"
                  class="py-3 text-center text-[11px] text-neutral-500"
                >
                  未匹配到包含「{{ modelSearchQuery }}」的模型，您仍可在上方输入框手填自定义模型名
                </div>
              </div>
            </div>
          </div>

          <!-- 最大输出 Token -->
          <div class="sm:col-span-2">
            <div class="mb-1.5 flex flex-wrap items-center justify-between gap-1">
              <label class="block text-xs font-medium text-neutral-700">最大输出 Token（0 = 不限制 / 随模型默认）</label>
              <span class="text-[11px] text-neutral-500">OpenAI 设为 0 时不发送该字段；Anthropic 必传，设为 0 时自动按 32K 兜底</span>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <Input
                :model-value="String(formMaxTokens)"
                type="number"
                class="w-36 font-mono-code"
                @update:model-value="(v) => (formMaxTokens = Math.max(0, Number(v) || 0))"
              />
              <div class="flex flex-wrap gap-1.5">
                <button
                  v-for="tk in MAX_TOKEN_QUICK"
                  :key="tk.value"
                  type="button"
                  class="rounded-md border px-2.5 py-1 font-mono-code text-xs transition-colors cursor-pointer"
                  :class="
                    formMaxTokens === tk.value
                      ? 'border-neutral-950 bg-neutral-950 text-white'
                      : 'border-neutral-200 bg-neutral-50 text-neutral-700 hover:border-neutral-400 hover:text-neutral-950'
                  "
                  :title="tk.value === 0 ? '0（不发送 max_tokens，随模型默认）' : `${tk.value.toLocaleString()} tokens`"
                  @click="formMaxTokens = tk.value"
                >
                  {{ tk.label }}
                </button>
              </div>
            </div>
          </div>

          <!-- 上下文窗口 Context Window -->
          <div class="sm:col-span-2">
            <div class="mb-1.5 flex flex-wrap items-center justify-between gap-1">
              <label class="block text-xs font-medium text-neutral-700">上下文窗口（Context Window，默认 128K / 128000）</label>
              <span class="text-[11px] text-neutral-500">可自由修改；用于自动上下文压缩（Compaction）阈值计算</span>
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
                  :key="cw.value"
                  type="button"
                  class="rounded-md border px-2.5 py-1 font-mono-code text-xs transition-colors cursor-pointer"
                  :class="
                    formContextWindow === cw.value
                      ? 'border-neutral-950 bg-neutral-950 text-white'
                      : 'border-neutral-200 bg-neutral-50 text-neutral-700 hover:border-neutral-400 hover:text-neutral-950'
                  "
                  :title="`${cw.value.toLocaleString()} tokens`"
                  @click="formContextWindow = cw.value"
                >
                  {{ cw.label }}
                </button>
              </div>
            </div>
          </div>

          <!-- 深度思考与思考强度 -->
          <div class="sm:col-span-2 space-y-3 rounded-xl border border-neutral-200 bg-neutral-50 p-3.5">
            <div class="flex items-start justify-between gap-2">
              <div class="flex items-center gap-2">
                <Brain class="h-4 w-4 text-neutral-700" />
                <div>
                  <div class="text-xs font-semibold text-neutral-950">深度思考与推理强度（Thinking / Reasoning）</div>
                  <div class="text-[11px] text-neutral-500">
                    选「默认（不发送）」时请求体不附带任何思考参数（兼容 DeepSeek / GPT-4o / 中转站）；选「低~极高」时自动映射 OpenAI
                    <code class="font-mono-code text-neutral-800">reasoning_effort</code> 或 Anthropic
                    <code class="font-mono-code text-neutral-800">thinking.budget_tokens</code>
                  </div>
                </div>
              </div>
              <Badge :variant="REASONING_EFFORT_META[formReasoningEffort]?.badge ?? 'slate'" class="shrink-0 text-[10px]">
                {{ REASONING_EFFORT_META[formReasoningEffort]?.shortLabel ?? formReasoningEffort }}
              </Badge>
            </div>

            <div class="grid grid-cols-2 gap-2 sm:grid-cols-3">
              <button
                v-for="opt in EFFORT_OPTIONS"
                :key="opt.value"
                type="button"
                class="rounded-lg border px-2.5 py-2 text-left transition-all cursor-pointer"
                :class="
                  formReasoningEffort === opt.value
                    ? 'border-neutral-950 bg-neutral-950 text-white'
                    : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400 hover:text-neutral-950'
                "
                @click="formReasoningEffort = opt.value"
              >
                <div class="text-[11px] font-semibold">{{ opt.label }}</div>
                <div
                  class="mt-0.5 text-[10px]"
                  :class="formReasoningEffort === opt.value ? 'text-neutral-300' : 'text-neutral-500'"
                >
                  {{ opt.desc }}
                </div>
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
