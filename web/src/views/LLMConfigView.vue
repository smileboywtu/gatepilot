<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Bot, CheckCircle2, Play, Save, ShieldCheck, XCircle } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import { getLLMConfig, testLLMConfig, updateLLMConfig } from '@/api/client'
import type { LLMConfig, LLMProvider, LLMTestResult } from '@/api/types'

const emit = defineEmits<{
  updated: [configured: boolean]
}>()

const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const errorMsg = ref('')
const feedbackMsg = ref('')
const testResult = ref<LLMTestResult | null>(null)

const provider = ref<LLMProvider>('openai')
const baseUrl = ref('https://api.openai.com/v1')
const apiKey = ref('')
const maskedKey = ref('')
const model = ref('gpt-4o')
const maxTokens = ref(4096)
const configured = ref(false)

const PRESETS: Array<{ label: string; provider: LLMProvider; baseUrl: string; model: string }> = [
  { label: 'OpenAI 官方', provider: 'openai', baseUrl: 'https://api.openai.com/v1', model: 'gpt-4o' },
  { label: 'DeepSeek', provider: 'openai', baseUrl: 'https://api.deepseek.com/v1', model: 'deepseek-chat' },
  { label: 'Anthropic Claude', provider: 'anthropic', baseUrl: 'https://api.anthropic.com', model: 'claude-3-7-sonnet-latest' },
  { label: '本地 Ollama', provider: 'openai', baseUrl: 'http://127.0.0.1:11434/v1', model: 'qwen2.5:14b' },
]

function applyPreset(p: (typeof PRESETS)[number]) {
  provider.value = p.provider
  baseUrl.value = p.baseUrl
  model.value = p.model
}

function switchProvider(next: LLMProvider) {
  provider.value = next
  if (next === 'anthropic' && baseUrl.value.includes('openai.com')) {
    baseUrl.value = 'https://api.anthropic.com'
    if (model.value === 'gpt-4o') model.value = 'claude-3-7-sonnet-latest'
  }
  if (next === 'openai' && baseUrl.value.includes('anthropic.com')) {
    baseUrl.value = 'https://api.openai.com/v1'
    if (model.value.startsWith('claude')) model.value = 'gpt-4o'
  }
}

async function loadConfig() {
  loading.value = true
  errorMsg.value = ''
  try {
    const cfg: LLMConfig = await getLLMConfig()
    provider.value = cfg.provider === 'anthropic' ? 'anthropic' : 'openai'
    baseUrl.value = cfg.base_url || (provider.value === 'anthropic' ? 'https://api.anthropic.com' : 'https://api.openai.com/v1')
    maskedKey.value = cfg.masked_key || ''
    model.value = cfg.model || (provider.value === 'anthropic' ? 'claude-3-7-sonnet-latest' : 'gpt-4o')
    maxTokens.value = cfg.max_tokens || 4096
    configured.value = Boolean(cfg.configured)
    apiKey.value = ''
    emit('updated', configured.value)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载 LLM 配置失败'
  } finally {
    loading.value = false
  }
}

async function handleSave() {
  saving.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const payload: Partial<LLMConfig> = {
      provider: provider.value,
      base_url: baseUrl.value.trim(),
      model: model.value.trim(),
      max_tokens: Number(maxTokens.value) || 4096,
    }
    if (apiKey.value.trim()) {
      payload.api_key = apiKey.value.trim()
    }
    const saved = await updateLLMConfig(payload)
    configured.value = Boolean(saved.configured)
    maskedKey.value = saved.masked_key || maskedKey.value
    apiKey.value = ''
    feedbackMsg.value = 'LLM 模型配置已保存生效'
    emit('updated', configured.value)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '保存 LLM 配置失败'
  } finally {
    saving.value = false
  }
}

async function handleTest() {
  testing.value = true
  errorMsg.value = ''
  testResult.value = null
  try {
    const payload: Partial<LLMConfig> = {
      provider: provider.value,
      base_url: baseUrl.value.trim(),
      model: model.value.trim(),
      max_tokens: Number(maxTokens.value) || 4096,
    }
    if (apiKey.value.trim()) {
      payload.api_key = apiKey.value.trim()
    }
    testResult.value = await testLLMConfig(payload)
  } catch (err) {
    testResult.value = {
      ok: false,
      message: err instanceof Error ? err.message : '连通性测试失败',
    }
  } finally {
    testing.value = false
  }
}

onMounted(() => {
  loadConfig()
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-slate-100">LLM 探索大脑配置</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          为 AI Planner 与自主探测 Worker 配置大模型接口，支持 OpenAI 兼容协议与 Anthropic 原生协议
        </p>
      </div>
      <Badge :variant="configured ? 'emerald' : 'amber'">
        {{ configured ? '已配置可用模型' : '尚未配置 API Key' }}
      </Badge>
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

    <div class="grid grid-cols-1 gap-5 lg:grid-cols-12">
      <Card class="space-y-5 lg:col-span-8">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <Bot class="h-4 w-4 text-cyan-400" />
            <h2 class="text-sm font-semibold text-slate-100">模型协议与凭证</h2>
          </div>
          <div class="flex flex-wrap gap-1.5">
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
        </div>

        <!-- 协议切换 -->
        <div>
          <label class="mb-1.5 block text-xs font-medium text-slate-200">接口协议类型</label>
          <div class="grid grid-cols-2 gap-2.5">
            <button
              type="button"
              class="rounded-xl border p-3 text-left transition-all cursor-pointer"
              :class="
                provider === 'openai'
                  ? 'border-cyan-500/60 bg-cyan-500/12 text-slate-100'
                  : 'border-[#1E293B] bg-[#020617]/60 text-slate-400 hover:border-slate-600'
              "
              @click="switchProvider('openai')"
            >
              <div class="text-xs font-semibold">OpenAI 兼容协议</div>
              <p class="mt-1 text-[11px] text-slate-400">支持 OpenAI、DeepSeek、通义、OpenRouter、Ollama 等 /chat/completions。</p>
            </button>
            <button
              type="button"
              class="rounded-xl border p-3 text-left transition-all cursor-pointer"
              :class="
                provider === 'anthropic'
                  ? 'border-cyan-500/60 bg-cyan-500/12 text-slate-100'
                  : 'border-[#1E293B] bg-[#020617]/60 text-slate-400 hover:border-slate-600'
              "
              @click="switchProvider('anthropic')"
            >
              <div class="text-xs font-semibold">Anthropic 原生协议</div>
              <p class="mt-1 text-[11px] text-slate-400">直连 Claude /v1/messages 原生 tool_use 工具调用。</p>
            </button>
          </div>
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">Base URL</label>
            <Input v-model="baseUrl" placeholder="https://api.openai.com/v1" />
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 flex items-center justify-between text-xs font-medium text-slate-200">
              <span>API Key</span>
              <span v-if="maskedKey" class="font-mono-code text-[11px] font-normal text-emerald-400">
                当前已保存：{{ maskedKey }}
              </span>
            </label>
            <Input
              v-model="apiKey"
              type="password"
              :placeholder="maskedKey ? '留空保持当前已保存密钥，输入新值则覆盖更新' : '请输入模型 API Key（如 sk-...）'"
            />
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">模型名称（Model）</label>
            <Input v-model="model" placeholder="例如：gpt-4o / deepseek-chat / claude-3-7-sonnet-latest" />
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">单次最大输出 Token</label>
            <Input
              :model-value="String(maxTokens)"
              type="number"
              @update:model-value="(v) => (maxTokens = Math.max(512, Number(v) || 4096))"
            />
          </div>
        </div>

        <!-- 测试连通性结果 -->
        <div
          v-if="testResult"
          class="flex items-start gap-2.5 rounded-xl border px-3.5 py-3 text-xs"
          :class="
            testResult.ok
              ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-200'
              : 'border-red-500/40 bg-red-500/10 text-red-200'
          "
        >
          <CheckCircle2 v-if="testResult.ok" class="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
          <XCircle v-else class="mt-0.5 h-4 w-4 shrink-0 text-red-400" />
          <div>
            <div class="font-medium">
              {{ testResult.ok ? '模型连通性验证通过' : '模型连通性验证失败' }}
              <span v-if="testResult.latency_ms" class="ml-1.5 font-mono-code text-[11px] opacity-80">
                ({{ testResult.latency_ms }} ms)
              </span>
            </div>
            <p class="mt-0.5 text-[11px] opacity-90">{{ testResult.message }}</p>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-end gap-2 border-t border-[#1E293B] pt-4">
          <Button variant="outline" :disabled="testing || loading" @click="handleTest">
            <Play class="h-3.5 w-3.5" />
            <span>{{ testing ? '测试中...' : '一键测试连通性' }}</span>
          </Button>
          <Button variant="primary" :disabled="saving || loading" @click="handleSave">
            <Save class="h-3.5 w-3.5" />
            <span>{{ saving ? '保存中...' : '保存配置' }}</span>
          </Button>
        </div>
      </Card>

      <!-- 右侧安全说明 -->
      <Card class="space-y-4 lg:col-span-4">
        <div class="flex items-center gap-2 border-b border-[#1E293B] pb-3">
          <ShieldCheck class="h-4 w-4 text-emerald-400" />
          <h2 class="text-sm font-semibold text-slate-100">自主探索模型选型建议</h2>
        </div>
        <ul class="space-y-3 text-xs leading-relaxed text-slate-300">
          <li>
            <strong class="text-cyan-300">推荐支持工具调用（Tool Calling）：</strong>
            GatePilot 自主探索引擎依赖多轮工具调用（页面抓取、HTTP 探针、资产与短板记录），建议选择工具调用能力稳定的模型。
          </li>
          <li>
            <strong class="text-cyan-300">密钥安全保护：</strong>
            API Key 仅保存在后端服务端内存中/配置中，GET 接口永远只返回脱敏掩码，不会向前端回传明文。
          </li>
          <li>
            <strong class="text-cyan-300">安全护栏隔离：</strong>
            无论模型生成何种探测意图，所有外发请求均强制经过授权域名白名单、QPS 限速、请求预算与流量染色层。
          </li>
        </ul>
      </Card>
    </div>
  </div>
</template>
