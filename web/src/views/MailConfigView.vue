<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { CheckCircle2, Mail, Play, Save, XCircle } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import { getMailConfig, testMailConfig, updateMailConfig } from '@/api/client'
import type { MailConfig, MailTestResult } from '@/api/types'

const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const feedbackMsg = ref('')
const errorMsg = ref('')
const testResult = ref<MailTestResult | null>(null)

const form = ref<MailConfig>({
  domain: '',
  mode: 'pull',
  worker_url: '',
  webhook_url: '',
  secret_token: '',
  enabled: false,
})

async function loadConfig() {
  loading.value = true
  errorMsg.value = ''
  try {
    const cfg = await getMailConfig()
    form.value = {
      domain: cfg.domain || '',
      mode: cfg.mode === 'push' ? 'push' : 'pull',
      worker_url: cfg.worker_url || '',
      webhook_url: cfg.webhook_url || '',
      secret_token: cfg.secret_token || '',
      enabled: Boolean(cfg.enabled),
      configured: cfg.configured,
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载邮箱配置失败'
  } finally {
    loading.value = false
  }
}

async function handleSave() {
  saving.value = true
  errorMsg.value = ''
  feedbackMsg.value = ''
  try {
    const saved = await updateMailConfig(form.value)
    form.value = { ...form.value, ...saved }
    feedbackMsg.value = '邮箱验证通道配置已保存'
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '保存邮箱配置失败'
  } finally {
    saving.value = false
  }
}

async function handleTest() {
  testing.value = true
  errorMsg.value = ''
  testResult.value = null
  try {
    testResult.value = await testMailConfig(form.value)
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
        <h1 class="text-xl font-semibold text-slate-100">邮箱验证通道配置</h1>
        <p class="mt-0.5 text-xs text-slate-400">
          接入 Cloudflare Email Routing + Email Worker，让 AI 自动分配一次性测试邮箱并实时提取验证码与激活链接
        </p>
      </div>
      <Badge :variant="form.enabled ? 'emerald' : 'slate'">
        {{ form.enabled ? '已启用自动收信' : '未启用' }}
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
      <!-- 左侧配置表单 -->
      <Card class="space-y-4 lg:col-span-7">
        <div class="flex items-center justify-between border-b border-[#1E293B] pb-3">
          <div class="flex items-center gap-2">
            <Mail class="h-4 w-4 text-cyan-400" />
            <h2 class="text-sm font-semibold text-slate-100">Cloudflare 邮箱接入参数</h2>
          </div>
          <label class="inline-flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
            <input
              v-model="form.enabled"
              type="checkbox"
              class="h-4 w-4 rounded border-[#334155] bg-[#020617] accent-cyan-500"
            />
            <span>启用此通道</span>
          </label>
        </div>

        <div class="space-y-4">
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">泛解析收信域名（Domain）</label>
            <Input v-model="form.domain" placeholder="例如：eval.yourdomain.com" />
            <p class="mt-1 text-[11px] text-slate-500">
              AI 执行「邮箱二次校验」模板时，将自动分配类似 gp-xxxx@eval.yourdomain.com 的测试邮箱。
            </p>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">收信模式（Mode）</label>
            <div class="grid grid-cols-2 gap-2.5">
              <button
                type="button"
                class="rounded-xl border p-3 text-left transition-all cursor-pointer"
                :class="
                  form.mode === 'pull'
                    ? 'border-cyan-500/60 bg-cyan-500/12 text-slate-100'
                    : 'border-[#1E293B] bg-[#020617]/60 text-slate-400 hover:border-slate-600'
                "
                @click="form.mode = 'pull'"
              >
                <div class="text-xs font-semibold">Pull 拉取模式（推荐）</div>
                <p class="mt-1 text-[11px] text-slate-400">本地/内网即可使用，GatePilot 主动轮询 Worker KV。</p>
              </button>
              <button
                type="button"
                class="rounded-xl border p-3 text-left transition-all cursor-pointer"
                :class="
                  form.mode === 'push'
                    ? 'border-cyan-500/60 bg-cyan-500/12 text-slate-100'
                    : 'border-[#1E293B] bg-[#020617]/60 text-slate-400 hover:border-slate-600'
                "
                @click="form.mode = 'push'"
              >
                <div class="text-xs font-semibold">Push 推送模式</div>
                <p class="mt-1 text-[11px] text-slate-400">Cloudflare Worker 收到邮件后实时 Webhook 推送。</p>
              </button>
            </div>
          </div>

          <div v-if="form.mode === 'pull'">
            <label class="mb-1.5 block text-xs font-medium text-slate-200">Cloudflare Worker URL</label>
            <Input v-model="form.worker_url" placeholder="https://gatepilot-mail-worker.your-subdomain.workers.dev" />
          </div>

          <div v-else>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">GatePilot Webhook 回调地址</label>
            <Input v-model="form.webhook_url" placeholder="https://gatepilot.yourdomain.com/api/v1/webhooks/mail" />
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-200">鉴权密钥（Secret Token）</label>
            <Input
              v-model="form.secret_token"
              type="password"
              placeholder="与 Cloudflare Worker 环境变量 GATEPILOT_SECRET 保持一致"
            />
          </div>
        </div>

        <!-- 连通性测试结果 -->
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
            <div class="font-medium">{{ testResult.ok ? '邮箱通道连通正常' : '邮箱通道测试未通过' }}</div>
            <p class="mt-0.5 text-[11px] opacity-90">{{ testResult.message }}</p>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-end gap-2 border-t border-[#1E293B] pt-4">
          <Button variant="outline" :disabled="testing || loading" @click="handleTest">
            <Play class="h-3.5 w-3.5" />
            <span>{{ testing ? '测试中...' : '连通测试' }}</span>
          </Button>
          <Button variant="primary" :disabled="saving || loading" @click="handleSave">
            <Save class="h-3.5 w-3.5" />
            <span>{{ saving ? '保存中...' : '保存配置' }}</span>
          </Button>
        </div>
      </Card>

      <!-- 右侧 Cloudflare Worker 部署指南 -->
      <Card class="space-y-4 lg:col-span-5">
        <h2 class="border-b border-[#1E293B] pb-3 text-sm font-semibold text-slate-100">
          Cloudflare Worker 快速部署说明
        </h2>
        <ol class="space-y-3 text-xs leading-relaxed text-slate-300">
          <li>
            <span class="font-semibold text-cyan-300">1. 开启 Email Routing：</span>
            在 Cloudflare 控制台选中测试域名，启用 Email Routing 并添加 Catch-All 规则，动作选择「Send to a Worker」。
          </li>
          <li>
            <span class="font-semibold text-cyan-300">2. 部署内置 Worker 脚本：</span>
            仓库已提供开箱即用的 <code class="rounded bg-[#020617] px-1.5 py-0.5 font-mono-code text-cyan-300">deploy/cloudflare-mail-worker/worker.js</code>，部署到 Cloudflare Workers。
          </li>
          <li>
            <span class="font-semibold text-cyan-300">3. 绑定 KV 与密钥：</span>
            Pull 模式需绑定名为 <code class="rounded bg-[#020617] px-1.5 py-0.5 font-mono-code text-emerald-300">MAIL_KV</code> 的 KV 命名空间，并配置环境变量：
          </li>
        </ol>

        <pre class="overflow-x-auto rounded-xl border border-[#1E293B] bg-[#020617] p-3.5 font-mono-code text-[11px] text-slate-300"># Pull 模式（推荐，无需公网暴露 GatePilot）
GATEPILOT_SECRET=your-strong-secret-token

# Push 模式（可选）
GATEPILOT_WEBHOOK_URL=https://your-host/api/v1/webhooks/mail
GATEPILOT_SECRET=your-strong-secret-token</pre>

        <div class="rounded-xl border border-[#1E293B] bg-[#020617]/70 p-3 text-[11px] text-slate-400">
          提示：若暂未配置外部邮箱，GatePilot 仍可正常执行除「邮箱二次校验」之外的全部注册防护评估模板。
        </div>
      </Card>
    </div>
  </div>
</template>
