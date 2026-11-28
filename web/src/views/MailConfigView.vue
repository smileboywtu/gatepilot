<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import {
  CheckCircle2,
  Copy,
  Eye,
  EyeOff,
  Mail,
  Save,
  Wifi,
  XCircle,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import Select from '@/components/ui/Select.vue'
import type { MailConfig, MailTestResult } from '@/api/types'

const props = defineProps<{
  config: MailConfig
  saving: boolean
  testing: boolean
  testResult: MailTestResult | null
}>()

const emit = defineEmits<{
  save: [cfg: MailConfig]
  test: [cfg: MailConfig]
}>()

const showSecret = ref(false)
const copied = ref(false)
const form = reactive<MailConfig>({ ...props.config })

watch(
  () => props.config,
  (next) => {
    Object.assign(form, next)
  },
  { deep: true },
)

const WORKER_SNIPPET = `# 1. Cloudflare Dashboard -> Email -> Email Routing -> Routing Rules -> Catch-all -> Send to Worker
# 2. Deploy deploy/cloudflare-mail-worker/worker.js with Wrangler:
wrangler secret put GATEPILOT_SECRET
# Optional (KV pull mode): bind KV namespace MAIL_KV
# Optional (Webhook push mode): set var GATEPILOT_WEBHOOK_URL="https://<your-gatepilot>/api/v1/webhooks/mail"
wrangler deploy`

function copyInstructions() {
  navigator.clipboard?.writeText(WORKER_SNIPPET)
  copied.value = true
  window.setTimeout(() => {
    copied.value = false
  }, 1800)
}
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 class="text-lg font-semibold text-slate-100">Cloudflare Email Routing &amp; Worker Config</h2>
        <p class="text-xs text-slate-400">
          Zero-cost catch-all verification receiver for PB-05 (Email Alias &amp; Catch-All Registration Defense).
        </p>
      </div>
      <Badge :variant="form.enabled ? 'emerald' : 'slate'">
        <Mail class="h-3 w-3" />
        {{ form.enabled ? 'Cloudflare Mail Enabled' : 'Disabled (Using Local SMTP)' }}
      </Badge>
    </div>

    <div class="grid gap-6 lg:grid-cols-12">
      <!-- Config Form -->
      <Card class="lg:col-span-7 space-y-5">
        <div class="flex items-center justify-between border-b border-[#1E293B] pb-3.5">
          <div>
            <h3 class="text-sm font-semibold text-slate-100">Worker Connection Parameters</h3>
            <p class="text-xs text-slate-400">Choose KV Pull mode (zero public ingress) or Webhook Push mode.</p>
          </div>
          <label class="flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
            <input
              v-model="form.enabled"
              type="checkbox"
              class="h-4 w-4 rounded border-[#334155] bg-[#020617] accent-cyan-500"
            />
            <span>Enabled</span>
          </label>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-300">Catch-All Domain</label>
            <Input v-model="form.domain" class="font-mono-code text-xs" placeholder="mail-lab.example.org" />
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-slate-300">Delivery Mode</label>
            <Select
              v-model="form.mode"
              :options="[
                { value: 'pull', label: 'pull — Cloudflare KV Polling (Recommended)' },
                { value: 'push', label: 'push — Webhook to /api/v1/webhooks/mail' },
              ]"
            />
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-300">Cloudflare Worker URL</label>
            <Input
              v-model="form.worker_url"
              class="font-mono-code text-xs"
              placeholder="https://gatepilot-mail-worker.<subdomain>.workers.dev"
            />
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-300">
              GatePilot Webhook URL
              <span class="text-slate-500">(required for push mode)</span>
            </label>
            <Input
              v-model="form.webhook_url"
              class="font-mono-code text-xs"
              placeholder="https://gatepilot.example.org/api/v1/webhooks/mail"
            />
          </div>

          <div class="sm:col-span-2">
            <label class="mb-1.5 block text-xs font-medium text-slate-300">Shared Secret Token (Bearer Auth)</label>
            <div class="flex gap-2">
              <Input
                v-model="form.secret_token"
                :type="showSecret ? 'text' : 'password'"
                class="font-mono-code text-xs"
                placeholder="GATEPILOT_SECRET"
              />
              <Button variant="outline" size="icon" @click="showSecret = !showSecret">
                <EyeOff v-if="showSecret" class="h-4 w-4" />
                <Eye v-else class="h-4 w-4" />
              </Button>
            </div>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-3 border-t border-[#1E293B] pt-4">
          <Button variant="cyan" :disabled="testing" @click="emit('test', { ...form })">
            <Wifi class="h-4 w-4" />
            {{ testing ? 'Testing Connectivity...' : 'Test Connectivity' }}
          </Button>
          <Button variant="primary" :disabled="saving" @click="emit('save', { ...form })">
            <Save class="h-4 w-4" />
            {{ saving ? 'Saving...' : 'Save Configuration' }}
          </Button>
        </div>

        <!-- Connectivity Test Result -->
        <div
          v-if="testResult"
          :class="[
            'flex items-start gap-3 rounded-xl border p-3.5 text-xs',
            testResult.ok
              ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-200'
              : 'border-red-500/35 bg-red-500/10 text-red-200',
          ]"
        >
          <CheckCircle2 v-if="testResult.ok" class="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
          <XCircle v-else class="mt-0.5 h-4 w-4 shrink-0 text-red-400" />
          <div class="space-y-1">
            <div class="font-semibold">
              {{ testResult.ok ? 'Connectivity Verified' : 'Connectivity Failed' }}
              <span v-if="testResult.latency_ms" class="ml-2 font-mono-code text-[11px] opacity-80">
                {{ testResult.latency_ms }}ms
              </span>
            </div>
            <p class="opacity-90">{{ testResult.message }}</p>
          </div>
        </div>
      </Card>

      <!-- Worker Setup Instructions -->
      <Card class="lg:col-span-5 space-y-4">
        <div class="flex items-center justify-between">
          <div>
            <h3 class="text-sm font-semibold text-slate-100">Cloudflare Worker Setup Guide</h3>
            <p class="text-xs text-slate-400">Uses repo template <code class="font-mono-code text-cyan-300">deploy/cloudflare-mail-worker/worker.js</code></p>
          </div>
          <Button size="sm" variant="outline" @click="copyInstructions">
            <Copy class="h-3.5 w-3.5" />
            {{ copied ? 'Copied' : 'Copy' }}
          </Button>
        </div>

        <ol class="space-y-2.5 text-xs text-slate-300 list-decimal list-inside">
          <li>Add a test domain to Cloudflare and enable <strong>Email Routing</strong>.</li>
          <li>Create a Worker from <code class="font-mono-code text-cyan-300">deploy/cloudflare-mail-worker/worker.js</code>.</li>
          <li>Route the Catch-All address (<code class="font-mono-code text-slate-200">*@your-domain</code>) to that Worker.</li>
          <li>Configure <code class="font-mono-code text-amber-300">GATEPILOT_SECRET</code> matching the Secret Token on the left.</li>
          <li>
            For <strong>pull</strong> mode (local dev without public IP), bind KV namespace
            <code class="font-mono-code text-emerald-300">MAIL_KV</code>; for <strong>push</strong> mode, set
            <code class="font-mono-code text-cyan-300">GATEPILOT_WEBHOOK_URL</code>.
          </li>
        </ol>

        <pre class="overflow-x-auto rounded-xl border border-[#1E293B] bg-[#020617] p-3.5 font-mono-code text-[11px] leading-relaxed text-cyan-200">{{ WORKER_SNIPPET }}</pre>
      </Card>
    </div>
  </div>
</template>
