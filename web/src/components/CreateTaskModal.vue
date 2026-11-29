<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  ArrowDown,
  ArrowUp,
  Building2,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Clock,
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
import type { InterceptMode, LLMProfile, SystemSettings, Task, TemplatePreset, TestTemplate } from '@/api/types'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  close: []
  created: [task: Task]
}>()

const step = ref<1 | 2 | 3>(1)
const templates = ref<TestTemplate[]>(FALLBACK_TEMPLATES)
const presets = ref<TemplatePreset[]>(FALLBACK_PRESETS)
const llmProfiles = ref<LLMProfile[]>([])
const activeProfileId = ref<string>('')
const globalSettings = ref<SystemSettings>({
  default_worker_concurrency: 3,
  default_timeout_minutes: 30,
  wrapup_grace_seconds: 15,
})

const targetUrl = ref('')
const taskName = ref('')
const company = ref('')
const nameManuallyEdited = ref(false)
const harOrCurl = ref('')

// 区块 1：任务执行与模型配置（任务级，支持一键展开/微调）
const showTaskModelConfig = ref(false)
const defaultInterceptMode = ref<InterceptMode>('off')
const interceptMode = ref<InterceptMode>('off')
const workerConcurrency = ref<number>(3)
const timeoutMinutes = ref<number>(30)
const workerTimeoutSeconds = ref<number>(300)
const wrapupGraceSeconds = ref<number>(15)
const taskLlmChain = ref<string[]>([])
const addChainProfileId = ref<string>('')
const plannerProfileId = ref<string>('')
const workerProfileId = ref<string>('')
const retesterProfileId = ref<string>('')

// 两层目标体系：顶层突破目标 + 战术子目标
const primaryObjective = ref<string>(DEFAULT_PRIMARY_OBJECTIVE)

const INTERCEPT_OPTIONS: Array<{ value: InterceptMode; title: string; subtitle: string; badge: 'slate' | 'amber' | 'purple' }> = [
  {
    value: 'off',
    title: '关闭（全自动）',
    subtitle: '关闭，全自动 — 适合本地靶场',
    badge: 'slate',
  },
  {
    value: 'manual',
    title: '人工审批放行',
    subtitle: '命中高危规则时挂起等待人工确认',
    badge: 'amber',
  },
  {
    value: 'custody',
    title: 'Agent 高危托管',
    subtitle: '由风控审查 Agent 结合红线约束自动研判放行/拦截',
    badge: 'purple',
  },
]

// 区块 2：护栏与染色高级设置
const showGuardrails = ref(false)
const allowedHostsText = ref('')
const hostsManuallyEdited = ref(false)
const maxQps = ref(5)
const maxRequests = ref(80)
const dyeHeader = ref('X-GatePilot-Dye')
const dyeValue = ref('gatepilot-oss-eval')

const TIMEOUT_QUICK = [10, 30, 60, 120]
const WORKER_TIMEOUT_QUICK = [120, 300, 600]

const selectedTemplateIds = ref<string[]>(
  FALLBACK_TEMPLATES.filter((t) => t.default_checked).map((t) => t.id),
)
const activePresetId = ref<string | null>(null)
const note = ref('')
const submitting = ref(false)
const errorMsg = ref('')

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
  return enabledProfiles.value[0]?.name || '未配置模型'
})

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

watch(
  () => props.open,
  async (isOpen) => {
    if (!isOpen) return
    errorMsg.value = ''
    step.value = 1
    const [tplRes, poolRes, settingsRes, interceptRes] = await Promise.all([
      getTemplates(),
      listLLMProfiles().catch(() => ({
        profiles: [],
        active_profile_id: '',
        routing: { default_chain: [], planner_profile_id: '', worker_profile_id: '', retester_profile_id: '' },
      })),
      getSystemSettings().catch(() => ({
        default_worker_concurrency: 3,
        default_timeout_minutes: 30,
        wrapup_grace_seconds: 15,
      })),
      getInterceptConfig().catch(() => null),
    ])
    templates.value = tplRes.templates
    presets.value = tplRes.presets
    llmProfiles.value = poolRes.profiles
    activeProfileId.value = poolRes.active_profile_id || ''
    globalSettings.value = settingsRes

    workerConcurrency.value = settingsRes.default_worker_concurrency || 3
    timeoutMinutes.value = settingsRes.default_timeout_minutes || 30
    wrapupGraceSeconds.value = settingsRes.wrapup_grace_seconds || 15
    if (interceptRes?.default_mode) {
      defaultInterceptMode.value = interceptRes.default_mode
      interceptMode.value = interceptRes.default_mode
    }

    // 默认自动选入当前「已激活模型」作为本任务 LLM 链的首选节点
    const defaultActive =
      poolRes.active_profile_id && poolRes.profiles.some((p) => p.id === poolRes.active_profile_id && p.enabled)
        ? poolRes.active_profile_id
        : poolRes.profiles.find((p) => p.enabled)?.id || ''

    if (taskLlmChain.value.length === 0 && defaultActive) {
      taskLlmChain.value = [defaultActive]
    } else if (taskLlmChain.value.length > 0) {
      // 过滤已删除的 profile
      const validIds = new Set(poolRes.profiles.map((p) => p.id))
      taskLlmChain.value = taskLlmChain.value.filter((id) => validIds.has(id))
      if (taskLlmChain.value.length === 0 && defaultActive) {
        taskLlmChain.value = [defaultActive]
      }
    }

    if (selectedTemplateIds.value.length === 0) {
      selectedTemplateIds.value = tplRes.templates.filter((t) => t.default_checked).map((t) => t.id)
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

const canProceedStep1 = computed(() => targetUrl.value.trim().length > 0)
const canProceedStep2 = computed(() => selectedTemplateIds.value.length > 0)

function nextStep() {
  errorMsg.value = ''
  if (step.value === 1) {
    if (!canProceedStep1.value) {
      errorMsg.value = '请先填写目标 URL 或域名'
      return
    }
    step.value = 2
    return
  }
  if (step.value === 2) {
    if (!canProceedStep2.value) {
      errorMsg.value = '请至少勾选 1 个测试模板'
      return
    }
    step.value = 3
  }
}

function prevStep() {
  errorMsg.value = ''
  if (step.value > 1) {
    step.value = (step.value - 1) as 1 | 2 | 3
  }
}

function resetForm() {
  step.value = 1
  targetUrl.value = ''
  taskName.value = ''
  company.value = ''
  nameManuallyEdited.value = false
  harOrCurl.value = ''
  showTaskModelConfig.value = false
  interceptMode.value = defaultInterceptMode.value
  primaryObjective.value = DEFAULT_PRIMARY_OBJECTIVE
  showGuardrails.value = false
  allowedHostsText.value = ''
  hostsManuallyEdited.value = false
  maxQps.value = 5
  maxRequests.value = 80
  dyeHeader.value = 'X-GatePilot-Dye'
  dyeValue.value = 'gatepilot-oss-eval'
  workerConcurrency.value = globalSettings.value.default_worker_concurrency || 3
  timeoutMinutes.value = globalSettings.value.default_timeout_minutes || 30
  workerTimeoutSeconds.value = 300
  wrapupGraceSeconds.value = globalSettings.value.wrapup_grace_seconds || 15
  plannerProfileId.value = ''
  workerProfileId.value = ''
  retesterProfileId.value = ''
  addChainProfileId.value = ''
  taskLlmChain.value = activeProfileId.value ? [activeProfileId.value] : []
  note.value = ''
  errorMsg.value = ''
  activePresetId.value = null
  selectedTemplateIds.value = templates.value.filter((t) => t.default_checked).map((t) => t.id)
}

async function handleSubmit() {
  errorMsg.value = ''
  const rawUrl = targetUrl.value.trim()
  if (!rawUrl) {
    errorMsg.value = '请填写目标 URL 或域名'
    step.value = 1
    return
  }
  if (selectedTemplateIds.value.length === 0) {
    errorMsg.value = '请至少勾选 1 个测试模板'
    step.value = 2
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
      company: company.value.trim() || undefined,
      target_url: normalizedUrl,
      primary_objective: primaryObjective.value.trim() || DEFAULT_PRIMARY_OBJECTIVE,
      intercept_mode: interceptMode.value,
      template_ids: selectedTemplateIds.value,
      note: note.value.trim() || undefined,
      har_or_curl: harOrCurl.value.trim() || undefined,
      allowed_hosts: parsedHosts.length ? parsedHosts : [extractHost(normalizedUrl)],
      max_qps: Number(maxQps.value) || 5,
      max_requests: Number(maxRequests.value) || 80,
      dye_header: dyeHeader.value.trim() || 'X-GatePilot-Dye',
      dye_value: dyeValue.value.trim() || 'gatepilot-oss-eval',
      worker_concurrency: Math.min(8, Math.max(1, Number(workerConcurrency.value) || 3)),
      timeout_minutes: Math.min(240, Math.max(1, Number(timeoutMinutes.value) || 30)),
      worker_timeout_seconds: Math.min(3600, Math.max(10, Number(workerTimeoutSeconds.value) || 300)),
      wrapup_grace_seconds: Math.min(120, Math.max(3, Number(wrapupGraceSeconds.value) || 15)),
      llm_chain: taskLlmChain.value.length ? taskLlmChain.value : undefined,
      planner_profile_id: plannerProfileId.value || undefined,
      worker_profile_id: workerProfileId.value || undefined,
      retester_profile_id: retesterProfileId.value || undefined,
      auto_start: true,
    })
    resetForm()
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
    title="新建评估任务"
    description="只需 3 步：填写目标与任务级执行/模型配置、勾选测试模板、启动 AI 自主探索"
    max-width-class="max-w-3xl"
    @close="emit('close')"
  >
    <!-- 步骤条 -->
    <div class="mb-6 grid grid-cols-3 gap-2">
      <button
        v-for="item in [
          { num: 1 as const, label: '目标与执行配置', desc: '地址 · 拦截模式 · 模型' },
          { num: 2 as const, label: '突破目标与攻击面', desc: `主目标 + ${selectedTemplateIds.length} 项子目标` },
          { num: 3 as const, label: '补充说明并启动', desc: '确认配置立即执行' },
        ]"
        :key="item.num"
        type="button"
        class="flex items-center gap-2.5 rounded-xl border px-3 py-2.5 text-left transition-all cursor-pointer"
        :class="
          step === item.num
            ? 'border-cyan-500/60 bg-cyan-500/10 text-slate-100'
            : step > item.num
              ? 'border-emerald-500/40 bg-emerald-500/5 text-slate-200'
              : 'border-[#1E293B] bg-[#020617]/60 text-slate-400'
        "
        @click="step = item.num"
      >
        <span
          class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold"
          :class="
            step === item.num
              ? 'bg-cyan-500 text-slate-950'
              : step > item.num
                ? 'bg-emerald-500/20 text-emerald-300'
                : 'bg-[#1E293B] text-slate-400'
          "
        >
          <Check v-if="step > item.num" class="h-3.5 w-3.5" />
          <span v-else>{{ item.num }}</span>
        </span>
        <div class="min-w-0">
          <div class="truncate text-xs font-semibold">{{ item.label }}</div>
          <div class="truncate text-[11px] text-slate-400">{{ item.desc }}</div>
        </div>
      </button>
    </div>

    <!-- 错误提示 -->
    <div
      v-if="errorMsg"
      class="mb-4 rounded-lg border border-red-500/40 bg-red-500/10 px-3.5 py-2.5 text-xs text-red-300"
    >
      {{ errorMsg }}
    </div>

    <!-- 步骤 1：目标、任务级执行与模型配置、护栏 -->
    <div v-if="step === 1" class="space-y-4">
      <div>
        <label class="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-slate-200">
          <Target class="h-3.5 w-3.5 text-cyan-400" />
          <span>目标 URL 或域名</span>
          <span class="text-red-400">*</span>
        </label>
        <Input
          v-model="targetUrl"
          placeholder="例如：https://app.example.com/signup 或 http://127.0.0.1:8080/lab"
        />
        <p class="mt-1 text-[11px] text-slate-400">
          系统将自动提取授权 Host，AI 探索引擎会从该页面动态发现注册入口、JS 接口及发码链路。
        </p>
      </div>

      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <div>
          <label class="mb-1.5 block text-xs font-medium text-slate-200">任务名称</label>
          <Input
            v-model="taskName"
            placeholder="自动根据目标域名生成，可自定义"
            @input="nameManuallyEdited = true"
          />
        </div>
        <div>
          <label class="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-slate-200">
            <Building2 class="h-3.5 w-3.5 text-purple-400" />
            <span>所属公司 / 业务主体（可选）</span>
          </label>
          <Input
            v-model="company"
            placeholder="如：某出海社交 App（留空默认按根域名归类）"
          />
        </div>
      </div>

      <div>
        <label class="mb-1.5 flex items-center justify-between text-xs font-medium text-slate-200">
          <span>粘贴 HAR / cURL 线索（可选）</span>
          <span class="text-[11px] font-normal text-slate-400">帮助 AI 更快定位隐藏接口</span>
        </label>
        <textarea
          v-model="harOrCurl"
          rows="2"
          placeholder="可选：直接粘贴注册或发码请求的 cURL 命令，或浏览器导出的 HAR JSON 片段"
          class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-3 py-2 font-mono-code text-xs text-slate-100 placeholder:text-slate-500 focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20"
        />
      </div>

      <!-- 任务执行与模型配置（任务级，默认带已激活模型开箱即用，一键展开微调） -->
      <div class="rounded-xl border border-cyan-500/30 bg-[#020617]/75">
        <button
          type="button"
          class="flex w-full items-center justify-between gap-2 px-4 py-3 text-left cursor-pointer"
          @click="showTaskModelConfig = !showTaskModelConfig"
        >
          <div class="flex flex-wrap items-center gap-2">
            <Sliders class="h-4 w-4 text-cyan-400" />
            <span class="text-xs font-semibold text-slate-100">任务执行与模型配置（任务级）</span>
            <Badge variant="emerald" class="text-[10px]">
              {{ primaryTaskModelLabel }}
              <span v-if="taskLlmChain.length > 1"> +{{ taskLlmChain.length - 1 }} 备选</span>
            </Badge>
            <Badge variant="cyan" class="font-mono-code text-[10px]">
              {{ workerConcurrency }}W · {{ timeoutMinutes }}m · 单意图 {{ workerTimeoutSeconds }}s · 收尾 {{ wrapupGraceSeconds }}s
            </Badge>
            <Badge :variant="INTERCEPT_MODE_META[interceptMode].badge" class="text-[10px]">
              拦截：{{ INTERCEPT_MODE_META[interceptMode].shortLabel }}
            </Badge>
          </div>
          <div class="flex shrink-0 items-center gap-1.5 text-[11px] text-cyan-300">
            <span>{{ showTaskModelConfig ? '收起' : '展开微调' }}</span>
            <ChevronUp v-if="showTaskModelConfig" class="h-4 w-4" />
            <ChevronDown v-else class="h-4 w-4" />
          </div>
        </button>

        <div v-if="showTaskModelConfig" class="space-y-4 border-t border-[#1E293B] px-4 py-4">
          <!-- 0. 高危动作拦截模式（三态选择器） -->
          <div class="space-y-2.5 rounded-lg border border-amber-500/25 bg-[#0F172A]/60 p-3">
            <div class="flex items-center justify-between gap-2">
              <span class="flex items-center gap-1.5 text-xs font-semibold text-slate-100">
                <ShieldAlert class="h-3.5 w-3.5 text-amber-400" />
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
                    ? opt.value === 'custody'
                      ? 'border-purple-500/70 bg-purple-500/12 text-slate-100'
                      : opt.value === 'manual'
                        ? 'border-amber-500/70 bg-amber-500/12 text-slate-100'
                        : 'border-cyan-500/70 bg-cyan-500/12 text-slate-100'
                    : 'border-[#1E293B] bg-[#020617]/75 text-slate-400 hover:border-slate-600 hover:text-slate-200'
                "
                @click="interceptMode = opt.value"
              >
                <div class="flex items-center justify-between gap-1.5">
                  <span class="text-xs font-semibold">{{ opt.title }}</span>
                  <span
                    class="flex h-4 w-4 shrink-0 items-center justify-center rounded-full border"
                    :class="
                      interceptMode === opt.value
                        ? 'border-cyan-400 bg-cyan-500 text-slate-950'
                        : 'border-slate-600 bg-[#0F172A]'
                    "
                  >
                    <Check v-if="interceptMode === opt.value" class="h-2.5 w-2.5 stroke-[3]" />
                  </span>
                </div>
                <p class="mt-1 text-[11px] leading-relaxed text-slate-400">{{ opt.subtitle }}</p>
              </button>
            </div>
          </div>
          <!-- 1. Worker 并发数 & 超时 & 优雅收尾 -->
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <!-- Worker 并发数 -->
            <div class="space-y-2 rounded-lg border border-[#1E293B] bg-[#0F172A]/50 p-3">
              <div class="flex items-center justify-between text-xs">
                <span class="flex items-center gap-1.5 font-medium text-slate-200">
                  <Cpu class="h-3.5 w-3.5 text-cyan-400" />
                  <span>Worker 并发数</span>
                </span>
                <Badge variant="cyan" class="font-mono-code text-[10px]">{{ workerConcurrency }} 个</Badge>
              </div>
              <div class="flex items-center gap-2.5">
                <input
                  v-model.number="workerConcurrency"
                  type="range"
                  min="1"
                  max="8"
                  step="1"
                  class="h-2 flex-1 cursor-pointer accent-cyan-500"
                />
                <Input
                  :model-value="String(workerConcurrency)"
                  type="number"
                  class="w-16 text-center font-mono-code"
                  @update:model-value="(v) => (workerConcurrency = Math.min(8, Math.max(1, Number(v) || 3)))"
                />
              </div>
              <p class="text-[11px] text-slate-500">范围 1–8，默认 3。</p>
            </div>

            <!-- 优雅收尾窗口 -->
            <div class="space-y-2 rounded-lg border border-[#1E293B] bg-[#0F172A]/50 p-3">
              <div class="flex items-center justify-between text-xs">
                <span class="font-medium text-slate-200">优雅收尾窗口（秒）</span>
                <span class="font-mono-code text-emerald-300">{{ wrapupGraceSeconds }} 秒</span>
              </div>
              <Input
                :model-value="String(wrapupGraceSeconds)"
                type="number"
                class="font-mono-code"
                @update:model-value="(v) => (wrapupGraceSeconds = Math.min(120, Math.max(3, Number(v) || 15)))"
              />
              <p class="text-[11px] text-slate-500">超时后等待在途 Worker 收尾汇总的缓冲时长（默认 15 秒）。</p>
            </div>
          </div>

          <!-- 任务总超时（分钟） & 单意图超时（秒） -->
          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <!-- 任务总超时（分钟） -->
            <div class="space-y-2 rounded-lg border border-[#1E293B] bg-[#0F172A]/50 p-3">
              <div class="flex items-center justify-between text-xs">
                <span class="flex items-center gap-1.5 font-medium text-slate-200">
                  <Clock class="h-3.5 w-3.5 text-amber-400" />
                  <span>任务总超时（分钟）</span>
                </span>
                <span class="font-mono-code text-amber-300">{{ timeoutMinutes }} 分钟</span>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  v-for="m in TIMEOUT_QUICK"
                  :key="m"
                  type="button"
                  class="rounded-md border px-2 py-1 font-mono-code text-xs transition-colors cursor-pointer"
                  :class="
                    timeoutMinutes === m
                      ? 'border-amber-500/60 bg-amber-500/15 text-amber-200'
                      : 'border-[#1E293B] bg-[#020617] text-slate-400 hover:border-slate-600 hover:text-slate-200'
                  "
                  @click="timeoutMinutes = m"
                >
                  {{ m }}m
                </button>
                <Input
                  :model-value="String(timeoutMinutes)"
                  type="number"
                  class="w-20 font-mono-code"
                  @update:model-value="(v) => (timeoutMinutes = Math.min(240, Math.max(1, Number(v) || 30)))"
                />
              </div>
            </div>

            <!-- 单意图超时（秒） -->
            <div class="space-y-2 rounded-lg border border-[#1E293B] bg-[#0F172A]/50 p-3">
              <div class="flex items-center justify-between text-xs">
                <span class="flex items-center gap-1.5 font-medium text-slate-200">
                  <Clock class="h-3.5 w-3.5 text-cyan-400" />
                  <span>单意图超时（秒）</span>
                </span>
                <span class="font-mono-code text-cyan-300">{{ workerTimeoutSeconds }} 秒</span>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  v-for="sec in WORKER_TIMEOUT_QUICK"
                  :key="sec"
                  type="button"
                  class="rounded-md border px-2 py-1 font-mono-code text-xs transition-colors cursor-pointer"
                  :class="
                    workerTimeoutSeconds === sec
                      ? 'border-cyan-500/60 bg-cyan-500/15 text-cyan-200'
                      : 'border-[#1E293B] bg-[#020617] text-slate-400 hover:border-slate-600 hover:text-slate-200'
                  "
                  @click="workerTimeoutSeconds = sec"
                >
                  {{ sec }}s
                </button>
                <Input
                  :model-value="String(workerTimeoutSeconds)"
                  type="number"
                  class="w-20 font-mono-code"
                  @update:model-value="(v) => (workerTimeoutSeconds = Math.min(3600, Math.max(10, Number(v) || 300)))"
                />
              </div>
              <p class="text-[11px] text-slate-500">单条 Worker 意图的时间预算（默认 300 秒，到期自动触发结算轮次写回线索）。</p>
            </div>
          </div>

          <!-- 2. 本任务 LLM 故障转移链 -->
          <div class="space-y-2.5 rounded-lg border border-[#1E293B] bg-[#0F172A]/50 p-3">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex items-center gap-1.5">
                <GitBranch class="h-3.5 w-3.5 text-cyan-400" />
                <span class="text-xs font-semibold text-slate-200">本任务 LLM 故障转移链</span>
              </div>
              <div v-if="availableForChain.length" class="flex items-center gap-1.5">
                <select
                  v-model="addChainProfileId"
                  class="rounded-lg border border-[#1E293B] bg-[#020617] px-2 py-1 text-[11px] text-slate-200 focus:border-cyan-500/60 focus:outline-none"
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

            <div v-if="!enabledProfiles.length" class="text-[11px] text-amber-300">
              暂未配置已启用的 LLM 模型，请先前往侧边栏「LLM 配置」添加模型。
            </div>

            <template v-else>
              <!-- 快捷多选胶囊 -->
              <div class="flex flex-wrap gap-1.5">
                <button
                  v-for="p in enabledProfiles"
                  :key="p.id"
                  type="button"
                  class="rounded-md border px-2 py-1 text-[11px] transition-colors cursor-pointer"
                  :class="
                    taskLlmChain.includes(p.id)
                      ? 'border-cyan-500/60 bg-cyan-500/15 text-cyan-200'
                      : 'border-[#1E293B] bg-[#020617] text-slate-400 hover:text-slate-200'
                  "
                  @click="toggleChainProfile(p.id)"
                >
                  <span v-if="taskLlmChain.includes(p.id)" class="mr-1 font-mono-code text-cyan-400">
                    #{{ taskLlmChain.indexOf(p.id) + 1 }}
                  </span>
                  <span>{{ p.name }}</span>
                  <span v-if="p.id === activeProfileId" class="ml-1 text-[10px] text-emerald-400">(已激活)</span>
                </button>
              </div>

              <!-- 排序列表 -->
              <div v-if="taskLlmChain.length" class="space-y-1.5 pt-1">
                <div
                  v-for="(profileId, idx) in taskLlmChain"
                  :key="profileId"
                  class="flex items-center justify-between gap-2 rounded-lg border border-[#1E293B] bg-[#020617]/85 px-2.5 py-1.5"
                >
                  <div class="flex min-w-0 items-center gap-2">
                    <span
                      class="flex h-5 w-5 shrink-0 items-center justify-center rounded-full font-mono-code text-[11px] font-semibold"
                      :class="
                        idx === 0
                          ? 'border border-cyan-500/40 bg-cyan-500/20 text-cyan-300'
                          : 'bg-[#1E293B] text-slate-300'
                      "
                    >
                      {{ idx + 1 }}
                    </span>
                    <span class="truncate text-xs font-medium text-slate-100">
                      {{ getProfileById(profileId)?.name || profileId }}
                    </span>
                    <span class="hidden truncate font-mono-code text-[11px] text-slate-400 sm:inline">
                      {{ getProfileById(profileId)?.model }}
                    </span>
                    <Badge v-if="idx === 0" variant="cyan" class="text-[10px]">首选主节点</Badge>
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
                      class="h-6 w-6 p-0 text-red-400 hover:bg-red-500/10"
                      title="从链中移除"
                      @click="removeChainItem(profileId)"
                    >
                      <X class="h-3 w-3" />
                    </Button>
                  </div>
                </div>
              </div>
              <p v-else class="text-[11px] text-slate-500">
                未显式选择时将自动使用当前已激活模型（{{ activeProfile?.name || '池中首个可用模型' }}）。
              </p>
            </template>
          </div>

          <!-- 3. 本任务角色专属模型 -->
          <div v-if="enabledProfiles.length" class="space-y-2.5 rounded-lg border border-[#1E293B] bg-[#0F172A]/50 p-3">
            <div>
              <div class="text-xs font-semibold text-slate-200">本任务角色专属模型（可选）</div>
              <p class="mt-0.5 text-[11px] text-slate-400">
                留空则使用本任务 LLM 链；专属模型失败或触发限流时自动按顺序 fallback 到本任务 LLM 链。
              </p>
            </div>
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div>
                <label class="mb-1 block text-[11px] font-medium text-slate-300">Planner 主控模型</label>
                <select
                  v-model="plannerProfileId"
                  class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1.5 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
                >
                  <option value="">使用本任务 LLM 链</option>
                  <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                    {{ p.name }} ({{ p.model }})
                  </option>
                </select>
              </div>
              <div>
                <label class="mb-1 block text-[11px] font-medium text-slate-300">Worker 执行模型</label>
                <select
                  v-model="workerProfileId"
                  class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1.5 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
                >
                  <option value="">使用本任务 LLM 链</option>
                  <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                    {{ p.name }} ({{ p.model }})
                  </option>
                </select>
              </div>
              <div>
                <label class="mb-1 block text-[11px] font-medium text-slate-300">Retester 复测模型</label>
                <select
                  v-model="retesterProfileId"
                  class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1.5 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
                >
                  <option value="">使用本任务 LLM 链</option>
                  <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                    {{ p.name }} ({{ p.model }})
                  </option>
                </select>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- 折叠式安全护栏与染色设置 -->
      <div class="rounded-xl border border-[#1E293B] bg-[#020617]/60">
        <button
          type="button"
          class="flex w-full items-center justify-between px-4 py-3 text-left cursor-pointer"
          @click="showGuardrails = !showGuardrails"
        >
          <div class="flex flex-wrap items-center gap-2">
            <ShieldCheck class="h-4 w-4 text-emerald-400" />
            <span class="text-xs font-medium text-slate-200">安全护栏与流量染色设置</span>
            <Badge variant="slate" class="font-mono-code text-[10px]">
              QPS ≤ {{ maxQps }} · 预算 {{ maxRequests }} 次
            </Badge>
          </div>
          <ChevronUp v-if="showGuardrails" class="h-4 w-4 shrink-0 text-slate-400" />
          <ChevronDown v-else class="h-4 w-4 shrink-0 text-slate-400" />
        </button>

        <div v-if="showGuardrails" class="space-y-3.5 border-t border-[#1E293B] px-4 py-3.5">
          <div>
            <label class="mb-1 block text-xs text-slate-300">授权 Host 白名单（逗号或换行分隔）</label>
            <Input
              v-model="allowedHostsText"
              placeholder="自动由目标 URL 带出，例如：app.example.com, api.example.com"
              @input="hostsManuallyEdited = true"
            />
          </div>
          <div class="grid grid-cols-2 gap-3">
            <div>
              <label class="mb-1 block text-xs text-slate-300">最大 QPS 限速</label>
              <Input
                :model-value="String(maxQps)"
                type="number"
                @update:model-value="(v) => (maxQps = Math.max(1, Number(v) || 5))"
              />
            </div>
            <div>
              <label class="mb-1 block text-xs text-slate-300">最大请求预算</label>
              <Input
                :model-value="String(maxRequests)"
                type="number"
                @update:model-value="(v) => (maxRequests = Math.max(10, Number(v) || 80))"
              />
            </div>
          </div>
          <div class="grid grid-cols-2 gap-3">
            <div>
              <label class="mb-1 block text-xs text-slate-300">流量染色请求头</label>
              <Input v-model="dyeHeader" placeholder="X-GatePilot-Dye" />
            </div>
            <div>
              <label class="mb-1 block text-xs text-slate-300">染色标识值</label>
              <Input v-model="dyeValue" placeholder="gatepilot-oss-eval" />
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 步骤 2：顶层突破目标 + 战术攻击面/子目标 -->
    <div v-if="step === 2" class="space-y-4">
      <!-- 顶层突破目标（红队主目标） -->
      <div class="rounded-xl border border-cyan-500/35 bg-gradient-to-r from-cyan-500/10 via-[#020617]/90 to-purple-500/10 p-3.5">
        <div class="mb-2 flex items-center justify-between gap-2">
          <label class="flex items-center gap-1.5 text-xs font-semibold text-slate-100">
            <Target class="h-4 w-4 text-cyan-400" />
            <span>顶层突破目标（红队主目标）</span>
          </label>
          <button
            v-if="primaryObjective !== DEFAULT_PRIMARY_OBJECTIVE"
            type="button"
            class="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-cyan-300 cursor-pointer"
            @click="primaryObjective = DEFAULT_PRIMARY_OBJECTIVE"
          >
            <RotateCcw class="h-3 w-3" />
            <span>恢复默认主目标</span>
          </button>
        </div>
        <textarea
          v-model="primaryObjective"
          rows="2"
          placeholder="描述本次红队评估的终极突破目标，Planner 将围绕此主目标串联多步攻击链"
          class="w-full rounded-lg border border-[#1E293B] bg-[#020617]/90 px-3 py-2 text-xs leading-relaxed text-slate-100 placeholder:text-slate-500 focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20"
        />
        <p class="mt-1.5 text-[11px] text-slate-400">
          主目标用于驱动 AI 规划器进行多入口木桶短板串联突破；下方勾选的战术子目标将作为主目标的分解手段。
        </p>
      </div>

      <!-- 场景预设 -->
      <div>
        <div class="mb-2 flex items-center justify-between">
          <span class="text-xs font-medium text-slate-200">一键选择场景预设</span>
          <div class="flex items-center gap-2 text-xs">
            <button type="button" class="text-cyan-400 hover:underline cursor-pointer" @click="selectAllTemplates">
              全选
            </button>
            <span class="text-slate-600">|</span>
            <button type="button" class="text-slate-400 hover:text-slate-200 cursor-pointer" @click="clearTemplates">
              清空
            </button>
          </div>
        </div>
        <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
          <button
            v-for="preset in presets"
            :key="preset.id"
            type="button"
            class="rounded-xl border p-3 text-left transition-all cursor-pointer"
            :class="
              activePresetId === preset.id
                ? 'border-cyan-500/70 bg-cyan-500/12'
                : 'border-[#1E293B] bg-[#020617]/70 hover:border-slate-600'
            "
            @click="applyPreset(preset)"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-slate-100">{{ preset.name }}</span>
              <Badge :variant="activePresetId === preset.id ? 'cyan' : 'slate'">
                {{ preset.template_ids.length }} 项
              </Badge>
            </div>
            <p class="mt-1.5 text-[11px] leading-relaxed text-slate-400">{{ preset.description }}</p>
          </button>
        </div>
      </div>

      <!-- 战术攻击面 / 子目标卡片 -->
      <div>
        <div class="mb-2 flex items-center justify-between">
          <span class="text-xs font-semibold text-slate-200">战术攻击面 / 子目标（勾选作为突破手段）</span>
          <span class="text-xs text-cyan-300">已勾选 {{ selectedTemplateIds.length }} / {{ templates.length }} 项</span>
        </div>
        <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <button
            v-for="tpl in templates"
            :key="tpl.id"
            type="button"
            class="group flex items-start gap-3 rounded-xl border p-3.5 text-left transition-all cursor-pointer"
            :class="
              selectedTemplateIds.includes(tpl.id)
                ? 'border-cyan-500/60 bg-cyan-500/10'
                : 'border-[#1E293B] bg-[#020617]/60 hover:border-slate-600'
            "
            @click="toggleTemplate(tpl.id)"
          >
            <span
              class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors"
              :class="
                selectedTemplateIds.includes(tpl.id)
                  ? 'border-cyan-400 bg-cyan-500 text-slate-950'
                  : 'border-slate-600 bg-[#0F172A]'
              "
            >
              <Check v-if="selectedTemplateIds.includes(tpl.id)" class="h-3 w-3 stroke-[3]" />
            </span>
            <div class="min-w-0 flex-1">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs font-semibold text-slate-100">{{ tpl.name }}</span>
                <Badge variant="slate" class="shrink-0 text-[10px]">{{ tpl.category }}</Badge>
              </div>
              <p class="mt-1 text-[11px] leading-relaxed text-slate-400">{{ tpl.description }}</p>
            </div>
          </button>
        </div>
      </div>
    </div>

    <!-- 步骤 3：可选补充说明与配置确认 -->
    <div v-if="step === 3" class="space-y-4">
      <div>
        <label class="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-slate-200">
          <Sparkles class="h-3.5 w-3.5 text-cyan-400" />
          <span>补充说明（可选，不用写复杂 Prompt）</span>
        </label>
        <textarea
          v-model="note"
          rows="3"
          placeholder="例如：重点测 H5 拉新页，不要压测主站；或提供测试账号/活动邀请码等上下文"
          class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-3 py-2 text-sm text-slate-100 placeholder:text-slate-500 focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20"
        />
        <div class="mt-2 flex flex-wrap gap-1.5">
          <button
            v-for="sample in quickNotes"
            :key="sample"
            type="button"
            class="rounded-md border border-[#1E293B] bg-[#020617] px-2.5 py-1 text-[11px] text-slate-400 transition-colors hover:border-cyan-500/40 hover:text-cyan-300 cursor-pointer"
            @click="note = sample"
          >
            + {{ sample }}
          </button>
        </div>
      </div>

      <!-- 启动前配置摘要 -->
      <div class="rounded-xl border border-[#1E293B] bg-[#020617]/80 p-4 text-xs">
        <div class="mb-2.5 font-semibold text-slate-200">任务配置确认</div>
        <dl class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <div>
            <dt class="text-slate-500">目标地址</dt>
            <dd class="mt-0.5 truncate font-mono-code text-cyan-300">{{ targetUrl }}</dd>
          </div>
          <div>
            <dt class="text-slate-500">业务主体 / 并发与超时</dt>
            <dd class="mt-0.5 text-slate-200">
              {{ company || '按根域名自动归类' }} ·
              {{ workerConcurrency }}W · {{ timeoutMinutes }} 分钟 · 收尾 {{ wrapupGraceSeconds }} 秒
            </dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-slate-500">本任务 LLM 链路与角色模型</dt>
            <dd class="mt-1 flex flex-wrap items-center gap-1.5 text-slate-200">
              <Badge v-for="(id, idx) in taskLlmChain" :key="id" :variant="idx === 0 ? 'emerald' : 'slate'">
                #{{ idx + 1 }} {{ getProfileById(id)?.name || id }}
              </Badge>
              <span v-if="!taskLlmChain.length" class="text-slate-400">
                默认使用当前激活模型（{{ primaryTaskModelLabel }}）
              </span>
              <Badge v-if="plannerProfileId" variant="purple">
                Planner: {{ getProfileById(plannerProfileId)?.name || plannerProfileId }}
              </Badge>
              <Badge v-if="workerProfileId" variant="cyan">
                Worker: {{ getProfileById(workerProfileId)?.name || workerProfileId }}
              </Badge>
              <Badge v-if="retesterProfileId" variant="amber">
                Retester: {{ getProfileById(retesterProfileId)?.name || retesterProfileId }}
              </Badge>
            </dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-slate-500">顶层突破目标（红队主目标）</dt>
            <dd class="mt-0.5 leading-relaxed text-slate-200">
              {{ primaryObjective.trim() || DEFAULT_PRIMARY_OBJECTIVE }}
            </dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-slate-500">高危动作拦截模式 & 护栏染色</dt>
            <dd class="mt-1 flex flex-wrap items-center gap-2 text-slate-200">
              <Badge :variant="INTERCEPT_MODE_META[interceptMode].badge">
                {{ INTERCEPT_MODE_META[interceptMode].label }}
              </Badge>
              <span>QPS ≤ {{ maxQps }} · 预算 {{ maxRequests }} 次 · {{ dyeHeader }}</span>
            </dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-slate-500">战术攻击面 / 子目标（{{ selectedTemplateIds.length }} 项）</dt>
            <dd class="mt-1.5 flex flex-wrap gap-1.5">
              <Badge v-for="id in selectedTemplateIds" :key="id" variant="cyan">
                {{ templates.find((t) => t.id === id)?.name || id }}
              </Badge>
            </dd>
          </div>
        </dl>
      </div>
    </div>

    <template #footer>
      <div class="flex w-full items-center justify-between">
        <Button v-if="step > 1" variant="ghost" @click="prevStep">上一步</Button>
        <div v-else />
        <div class="flex items-center gap-2">
          <Button variant="outline" @click="emit('close')">取消</Button>
          <Button v-if="step < 3" variant="cyan" @click="nextStep">
            <span>下一步</span>
            <ChevronRight class="h-4 w-4" />
          </Button>
          <Button v-else variant="primary" :disabled="submitting" @click="handleSubmit">
            <Play class="h-4 w-4" />
            <span>{{ submitting ? '正在创建并启动...' : '创建并启动探索' }}</span>
          </Button>
        </div>
      </div>
    </template>
  </Dialog>
</template>
