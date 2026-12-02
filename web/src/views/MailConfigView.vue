<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { CheckCircle2, Mail, Play, RefreshCw, Save, XCircle } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import PageHeader from '@/components/ui/PageHeader.vue'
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
  masked_token: '',
  has_secret: false,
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
      secret_token: '',
      masked_token: cfg.masked_token || '',
      has_secret: Boolean(cfg.has_secret),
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
    form.value = {
      ...form.value,
      ...saved,
      secret_token: '',
      masked_token: saved.masked_token || '',
      has_secret: Boolean(saved.has_secret),
    }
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
    <PageHeader
      title="邮箱验证通道配置"
      subtitle="接入 Cloudflare Email Routing + Email Worker，让 AI 自动分配一次性测试邮箱并实时提取验证码与激活链接"
    >
      <template #badge>
        <Badge :variant="form.enabled ? 'emerald' : 'slate'">
          {{ form.enabled ? '已启用自动收信' : '未启用' }}
        </Badge>
      </template>
      <template #actions>
        <Button variant="outline" size="sm" :disabled="loading" @click="loadConfig">
          <RefreshCw class="h-3.5 w-3.5" :class="loading && 'animate-spin'" />
          <span>刷新</span>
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

    <div class="grid grid-cols-1 gap-5 lg:grid-cols-12">
      <!-- 左侧配置表单 -->
      <Card class="space-y-4 lg:col-span-7">
        <div class="flex items-center justify-between border-b border-neutral-200 pb-3">
          <div class="flex items-center gap-2">
            <Mail class="h-4 w-4 text-neutral-700" />
            <h2 class="text-sm font-semibold text-neutral-950">Cloudflare 邮箱接入参数</h2>
          </div>
          <label class="inline-flex items-center gap-2 text-xs text-neutral-700 cursor-pointer">
            <input
              v-model="form.enabled"
              type="checkbox"
              class="h-4 w-4 rounded border-neutral-300 bg-white accent-neutral-900"
            />
            <span>启用此通道</span>
          </label>
        </div>

        <div class="space-y-4">
          <div>
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">泛解析收信域名（Domain）</label>
            <Input v-model="form.domain" placeholder="例如：eval.yourdomain.com" />
            <p class="mt-1 text-[11px] text-neutral-500">
              AI 执行「邮箱二次校验」模板时，将自动分配类似 gp-xxxx@eval.yourdomain.com 的测试邮箱。
            </p>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">收信模式（Mode）</label>
            <div class="grid grid-cols-2 gap-2.5">
              <button
                type="button"
                class="rounded-xl border p-3 text-left transition-all cursor-pointer"
                :class="
                  form.mode === 'pull'
                    ? 'border-neutral-950 bg-neutral-50 text-neutral-950 ring-1 ring-neutral-950'
                    : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400'
                "
                @click="form.mode = 'pull'"
              >
                <div class="text-xs font-semibold">Pull 拉取模式（推荐）</div>
                <p class="mt-1 text-[11px] text-neutral-500">本地/内网即可使用，GatePilot 主动轮询 Worker KV。</p>
              </button>
              <button
                type="button"
                class="rounded-xl border p-3 text-left transition-all cursor-pointer"
                :class="
                  form.mode === 'push'
                    ? 'border-neutral-950 bg-neutral-50 text-neutral-950 ring-1 ring-neutral-950'
                    : 'border-neutral-200 bg-white text-neutral-700 hover:border-neutral-400'
                "
                @click="form.mode = 'push'"
              >
                <div class="text-xs font-semibold">Push 推送模式</div>
                <p class="mt-1 text-[11px] text-neutral-500">Cloudflare Worker 收到邮件后实时 Webhook 推送。</p>
              </button>
            </div>
          </div>

          <div v-if="form.mode === 'pull'">
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">Cloudflare Worker URL</label>
            <Input v-model="form.worker_url" placeholder="https://gatepilot-mail-worker.your-subdomain.workers.dev" />
          </div>

          <div v-else>
            <label class="mb-1.5 block text-xs font-medium text-neutral-700">GatePilot Webhook 回调地址</label>
            <Input v-model="form.webhook_url" placeholder="https://gatepilot.yourdomain.com/api/v1/webhooks/mail" />
          </div>

          <div>
            <div class="mb-1.5 flex items-center justify-between gap-2">
              <label class="block text-xs font-medium text-neutral-700">鉴权密钥（Secret Token）</label>
              <span
                v-if="form.has_secret"
                class="font-mono-code text-[11px] text-emerald-700"
              >
                已配置：{{ form.masked_token || '****' }}（留空保持不变）
              </span>
            </div>
            <Input
              v-model="form.secret_token"
              type="password"
              :placeholder="
                form.has_secret
                  ? '已配置密钥，留空沿用当前密钥，或输入新密钥覆盖'
                  : '与 Cloudflare Worker 环境变量 GATEPILOT_SECRET 保持一致'
              "
            />
          </div>
        </div>

        <!-- 连通性测试结果 -->
        <div
          v-if="testResult"
          class="flex items-start gap-2.5 rounded-xl border px-3.5 py-3 text-xs"
          :class="
            testResult.ok
              ? 'border-emerald-300 bg-emerald-50 text-emerald-800'
              : 'border-red-300 bg-red-50 text-red-700'
          "
        >
          <CheckCircle2 v-if="testResult.ok" class="mt-0.5 h-4 w-4 shrink-0 text-emerald-700" />
          <XCircle v-else class="mt-0.5 h-4 w-4 shrink-0 text-red-600" />
          <div>
            <div class="font-medium">{{ testResult.ok ? '邮箱通道连通正常' : '邮箱通道测试未通过' }}</div>
            <p class="mt-0.5 text-[11px] opacity-90">{{ testResult.message }}</p>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-end gap-2 border-t border-neutral-200 pt-4">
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
        <h2 class="border-b border-neutral-200 pb-3 text-sm font-semibold text-neutral-950">
          Cloudflare Worker 快速部署说明
        </h2>
        <ol class="space-y-3 text-xs leading-relaxed text-neutral-700">
          <li>
            <span class="font-semibold text-neutral-950">1. 开启 Email Routing：</span>
            在 Cloudflare 控制台选中测试域名，启用 Email Routing 并添加 Catch-All 规则，动作选择「Send to a Worker」。
          </li>
          <li>
            <span class="font-semibold text-neutral-950">2. 部署内置 Worker 脚本：</span>
            仓库已提供开箱即用的 <code class="rounded border border-neutral-200 bg-neutral-100 px-1.5 py-0.5 font-mono-code text-neutral-900">deploy/cloudflare-mail-worker/worker.js</code>，部署到 Cloudflare Workers。
          </li>
          <li>
            <span class="font-semibold text-neutral-950">3. 绑定 KV 与密钥：</span>
            Pull 模式需绑定名为 <code class="rounded border border-neutral-200 bg-neutral-100 px-1.5 py-0.5 font-mono-code text-neutral-900">MAIL_KV</code> 的 KV 命名空间，并配置环境变量：
          </li>
        </ol>

        <pre class="overflow-x-auto rounded-xl border border-neutral-200 bg-neutral-50 p-3.5 font-mono-code text-[11px] text-neutral-800"># Pull 模式（推荐，无需公网暴露 GatePilot）
GATEPILOT_SECRET=your-strong-secret-token

# Push 模式（可选）
GATEPILOT_WEBHOOK_URL=https://your-host/api/v1/webhooks/mail
GATEPILOT_SECRET=your-strong-secret-token</pre>

        <div class="rounded-xl border border-neutral-200 bg-neutral-50 p-3 text-[11px] text-neutral-600">
          提示：若暂未配置外部邮箱，GatePilot 仍可正常执行除「邮箱二次校验」之外的全部注册防护评估模板。
        </div>
      </Card>
    </div>
  </div>
</template>
