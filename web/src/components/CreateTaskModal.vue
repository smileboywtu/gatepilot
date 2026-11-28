<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  Building2,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Play,
  ShieldCheck,
  Sparkles,
  Target,
} from 'lucide-vue-next'
import Dialog from '@/components/ui/Dialog.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Badge from '@/components/ui/Badge.vue'
import { createTask, getSystemSettings, getTemplates, listLLMProfiles } from '@/api/client'
import { FALLBACK_PRESETS, FALLBACK_TEMPLATES } from '@/api/fallbackData'
import type { LLMProfile, SystemSettings, Task, TemplatePreset, TestTemplate } from '@/api/types'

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
const showAdvanced = ref(false)
const allowedHostsText = ref('')
const hostsManuallyEdited = ref(false)
const maxQps = ref(5)
const maxRequests = ref(80)
const dyeHeader = ref('X-GatePilot-Dye')
const dyeValue = ref('gatepilot-oss-eval')

// 高级覆盖参数（留空/0 表示继承全局默认）
const workerConcurrency = ref<string>('')
const timeoutMinutes = ref<string>('')
const plannerProfileId = ref<string>('')
const workerProfileId = ref<string>('')
const taskLlmChain = ref<string[]>([])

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
    const [tplRes, poolRes, settingsRes] = await Promise.all([
      getTemplates(),
      listLLMProfiles().catch(() => ({
        profiles: [],
        routing: { default_chain: [], planner_profile_id: '', worker_profile_id: '', retester_profile_id: '' },
      })),
      getSystemSettings().catch(() => ({
        default_worker_concurrency: 3,
        default_timeout_minutes: 30,
        wrapup_grace_seconds: 15,
      })),
    ])
    templates.value = tplRes.templates
    presets.value = tplRes.presets
    llmProfiles.value = poolRes.profiles
    globalSettings.value = settingsRes
    if (selectedTemplateIds.value.length === 0) {
      selectedTemplateIds.value = tplRes.templates.filter((t) => t.default_checked).map((t) => t.id)
    }
  },
)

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

function toggleChainProfile(id: string) {
  if (taskLlmChain.value.includes(id)) {
    taskLlmChain.value = taskLlmChain.value.filter((item) => item !== id)
  } else {
    taskLlmChain.value = [...taskLlmChain.value, id]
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
  showAdvanced.value = false
  allowedHostsText.value = ''
  hostsManuallyEdited.value = false
  maxQps.value = 5
  maxRequests.value = 80
  dyeHeader.value = 'X-GatePilot-Dye'
  dyeValue.value = 'gatepilot-oss-eval'
  workerConcurrency.value = ''
  timeoutMinutes.value = ''
  plannerProfileId.value = ''
  workerProfileId.value = ''
  taskLlmChain.value = []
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

  const parsedConcurrency = workerConcurrency.value.trim() ? Number(workerConcurrency.value) : undefined
  const parsedTimeout = timeoutMinutes.value.trim() ? Number(timeoutMinutes.value) : undefined

  submitting.value = true
  try {
    const created = await createTask({
      name: taskName.value.trim() || `${extractHost(normalizedUrl)} 注册防护评估`,
      company: company.value.trim() || undefined,
      target_url: normalizedUrl,
      template_ids: selectedTemplateIds.value,
      note: note.value.trim() || undefined,
      har_or_curl: harOrCurl.value.trim() || undefined,
      allowed_hosts: parsedHosts.length ? parsedHosts : [extractHost(normalizedUrl)],
      max_qps: Number(maxQps.value) || 5,
      max_requests: Number(maxRequests.value) || 80,
      dye_header: dyeHeader.value.trim() || 'X-GatePilot-Dye',
      dye_value: dyeValue.value.trim() || 'gatepilot-oss-eval',
      worker_concurrency:
        parsedConcurrency && !Number.isNaN(parsedConcurrency) ? Math.min(8, Math.max(1, parsedConcurrency)) : undefined,
      timeout_minutes:
        parsedTimeout && !Number.isNaN(parsedTimeout) ? Math.min(240, Math.max(1, parsedTimeout)) : undefined,
      planner_profile_id: plannerProfileId.value || undefined,
      worker_profile_id: workerProfileId.value || undefined,
      llm_chain: taskLlmChain.value.length ? taskLlmChain.value : undefined,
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
    description="只需 3 步：填写目标、勾选测试模板、启动 AI 自主探索（全程自动执行安全护栏与流量染色）"
    max-width-class="max-w-3xl"
    @close="emit('close')"
  >
    <!-- 步骤条 -->
    <div class="mb-6 grid grid-cols-3 gap-2">
      <button
        v-for="item in [
          { num: 1 as const, label: '目标与护栏', desc: '填写地址与范围' },
          { num: 2 as const, label: '勾选测试模板', desc: `已选 ${selectedTemplateIds.length} 项` },
          { num: 3 as const, label: '补充说明并启动', desc: '可选一句话备注' },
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

    <!-- 步骤 1：目标与护栏 -->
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

      <!-- 折叠式高级设置（护栏 + 并发/超时 + 任务级 LLM 覆盖） -->
      <div class="rounded-xl border border-[#1E293B] bg-[#020617]/60">
        <button
          type="button"
          class="flex w-full items-center justify-between px-4 py-3 text-left cursor-pointer"
          @click="showAdvanced = !showAdvanced"
        >
          <div class="flex flex-wrap items-center gap-2">
            <ShieldCheck class="h-4 w-4 text-emerald-400" />
            <span class="text-xs font-medium text-slate-200">高级设置（护栏 · 并发/超时 · LLM 覆盖）</span>
            <Badge variant="emerald">
              {{ workerConcurrency || globalSettings.default_worker_concurrency }}W ·
              {{ timeoutMinutes || globalSettings.default_timeout_minutes }}m ·
              QPS {{ maxQps }}
            </Badge>
          </div>
          <ChevronUp v-if="showAdvanced" class="h-4 w-4 shrink-0 text-slate-400" />
          <ChevronDown v-else class="h-4 w-4 shrink-0 text-slate-400" />
        </button>

        <div v-if="showAdvanced" class="space-y-4 border-t border-[#1E293B] px-4 py-3.5">
          <!-- 并发与超时覆盖 -->
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1 block text-xs text-slate-300">
                Worker 并发数（留空继承全局默认 {{ globalSettings.default_worker_concurrency }}）
              </label>
              <Input
                v-model="workerConcurrency"
                type="number"
                :placeholder="`默认继承全局 (${globalSettings.default_worker_concurrency})，范围 1-8`"
              />
            </div>
            <div>
              <label class="mb-1 block text-xs text-slate-300">
                任务超时时长/分钟（留空继承全局默认 {{ globalSettings.default_timeout_minutes }}）
              </label>
              <Input
                v-model="timeoutMinutes"
                type="number"
                :placeholder="`默认继承全局 (${globalSettings.default_timeout_minutes} 分钟)`"
              />
            </div>
          </div>

          <!-- 任务级 LLM 覆盖 -->
          <div v-if="enabledProfiles.length" class="space-y-2.5 rounded-lg border border-[#1E293B] bg-[#0F172A]/60 p-3">
            <div class="text-xs font-medium text-slate-200">任务级 LLM 模型覆盖（可选，默认继承全局路由与故障转移链）</div>
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div>
                <label class="mb-1 block text-[11px] text-slate-400">Planner 专属模型覆盖</label>
                <select
                  v-model="plannerProfileId"
                  class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1.5 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
                >
                  <option value="">继承全局设置</option>
                  <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                    {{ p.name }} ({{ p.model }})
                  </option>
                </select>
              </div>
              <div>
                <label class="mb-1 block text-[11px] text-slate-400">Worker 专属模型覆盖</label>
                <select
                  v-model="workerProfileId"
                  class="w-full rounded-lg border border-[#1E293B] bg-[#020617] px-2.5 py-1.5 text-xs text-slate-100 focus:border-cyan-500/60 focus:outline-none"
                >
                  <option value="">继承全局设置</option>
                  <option v-for="p in enabledProfiles" :key="p.id" :value="p.id">
                    {{ p.name }} ({{ p.model }})
                  </option>
                </select>
              </div>
            </div>
            <div>
              <label class="mb-1 block text-[11px] text-slate-400">
                任务级故障转移链（按点击先后排序；不选则继承全局链）
              </label>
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
                  {{ p.name }}
                </button>
              </div>
            </div>
          </div>

          <!-- 护栏与染色 -->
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

    <!-- 步骤 2：勾选测试模板 -->
    <div v-if="step === 2" class="space-y-4">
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

      <!-- 测试模板卡片 -->
      <div>
        <div class="mb-2 flex items-center justify-between">
          <span class="text-xs font-medium text-slate-200">自由勾选测试模板</span>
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

    <!-- 步骤 3：可选补充说明 -->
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
        <dl class="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <div>
            <dt class="text-slate-500">目标地址</dt>
            <dd class="mt-0.5 truncate font-mono-code text-cyan-300">{{ targetUrl }}</dd>
          </div>
          <div>
            <dt class="text-slate-500">业务主体 / 并发与超时</dt>
            <dd class="mt-0.5 text-slate-200">
              {{ company || '按根域名自动归类' }} ·
              {{ workerConcurrency || globalSettings.default_worker_concurrency }}W ·
              {{ timeoutMinutes || globalSettings.default_timeout_minutes }} 分钟
            </dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-slate-500">护栏与染色</dt>
            <dd class="mt-0.5 text-slate-200">
              QPS ≤ {{ maxQps }} · 预算 {{ maxRequests }} 次 · {{ dyeHeader }}
            </dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-slate-500">已勾选模板（{{ selectedTemplateIds.length }} 项）</dt>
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
