<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  ArrowDown,
  ArrowUp,
  Check,
  ChevronDown,
  ChevronUp,
  Clock,
  Code2,
  Cpu,
  GitBranch,
  Play,
  Plus,
  RotateCcw,
  ShieldAlert,
  ShieldCheck,
  Sliders,
  Sparkles,
  Target,
  X,
} from 'lucide-vue-next'
import Dialog from '@/components/ui/Dialog.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Badge from '@/components/ui/Badge.vue'
import { createTask, getInterceptConfig, getSystemSettings, getTemplates, listLLMProfiles } from '@/api/client'
import {
  DEFAULT_PRIMARY_OBJECTIVE,
  FALLBACK_PRESETS,
  FALLBACK_TEMPLATES,
  INTERCEPT_MODE_META,
} from '@/api/fallbackData'
import type {
  CreateTaskDraft,
  InterceptMode,
  LLMProfile,
  SystemSettings,
  Task,
  TemplatePreset,
  TestTemplate,
} from '@/api/types'

const props = defineProps<{
  open: boolean
  initialDraft?: CreateTaskDraft | null
}>()

const emit = defineEmits<{
  close: []
  created: [task: Task]
}>()

const templates = ref<TestTemplate[]>(FALLBACK_TEMPLATES)
const presets = ref<TemplatePreset[]>(FALLBACK_PRESETS)
const llmProfiles = ref<LLMProfile[]>([])
const activeProfileId = ref<string>('')
const globalSettings = ref<SystemSettings>({
  default_worker_concurrency: 5,
  default_timeout_minutes: 0,
  wrapup_grace_seconds: 15,
})

// Section 1: Primary
const targetUrl = ref('')
const taskName = ref('')
const draftCompany = ref('')
const nameManuallyEdited = ref(false)
const primaryObjective = ref<string>(DEFAULT_PRIMARY_OBJECTIVE)

// Section 2: Templates
const selectedTemplateIds = ref<string[]>(
  FALLBACK_TEMPLATES.filter((t) => t.default_checked).map((t) => t.id),
)
const activePresetId = ref<string | null>(null)

// Section 3: LLM Model Chain & Role Overrides (Basic Config)
const taskLlmChain = ref<string[]>([])
const addChainProfileId = ref<string>('')
const plannerProfileId = ref<string>('')
const workerProfileId = ref<string>('')
const retesterProfileId = ref<string>('')

// Section 4: Optional Note & HAR/cURL
const note = ref('')
const showHarInput = ref(false)
const harOrCurl = ref('')

// Section 5: Collapsible Advanced Bar
const showAdvanced = ref(false)
const defaultInterceptMode = ref<InterceptMode>('off')
const interceptMode = ref<InterceptMode>('off')
const workerConcurrency = ref<number>(5)
const timeoutMinutes = ref<number>(0)
const plannerIntervalMinutes = ref<number>(10)
const PLANNER_INTERVAL_QUICK = [10, 15, 20, 30]

// Guardrails & Traffic Dyeing (inside Advanced Bar)
const allowedHostsText = ref('')
const hostsManuallyEdited = ref(false)
const maxQps = ref(5)
const maxRequests = ref(0)
const dyeHeader = ref('X-GatePilot-Dye')
const dyeValue = ref('gatepilot-oss-eval')

const submitting = ref(false)
const errorMsg = ref('')

const TIMEOUT_QUICK = [0, 30, 60, 120]

const INTERCEPT_OPTIONS: Array<{
  value: InterceptMode
  title: string
  subtitle: string
  badge: 'slate' | 'amber' | 'purple'
}> = [
  {
    value: 'off',
    title: '关闭（全自动）',
    subtitle: '适合本地靶场快速探索',
    badge: 'slate',
  },
  {
    value: 'manual',
    title: '人工审批放行',
    subtitle: '命中高危规则时挂起等待确认',
    badge: 'amber',
  },
  {
    value: 'custody',
    title: 'Agent 高危托管',
    subtitle: '由风控 Agent 结合红线自动研判',
    badge: 'purple',
  },
]

const quickNotes = [
  '重点测 H5 拉新页和发码接口，不要压测主站',
  '重点排查旧版注册接口是否存在验证码或频控缺失',
  '优先验证邮箱注册流程与别名绕过情况',
]

const enabledProfiles = computed(() => llmProfiles.value.filter((p) => p.enabled))

const availableForChain = computed(() =>
  enabledProfiles.value.filter((p) => !taskLlmChain.value.includes(p.id)),
)

const activeProfile = computed(
  () => llmProfiles.value.find((p) => p.id === activeProfileId.value) ?? null,
)

const primaryTaskModelLabel = computed(() => {
  const firstId = taskLlmChain.value[0] || activeProfileId.value
  const found = llmProfiles.value.find((p) => p.id === firstId)
  if (found) return found.name
  return enabledProfiles.value[0]?.name || '激活模型'
})

const modalTitle = computed(() => (props.initialDraft?.name ? '克隆并新建评估任务' : '新建评估任务'))

function getProfileById(id: string): LLMProfile | undefined {
  return llmProfiles.value.find((p) => p.id === id)
}

function extractHost(rawUrl: string): string {
  const trimmed = rawUrl.trim()
  if (!trimmed) return ''
  try {
    const normalized = /^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`
    return new URL(normalized).host
  } catch {
    return trimmed.split('/')[0] ?? ''
  }
}

watch(targetUrl, (val) => {
  const host = extractHost(val)
  if (!hostsManuallyEdited.value) {
    allowedHostsText.value = host
  }
  if (!nameManuallyEdited.value) {
    taskName.value = host ? `${host} 注册防护评估` : ''
  }
})

function resetFormToDefaults(defaultActiveId: string) {
  errorMsg.value = ''
  targetUrl.value = ''
  taskName.value = ''
  draftCompany.value = ''
  nameManuallyEdited.value = false
  primaryObjective.value = DEFAULT_PRIMARY_OBJECTIVE
  activePresetId.value = null
  selectedTemplateIds.value = templates.value.filter((t) => t.default_checked).map((t) => t.id)
  note.value = ''
  harOrCurl.value = ''
  showHarInput.value = false
  showAdvanced.value = false
  interceptMode.value = defaultInterceptMode.value
  workerConcurrency.value = globalSettings.value.default_worker_concurrency || 5
  timeoutMinutes.value = Math.max(0, Number(globalSettings.value.default_timeout_minutes) || 0)
  plannerIntervalMinutes.value = 10
  taskLlmChain.value = defaultActiveId ? [defaultActiveId] : []
  addChainProfileId.value = ''
  plannerProfileId.value = ''
  workerProfileId.value = ''
  retesterProfileId.value = ''
  allowedHostsText.value = ''
  hostsManuallyEdited.value = false
  maxQps.value = 5
  maxRequests.value = 0
  dyeHeader.value = 'X-GatePilot-Dye'
  dyeValue.value = 'gatepilot-oss-eval'
}

function applyInitialDraft(draft: CreateTaskDraft, validProfileIds: Set<string>, defaultActiveId: string) {
  if (draft.name) {
    nameManuallyEdited.value = true
    taskName.value = draft.name
  } else {
    nameManuallyEdited.value = false
  }
  if (draft.allowed_hosts?.length) {
    hostsManuallyEdited.value = true
    allowedHostsText.value = draft.allowed_hosts.join(', ')
  } else {
    hostsManuallyEdited.value = false
  }
  if (draft.target_url) {
    targetUrl.value = draft.target_url
    const host = extractHost(draft.target_url)
    if (!draft.name) {
      taskName.value = host ? `${host} 注册防护评估` : ''
    }
    if (!draft.allowed_hosts?.length) {
      allowedHostsText.value = host
    }
  }
  if (draft.company) {
    draftCompany.value = draft.company
  }
  if (draft.primary_objective) {
    primaryObjective.value = draft.primary_objective
  }
  if (draft.template_ids?.length) {
    const validTplIds = new Set(templates.value.map((t) => t.id))
    const filtered = draft.template_ids.filter((id) => validTplIds.has(id))
    if (filtered.length) {
      selectedTemplateIds.value = filtered
      activePresetId.value = null
    }
  }
  if (draft.note) {
    note.value = draft.note
  }
  if (draft.har_or_curl) {
    harOrCurl.value = draft.har_or_curl
    showHarInput.value = true
  }
  if (draft.intercept_mode) {
    interceptMode.value = draft.intercept_mode
  }
  if (draft.worker_concurrency) {
    workerConcurrency.value = Math.min(8, Math.max(1, draft.worker_concurrency))
  }
  if (typeof draft.timeout_minutes === 'number') {
    timeoutMinutes.value = Math.min(240, Math.max(0, draft.timeout_minutes))
  }
  if (typeof draft.planner_interval_seconds === 'number' && draft.planner_interval_seconds > 0) {
    plannerIntervalMinutes.value = Math.min(120, Math.max(10, Math.round(draft.planner_interval_seconds / 60)))
  }
  if (draft.max_qps) {
    maxQps.value = Math.max(1, draft.max_qps)
  }
  if (typeof draft.max_requests === 'number') {
    maxRequests.value = Math.max(0, draft.max_requests)
  }
  if (draft.dye_header) {
    dyeHeader.value = draft.dye_header
  }
  if (draft.dye_value) {
    dyeValue.value = draft.dye_value
  }
  if (draft.llm_chain?.length) {
    const filteredChain = draft.llm_chain.filter((id) => validProfileIds.has(id))
    taskLlmChain.value = filteredChain.length ? filteredChain : defaultActiveId ? [defaultActiveId] : []
  }
  if (draft.planner_profile_id && validProfileIds.has(draft.planner_profile_id)) {
    plannerProfileId.value = draft.planner_profile_id
  }
  if (draft.worker_profile_id && validProfileIds.has(draft.worker_profile_id)) {
    workerProfileId.value = draft.worker_profile_id
  }
  if (draft.retester_profile_id && validProfileIds.has(draft.retester_profile_id)) {
    retesterProfileId.value = draft.retester_profile_id
  }
}

watch(
  () => props.open,
  async (isOpen) => {
    if (!isOpen) return
    errorMsg.value = ''
    const [tplRes, poolRes, settingsRes, interceptRes] = await Promise.all([
      getTemplates(),
      listLLMProfiles().catch(() => ({
        profiles: [],
        active_profile_id: '',
        routing: { default_chain: [], planner_profile_id: '', worker_profile_id: '', retester_profile_id: '' },
      })),
      getSystemSettings().catch(() => ({
        default_worker_concurrency: 5,
        default_timeout_minutes: 0,
        wrapup_grace_seconds: 15,
      })),
      getInterceptConfig().catch(() => null),
    ])

    templates.value = tplRes.templates
    presets.value = tplRes.presets
    llmProfiles.value = poolRes.profiles
    activeProfileId.value = poolRes.active_profile_id || ''
    globalSettings.value = settingsRes

    if (interceptRes?.default_mode) {
      defaultInterceptMode.value = interceptRes.default_mode
    }

    const defaultActive =
      poolRes.active_profile_id && poolRes.profiles.some((p) => p.id === poolRes.active_profile_id && p.enabled)
        ? poolRes.active_profile_id
        : poolRes.profiles.find((p) => p.enabled)?.id || ''

    const validIds = new Set(poolRes.profiles.map((p) => p.id))

    resetFormToDefaults(defaultActive)
    if (props.initialDraft) {
      applyInitialDraft(props.initialDraft, validIds, defaultActive)
    }
  },
)

function addToTaskChain() {
  const id = addChainProfileId.value
  if (!id || taskLlmChain.value.includes(id)) return
  taskLlmChain.value = [...taskLlmChain.value, id]
  addChainProfileId.value = ''
}

function toggleChainProfile(id: string) {
  if (taskLlmChain.value.includes(id)) {
    taskLlmChain.value = taskLlmChain.value.filter((item) => item !== id)
  } else {
    taskLlmChain.value = [...taskLlmChain.value, id]
  }
}

function moveChainItem(index: number, delta: -1 | 1) {
  const target = index + delta
  if (target < 0 || target >= taskLlmChain.value.length) return
  const next = [...taskLlmChain.value]
  const tmp = next[index]
  next[index] = next[target]
  next[target] = tmp
  taskLlmChain.value = next
}

function removeChainItem(id: string) {
  taskLlmChain.value = taskLlmChain.value.filter((item) => item !== id)
}

function applyPreset(preset: TemplatePreset) {
  activePresetId.value = preset.id
  selectedTemplateIds.value = [...preset.template_ids]
}

function toggleTemplate(id: string) {
  activePresetId.value = null
  if (selectedTemplateIds.value.includes(id)) {
    selectedTemplateIds.value = selectedTemplateIds.value.filter((item) => item !== id)
  } else {
    selectedTemplateIds.value = [...selectedTemplateIds.value, id]
  }
}

function selectAllTemplates() {
  activePresetId.value = null
  selectedTemplateIds.value = templates.value.map((t) => t.id)
}

function clearTemplates() {
  activePresetId.value = null
  selectedTemplateIds.value = []
}

async function handleSubmit() {
  errorMsg.value = ''
  const rawUrl = targetUrl.value.trim()
  if (!rawUrl) {
    errorMsg.value = '请先填写目标 URL 或域名'
    return
  }
  if (selectedTemplateIds.value.length === 0) {
    errorMsg.value = '请至少勾选 1 个测试模板'
    return
  }

  const normalizedUrl = /^https?:\/\//i.test(rawUrl) ? rawUrl : `https://${rawUrl}`
  const parsedHosts = allowedHostsText.value
    .split(/[\n,，]+/)
    .map((h) => h.trim())
    .filter(Boolean)

  submitting.value = true
  try {
    const created = await createTask({
      name: taskName.value.trim() || `${extractHost(normalizedUrl)} 注册防护评估`,
      company: draftCompany.value.trim() || undefined,
      target_url: normalizedUrl,
      primary_objective: primaryObjective.value.trim() || DEFAULT_PRIMARY_OBJECTIVE,
      intercept_mode: interceptMode.value,
      template_ids: selectedTemplateIds.value,
      note: note.value.trim() || undefined,
      har_or_curl: harOrCurl.value.trim() || undefined,
      allowed_hosts: parsedHosts.length ? parsedHosts : [extractHost(normalizedUrl)],
      max_qps: Number(maxQps.value) || 5,
      max_requests: Math.max(0, Number(maxRequests.value) || 0),
      dye_header: dyeHeader.value.trim() || 'X-GatePilot-Dye',
      dye_value: dyeValue.value.trim() || 'gatepilot-oss-eval',
      worker_concurrency: Math.min(8, Math.max(1, Number(workerConcurrency.value) || 5)),
      timeout_minutes: Math.min(240, Math.max(0, Number(timeoutMinutes.value) || 0)),
      planner_interval_seconds: Math.max(600, Math.round((Number(plannerIntervalMinutes.value) || 10) * 60)),
      llm_chain: taskLlmChain.value.length ? taskLlmChain.value : undefined,
      planner_profile_id: plannerProfileId.value || undefined,
      worker_profile_id: workerProfileId.value || undefined,
      retester_profile_id: retesterProfileId.value || undefined,
      auto_start: true,
    })
    emit('created', created)
    emit('close')
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '创建任务失败，请检查后端服务状态'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <Dialog
    :open="open"
    :title="modalTitle"
    description="单屏极速配置：输入目标地址与红队主目标，勾选战术模板即可一键启动 AI 自主探索"
    max-width-class="max-w-3xl"
    @close="emit('close')"
  >
    <div class="space-y-4">
      <!-- 错误提示 -->
      <div
        v-if="errorMsg"
        class="rounded-lg border border-red-300 bg-red-50 px-3.5 py-2 text-xs text-red-700"
      >
        {{ errorMsg }}
      </div>

      <!-- Section 1: 核心目标信息 -->
      <div class="space-y-3 rounded-xl border border-neutral-200 bg-neutral-50 p-3.5">
        <div>
          <label class="mb-1.5 flex items-center gap-1.5 text-xs font-semibold text-neutral-950">
            <Target class="h-3.5 w-3.5 text-neutral-700" />
            <span>目标 URL 或域名</span>
            <span class="text-red-600">*</span>
          </label>
          <Input
            v-model="targetUrl"
            placeholder="例如：https://app.example.com/signup 或 http://127.0.0.1:8080/lab"
          />
        </div>

        <div>
          <label class="mb-1 block text-[11px] font-medium text-neutral-700">任务名称</label>
          <Input
            v-model="taskName"
            placeholder="自动根据目标域名生成，可自定义"
            @input="nameManuallyEdited = true"
          />
        </div>

        <div>
          <div class="mb-1 flex items-center justify-between gap-2">
            <label class="flex items-center gap-1.5 text-[11px] font-medium text-neutral-700">
              <Sparkles class="h-3 w-3 text-neutral-700" />
              <span>顶层突破目标（红队主目标）</span>
            </label>
            <button
              v-if="primaryObjective !== DEFAULT_PRIMARY_OBJECTIVE"
              type="button"
              class="inline-flex items-center gap-1 text-[11px] text-neutral-600 hover:text-neutral-950 cursor-pointer"
              @click="primaryObjective = DEFAULT_PRIMARY_OBJECTIVE"
            >
              <RotateCcw class="h-3 w-3" />
              <span>恢复默认</span>
            </button>
          </div>
          <Input
            v-model="primaryObjective"
            placeholder="描述本次红队评估的终极突破目标，Planner 将围绕此主目标串联攻击链"
          />
        </div>
      </div>

      <!-- Section 2: 场景预设 + 7 项中文战术模板 -->
      <div class="space-y-2.5 rounded-xl border border-neutral-200 bg-neutral-50 p-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-xs font-semibold text-neutral-950">战术模板</span>
            <Badge variant="default" class="font-mono-code text-[10px]">
              {{ selectedTemplateIds.length }}/{{ templates.length }}
            </Badge>
            <span class="mx-0.5 text-neutral-300">|</span>
            <button
              v-for="preset in presets"
              :key="preset.id"
              type="button"
              class="rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors cursor-pointer"
              :class="
                activePresetId === preset.id
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-900 hover:text-neutral-950'
              "
              :title="preset.description"
              @click="applyPreset(preset)"
            >
              {{ preset.name }}
            </button>
          </div>

          <div class="flex items-center gap-2 text-[11px]">
            <button type="button" class="font-medium text-neutral-900 hover:underline cursor-pointer" @click="selectAllTemplates">
              全选
            </button>
            <span class="text-neutral-300">/</span>
            <button type="button" class="text-neutral-500 hover:text-neutral-900 cursor-pointer" @click="clearTemplates">
              清空
            </button>
          </div>
        </div>

        <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <button
            v-for="tpl in templates"
            :key="tpl.id"
            type="button"
            class="group flex items-start gap-2.5 rounded-lg border px-3 py-2 text-left transition-all cursor-pointer"
            :class="
              selectedTemplateIds.includes(tpl.id)
                ? 'border-neutral-950 bg-white ring-1 ring-neutral-950'
                : 'border-neutral-200 bg-white hover:border-neutral-400'
            "
            @click="toggleTemplate(tpl.id)"
          >
            <span
              class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors"
              :class="
                selectedTemplateIds.includes(tpl.id)
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-neutral-300 bg-white'
              "
            >
              <Check v-if="selectedTemplateIds.includes(tpl.id)" class="h-3 w-3 stroke-[3]" />
            </span>
            <div class="min-w-0 flex-1">
              <div class="flex items-center justify-between gap-1.5">
                <span class="truncate text-xs font-medium text-neutral-950">{{ tpl.name }}</span>
                <Badge variant="slate" class="shrink-0 text-[10px]">{{ tpl.category }}</Badge>
              </div>
              <p class="mt-0.5 line-clamp-1 text-[11px] text-neutral-500" :title="tpl.description">
                {{ tpl.description }}
              </p>
            </div>
          </button>
        </div>
      </div>

      <!-- Section 3: LLM 模型链与角色模型（基础配置） -->
      <div class="space-y-2.5 rounded-xl border border-neutral-200 bg-neutral-50 p-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <GitBranch class="h-3.5 w-3.5 text-neutral-700" />
            <span class="text-xs font-semibold text-neutral-950">LLM 模型链与角色模型</span>
            <Badge variant="emerald" class="text-[10px]">
              {{ primaryTaskModelLabel }}<span v-if="taskLlmChain.length > 1"> +{{ taskLlmChain.length - 1 }}</span>
            </Badge>
          </div>
          <div v-if="availableForChain.length" class="flex items-center gap-1.5">
            <select
              v-model="addChainProfileId"
              class="rounded-lg border border-neutral-300 bg-white px-2 py-1 text-[11px] text-neutral-950 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
            >
              <option value="">添加备选模型...</option>
              <option v-for="p in availableForChain" :key="p.id" :value="p.id">
                {{ p.name }} ({{ p.model }})
              </option>
            </select>
            <Button variant="outline" size="sm" class="h-7 px-2 text-[11px]" :disabled="!addChainProfileId" @click="addToTaskChain">
              <Plus class="h-3 w-3" />
              <span>加入链</span>
            </Button>
          </div>
        </div>

        <div v-if="!enabledProfiles.length" class="rounded-lg border border-amber-300 bg-amber-50 px-3 py-2 text-[11px] text-amber-900">
          暂未配置已启用的 LLM 模型，请先前往侧边栏「LLM 配置」添加模型。
        </div>

        <template v-else>
          <div class="flex flex-wrap gap-1.5">
            <button
              v-for="p in enabledProfiles"
              :key="p.id"
              type="button"
              class="rounded-md border px-2 py-1 text-[11px] transition-colors cursor-pointer"
              :class="
                taskLlmChain.includes(p.id)
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400 hover:text-neutral-950'
              "
              @click="toggleChainProfile(p.id)"
            >
              <span
                v-if="taskLlmChain.includes(p.id)"
                class="mr-1 font-mono-code text-neutral-300"
              >
                #{{ taskLlmChain.indexOf(p.id) + 1 }}
              </span>
              <span>{{ p.name }}</span>
              <span
                v-if="p.id === activeProfileId"
                class="ml-1 text-[10px]"
                :class="taskLlmChain.includes(p.id) ? 'text-emerald-300' : 'text-emerald-700'"
              >
                (已激活)
              </span>
            </button>
          </div>

          <div v-if="taskLlmChain.length" class="space-y-1">
            <div
              v-for="(profileId, idx) in taskLlmChain"
              :key="profileId"
              class="flex items-center justify-between gap-2 rounded-lg border border-neutral-200 bg-white px-2.5 py-1.5"
            >
              <div class="flex min-w-0 items-center gap-2">
                <span
                  class="flex h-5 w-5 shrink-0 items-center justify-center rounded-full font-mono-code text-[11px] font-semibold"
                  :class="
                    idx === 0
                      ? 'bg-neutral-950 text-white'
                      : 'bg-neutral-200 text-neutral-700'
                  "
                >
                  {{ idx + 1 }}
                </span>
                <span class="truncate text-xs font-medium text-neutral-950">
                  {{ getProfileById(profileId)?.name || profileId }}
                </span>
                <span class="hidden truncate font-mono-code text-[11px] text-neutral-500 sm:inline">
                  {{ getProfileById(profileId)?.model }}
                </span>
                <Badge v-if="idx === 0" variant="cyan" class="text-[10px]">首选</Badge>
                <Badge v-else variant="slate" class="text-[10px]">备选 #{{ idx }}</Badge>
              </div>
              <div class="flex shrink-0 items-center gap-0.5">
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-6 w-6 p-0"
                  :disabled="idx === 0"
                  title="上移优先级"
                  @click="moveChainItem(idx, -1)"
                >
                  <ArrowUp class="h-3 w-3" />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-6 w-6 p-0"
                  :disabled="idx === taskLlmChain.length - 1"
                  title="下移优先级"
                  @click="moveChainItem(idx, 1)"
                >
                  <ArrowDown class="h-3 w-3" />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-6 w-6 p-0 text-red-600 hover:bg-red-50 hover:text-red-700"
                  title="从链中移除"
                  @click="removeChainItem(profileId)"
                >
                  <X class="h-3 w-3" />
                </Button>
              </div>
            </div>
          </div>
          <p v-else class="text-[11px] text-neutral-500">
            未显式选择时将自动使用当前已激活模型（{{ activeProfile?.name || '池中首个可用模型' }}）。
          </p>

          <!-- 角色专属模型覆盖（可选，3 列紧凑布局） -->
          <div class="grid grid-cols-1 gap-2 border-t border-neutral-200 pt-2.5 sm:grid-cols-3">
            <div>
              <label class="mb-1 block text-[11px] font-medium text-neutral-700">Planner 主控模型</label>
              <select
                v-model="plannerProfileId"
                class="w-full rounded-lg border border-neutral-300 bg-white px-2.5 py-1.5 text-xs text-neutral-950 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
              >
                <option value="">跟随本任务 LLM 链</option>
                <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                  {{ p.name }} ({{ p.model }})
                </option>
              </select>
            </div>
            <div>
              <label class="mb-1 block text-[11px] font-medium text-neutral-700">Worker 执行模型</label>
              <select
                v-model="workerProfileId"
                class="w-full rounded-lg border border-neutral-300 bg-white px-2.5 py-1.5 text-xs text-neutral-950 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
              >
                <option value="">跟随本任务 LLM 链</option>
                <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                  {{ p.name }} ({{ p.model }})
                </option>
              </select>
            </div>
            <div>
              <label class="mb-1 block text-[11px] font-medium text-neutral-700">Retester 复测模型</label>
              <select
                v-model="retesterProfileId"
                class="w-full rounded-lg border border-neutral-300 bg-white px-2.5 py-1.5 text-xs text-neutral-950 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
              >
                <option value="">跟随本任务 LLM 链</option>
                <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                  {{ p.name }} ({{ p.model }})
                </option>
              </select>
            </div>
          </div>
        </template>
      </div>

      <!-- Section 4: 补充说明（1 行） + HAR/cURL 折叠开关 -->
      <div class="space-y-2.5 rounded-xl border border-neutral-200 bg-neutral-50 p-3.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <label class="text-xs font-medium text-neutral-700">
            补充说明（可选，第 0 轮自动抽取为硬约束）
          </label>
          <button
            type="button"
            class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer"
            :class="
              showHarInput || harOrCurl.trim()
                ? 'border-neutral-950 bg-neutral-950 text-white'
                : 'border-neutral-300 bg-white text-neutral-700 hover:border-neutral-900 hover:text-neutral-950'
            "
            @click="showHarInput = !showHarInput"
          >
            <Code2 class="h-3 w-3" />
            <span>{{ showHarInput ? '收起 HAR / cURL 线索' : '粘贴 HAR / cURL 线索' }}</span>
          </button>
        </div>

        <Input
          v-model="note"
          placeholder="例如：重点测 H5 拉新页和发码接口，禁止压测 /pay 与生产短信接口..."
        />

        <div class="flex flex-wrap gap-1.5">
          <button
            v-for="sample in quickNotes"
            :key="sample"
            type="button"
            class="rounded-md border border-neutral-200 bg-white px-2 py-0.5 text-[10px] text-neutral-600 transition-colors hover:border-neutral-900 hover:text-neutral-950 cursor-pointer"
            @click="note = sample"
          >
            + {{ sample }}
          </button>
        </div>

        <div v-if="showHarInput" class="pt-1">
          <textarea
            v-model="harOrCurl"
            rows="3"
            placeholder="直接粘贴注册或发码请求的 cURL 命令，或浏览器导出的 HAR JSON 片段，帮助 AI 更快定位隐藏接口"
            class="w-full rounded-lg border border-neutral-300 bg-white px-3 py-2 font-mono-code text-xs text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
          />
        </div>
      </div>

      <!-- Section 5: 折叠式高级配置条（并发 / 总超时 / 拦截模式 / 护栏与染色） -->
      <div class="rounded-xl border border-neutral-300 bg-neutral-50">
        <button
          type="button"
          class="flex w-full items-center justify-between gap-2 px-3.5 py-2.5 text-left cursor-pointer"
          @click="showAdvanced = !showAdvanced"
        >
          <div class="flex flex-wrap items-center gap-1.5">
            <Sliders class="h-3.5 w-3.5 shrink-0 text-neutral-700" />
            <span class="text-xs font-semibold text-neutral-950">高级配置</span>
            <Badge variant="default" class="font-mono-code text-[10px]">
              {{ workerConcurrency }}W · {{ timeoutMinutes }}m
            </Badge>
            <Badge :variant="INTERCEPT_MODE_META[interceptMode].badge" class="text-[10px]">
              拦截:{{ INTERCEPT_MODE_META[interceptMode].shortLabel }}
            </Badge>
            <Badge variant="slate" class="font-mono-code text-[10px]">
              QPS {{ maxQps }}
            </Badge>
          </div>
          <div class="flex shrink-0 items-center gap-1 text-[11px] font-medium text-neutral-700">
            <span>{{ showAdvanced ? '收起' : '展开微调' }}</span>
            <ChevronUp v-if="showAdvanced" class="h-4 w-4" />
            <ChevronDown v-else class="h-4 w-4" />
          </div>
        </button>

        <div v-if="showAdvanced" class="space-y-4 border-t border-neutral-200 px-3.5 py-3.5">
          <!-- 1. Worker 并发数 & 任务总超时 -->
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div class="space-y-2 rounded-lg border border-neutral-200 bg-white p-3">
              <div class="flex items-center justify-between text-xs">
                <span class="flex items-center gap-1.5 font-medium text-neutral-700">
                  <Cpu class="h-3.5 w-3.5 text-neutral-700" />
                  <span>Worker 并发数</span>
                </span>
                <Badge variant="default" class="font-mono-code text-[10px]">{{ workerConcurrency }} 个</Badge>
              </div>
              <div class="flex items-center gap-2.5">
                <input
                  v-model.number="workerConcurrency"
                  type="range"
                  min="1"
                  max="8"
                  step="1"
                  class="h-2 flex-1 cursor-pointer accent-neutral-900"
                />
                <Input
                  :model-value="String(workerConcurrency)"
                  type="number"
                  class="w-16 text-center font-mono-code"
                  @update:model-value="(v) => (workerConcurrency = Math.min(8, Math.max(1, Number(v) || 5)))"
                />
              </div>
            </div>

            <div class="space-y-2 rounded-lg border border-neutral-200 bg-white p-3">
              <div class="flex items-center justify-between text-xs">
                <span class="flex items-center gap-1.5 font-medium text-neutral-700">
                  <Clock class="h-3.5 w-3.5 text-neutral-700" />
                  <span>任务总超时（0 = 不限时）</span>
                </span>
                <span class="font-mono-code font-medium text-neutral-950">{{ timeoutMinutes > 0 ? `${timeoutMinutes}m` : '不限时' }}</span>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  v-for="m in TIMEOUT_QUICK"
                  :key="m"
                  type="button"
                  class="rounded-md border px-2 py-1 font-mono-code text-xs transition-colors cursor-pointer"
                  :class="
                    timeoutMinutes === m
                      ? 'border-neutral-950 bg-neutral-950 text-white'
                      : 'border-neutral-200 bg-neutral-50 text-neutral-700 hover:border-neutral-400 hover:text-neutral-950'
                  "
                  @click="timeoutMinutes = m"
                >
                  {{ m === 0 ? '不限时' : `${m}m` }}
                </button>
                <Input
                  :model-value="String(timeoutMinutes)"
                  type="number"
                  class="w-20 font-mono-code"
                  @update:model-value="(v) => (timeoutMinutes = Math.min(240, Math.max(0, Number(v) || 0)))"
                />
              </div>
            </div>
          </div>

          <!-- 1b. Planner 定时巡检周期（最低 10 分钟） -->
          <div class="space-y-2 rounded-lg border border-neutral-200 bg-white p-3">
            <div class="flex items-center justify-between text-xs">
              <span class="flex items-center gap-1.5 font-medium text-neutral-700">
                <Clock class="h-3.5 w-3.5 text-neutral-700" />
                <span>Planner 定时巡检周期（最低 10 分钟）</span>
              </span>
              <span class="font-mono-code font-medium text-neutral-950">{{ plannerIntervalMinutes }}m</span>
            </div>
            <div class="flex flex-wrap items-center gap-1.5">
              <button
                v-for="m in PLANNER_INTERVAL_QUICK"
                :key="m"
                type="button"
                class="rounded-md border px-2 py-1 font-mono-code text-xs transition-colors cursor-pointer"
                :class="
                  plannerIntervalMinutes === m
                    ? 'border-neutral-950 bg-neutral-950 text-white'
                    : 'border-neutral-200 bg-neutral-50 text-neutral-700 hover:border-neutral-400 hover:text-neutral-950'
                "
                @click="plannerIntervalMinutes = m"
              >
                {{ m }}m
              </button>
              <Input
                :model-value="String(plannerIntervalMinutes)"
                type="number"
                class="w-20 font-mono-code"
                @update:model-value="(v) => (plannerIntervalMinutes = Math.min(120, Math.max(10, Number(v) || 10)))"
              />
              <span class="text-xs text-neutral-500">仅用于长时兜底巡检；Worker 结束或发现危急缺陷时仍会自动唤醒</span>
            </div>
          </div>

          <!-- 2. 高危动作拦截模式 -->
          <div class="space-y-2 rounded-lg border border-neutral-200 bg-white p-3">
            <div class="flex items-center justify-between gap-2">
              <span class="flex items-center gap-1.5 text-xs font-semibold text-neutral-950">
                <ShieldAlert class="h-3.5 w-3.5 text-amber-600" />
                <span>高危动作拦截模式</span>
              </span>
              <Badge :variant="INTERCEPT_MODE_META[interceptMode].badge" class="text-[10px]">
                当前：{{ INTERCEPT_MODE_META[interceptMode].label }}
              </Badge>
            </div>
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <button
                v-for="opt in INTERCEPT_OPTIONS"
                :key="opt.value"
                type="button"
                class="rounded-xl border p-2.5 text-left transition-all cursor-pointer"
                :class="
                  interceptMode === opt.value
                    ? 'border-neutral-950 bg-neutral-50 text-neutral-950 ring-1 ring-neutral-950'
                    : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400 hover:text-neutral-950'
                "
                @click="interceptMode = opt.value"
              >
                <div class="flex items-center justify-between gap-1.5">
                  <span class="text-xs font-semibold">{{ opt.title }}</span>
                  <span
                    class="flex h-4 w-4 shrink-0 items-center justify-center rounded-full border"
                    :class="
                      interceptMode === opt.value
                        ? 'border-neutral-950 bg-neutral-950 text-white'
                        : 'border-neutral-300 bg-white'
                    "
                  >
                    <Check v-if="interceptMode === opt.value" class="h-2.5 w-2.5 stroke-[3]" />
                  </span>
                </div>
                <p class="mt-1 text-[11px] leading-relaxed text-neutral-500">{{ opt.subtitle }}</p>
              </button>
            </div>
          </div>

          <!-- 3. 安全护栏与流量染色 -->
          <div class="space-y-3 rounded-lg border border-neutral-200 bg-white p-3">
            <div class="flex items-center justify-between gap-2">
              <span class="flex items-center gap-1.5 text-xs font-semibold text-neutral-950">
                <ShieldCheck class="h-3.5 w-3.5 text-emerald-700" />
                <span>安全护栏与流量染色</span>
              </span>
              <Badge variant="slate" class="font-mono-code text-[10px]">
                QPS ≤ {{ maxQps }} · {{ maxRequests > 0 ? `上限 ${maxRequests} 次` : '请求不限' }}
              </Badge>
            </div>
            <div>
              <label class="mb-1 block text-[11px] text-neutral-700">授权 Host 白名单（逗号或换行分隔）</label>
              <Input
                v-model="allowedHostsText"
                placeholder="自动由目标 URL 带出，例如：app.example.com, api.example.com"
                @input="hostsManuallyEdited = true"
              />
            </div>
            <div class="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
              <div>
                <label class="mb-1 block text-[11px] text-neutral-700">最大 QPS</label>
                <Input
                  :model-value="String(maxQps)"
                  type="number"
                  class="font-mono-code"
                  @update:model-value="(v) => (maxQps = Math.max(1, Number(v) || 5))"
                />
              </div>
              <div>
                <label class="mb-1 block text-[11px] text-neutral-700">最大请求数（0 = 不限）</label>
                <Input
                  :model-value="String(maxRequests)"
                  type="number"
                  class="font-mono-code"
                  @update:model-value="(v) => (maxRequests = Math.max(0, Number(v) || 0))"
                />
              </div>
              <div>
                <label class="mb-1 block text-[11px] text-neutral-700">流量染色请求头</label>
                <Input v-model="dyeHeader" placeholder="X-GatePilot-Dye" />
              </div>
              <div>
                <label class="mb-1 block text-[11px] text-neutral-700">染色标识值</label>
                <Input v-model="dyeValue" placeholder="gatepilot-oss-eval" />
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5 text-[11px] text-neutral-500">
          <span>已选 <strong class="font-mono-code text-neutral-950">{{ selectedTemplateIds.length }}</strong> 项模板</span>
          <span class="text-neutral-300">·</span>
          <span class="font-mono-code">{{ workerConcurrency }}W / {{ timeoutMinutes }}m</span>
          <span class="text-neutral-300">·</span>
          <span>{{ INTERCEPT_MODE_META[interceptMode].shortLabel }}</span>
        </div>
        <div class="flex items-center gap-2">
          <Button variant="outline" @click="emit('close')">取消</Button>
          <Button variant="primary" :disabled="submitting || !targetUrl.trim() || selectedTemplateIds.length === 0" @click="handleSubmit">
            <Play class="h-4 w-4" />
            <span>{{ submitting ? '正在创建并启动...' : '立即创建并启动' }}</span>
          </Button>
        </div>
      </div>
    </template>
  </Dialog>
</template>
