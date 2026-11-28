<script setup lang="ts">
import { reactive, ref } from 'vue'
import { ShieldCheck, Sparkles } from 'lucide-vue-next'
import Dialog from '@/components/ui/Dialog.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import type { CreateProjectPayload } from '@/api/types'

defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  close: []
  submit: [payload: CreateProjectPayload]
}>()

const submitting = ref(false)
const form = reactive({
  name: '',
  description: '',
  authorized: true,
  allowedHostsText: '127.0.0.1:8080, localhost:8080',
  allowedPathsText: '/lab/api/v2/app/*, /lab/h5/*, /lab/api/v1/email/*',
  maxQps: '10',
  maxRequests: '120',
  dyeHeader: 'X-GatePilot-Dye',
  dyeValue: 'authorized-eval',
  credentialPrefix: 'gp_test_',
})

function fillLabPreset() {
  form.name = 'Local Target Lab Evaluation'
  form.description = 'Authorized local multi-entry registration defense evaluation.'
  form.authorized = true
  form.allowedHostsText = '127.0.0.1:8080, localhost:8080'
  form.allowedPathsText = '/lab/api/v2/app/*, /lab/h5/*, /lab/api/v1/email/*'
  form.maxQps = '10'
  form.maxRequests = '120'
  form.dyeHeader = 'X-GatePilot-Dye'
  form.dyeValue = 'authorized-eval'
  form.credentialPrefix = 'gp_test_'
}

function handleSubmit() {
  if (!form.name.trim()) return
  submitting.value = true
  const splitList = (raw: string) =>
    raw
      .split(/[,\n]/)
      .map((s) => s.trim())
      .filter(Boolean)

  emit('submit', {
    name: form.name.trim(),
    description: form.description.trim(),
    authorized: form.authorized,
    allowed_hosts: splitList(form.allowedHostsText),
    allowed_paths: splitList(form.allowedPathsText),
    max_qps: Math.max(1, Number(form.maxQps) || 5),
    max_requests: Math.max(1, Number(form.maxRequests) || 100),
    dye_header: form.dyeHeader.trim() || 'X-GatePilot-Dye',
    dye_value: form.dyeValue.trim() || 'authorized-eval',
    credential_prefix: form.credentialPrefix.trim() || 'gp_test_',
  })
  submitting.value = false
  form.name = ''
  form.description = ''
}
</script>

<template>
  <Dialog
    :open="open"
    title="Create Assessment Project"
    description="Configure authorized Guardrails scope, request budget, and end-to-end Traffic Dyeing headers."
    @close="emit('close')"
  >
    <form id="create-project-form" class="space-y-5" @submit.prevent="handleSubmit">
      <div class="flex items-center justify-between rounded-lg border border-cyan-500/25 bg-cyan-500/5 px-3.5 py-2.5">
        <div class="flex items-center gap-2 text-xs text-cyan-200">
          <ShieldCheck class="h-4 w-4 text-cyan-400" />
          <span>Guardrails enforce strict host/path allowlists and request budgets on every probe.</span>
        </div>
        <Button size="sm" variant="cyan" @click="fillLabPreset">
          <Sparkles class="h-3.5 w-3.5" />
          Target Lab Preset
        </Button>
      </div>

      <div class="grid gap-4 sm:grid-cols-2">
        <div class="sm:col-span-2">
          <label class="mb-1.5 block text-xs font-medium text-slate-300">Project Name *</label>
          <Input v-model="form.name" placeholder="e.g. Staging Promo Registration Audit" />
        </div>

        <div class="sm:col-span-2">
          <label class="mb-1.5 block text-xs font-medium text-slate-300">Description</label>
          <Input v-model="form.description" placeholder="Scope notes and registration channels under test" />
        </div>

        <div>
          <label class="mb-1.5 block text-xs font-medium text-slate-300">Allowed Hosts (comma-separated)</label>
          <Input v-model="form.allowedHostsText" class="font-mono-code text-xs" placeholder="127.0.0.1:8080" />
        </div>

        <div>
          <label class="mb-1.5 block text-xs font-medium text-slate-300">Allowed Paths (comma-separated)</label>
          <Input v-model="form.allowedPathsText" class="font-mono-code text-xs" placeholder="/lab/*" />
        </div>

        <div>
          <label class="mb-1.5 block text-xs font-medium text-slate-300">Max QPS</label>
          <Input v-model="form.maxQps" type="number" class="font-mono-code text-xs" />
        </div>

        <div>
          <label class="mb-1.5 block text-xs font-medium text-slate-300">Max Request Budget</label>
          <Input v-model="form.maxRequests" type="number" class="font-mono-code text-xs" />
        </div>
      </div>

      <div class="rounded-xl border border-[#1E293B] bg-[#020617]/70 p-4">
        <div class="mb-3 flex items-center justify-between">
          <span class="text-xs font-semibold uppercase tracking-wider text-slate-400">Traffic Dyeing &amp; Isolation</span>
          <label class="flex items-center gap-2 text-xs text-emerald-300 cursor-pointer">
            <input
              v-model="form.authorized"
              type="checkbox"
              class="h-4 w-4 rounded border-[#334155] bg-[#0F172A] accent-emerald-500"
            />
            <span>Explicitly Authorized Target</span>
          </label>
        </div>

        <div class="grid gap-3 sm:grid-cols-3">
          <div>
            <label class="mb-1 block text-[11px] text-slate-400">Dye Header</label>
            <Input v-model="form.dyeHeader" class="font-mono-code text-xs" />
          </div>
          <div>
            <label class="mb-1 block text-[11px] text-slate-400">Dye Value</label>
            <Input v-model="form.dyeValue" class="font-mono-code text-xs" />
          </div>
          <div>
            <label class="mb-1 block text-[11px] text-slate-400">Test Account Prefix</label>
            <Input v-model="form.credentialPrefix" class="font-mono-code text-xs" />
          </div>
        </div>
      </div>
    </form>

    <template #footer>
      <Button variant="ghost" @click="emit('close')">Cancel</Button>
      <Button
        variant="primary"
        type="submit"
        form="create-project-form"
        :disabled="submitting || !form.name.trim()"
      >
        Create Project
      </Button>
    </template>
  </Dialog>
</template>
