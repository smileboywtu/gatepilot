<script setup lang="ts">
import { ref } from 'vue'
import { FileCode2, Terminal, Upload } from 'lucide-vue-next'
import Dialog from '@/components/ui/Dialog.vue'
import Button from '@/components/ui/Button.vue'
import Tabs from '@/components/ui/Tabs.vue'
import type { ImportPayload } from '@/api/types'

defineProps<{
  open: boolean
  projectName: string
}>()

const emit = defineEmits<{
  close: []
  import: [payload: ImportPayload]
}>()

const format = ref<'curl' | 'har'>('curl')
const content = ref('')

const SAMPLE_CURL = `curl -X POST 'http://127.0.0.1:8080/lab/h5/register' \\
  -H 'Content-Type: application/json' \\
  -H 'X-Forwarded-For: 198.51.100.12' \\
  --data-raw '{"account":"gp_test_h5_01"}'`

const SAMPLE_HAR = JSON.stringify(
  {
    log: {
      version: '1.2',
      entries: [
        {
          request: {
            method: 'POST',
            url: 'http://127.0.0.1:8080/lab/api/v2/app/register',
            headers: [
              { name: 'Content-Type', value: 'application/json' },
              { name: 'X-Device-ID', value: '550e8400-e29b-41d4-a716-446655440001' },
            ],
            postData: {
              mimeType: 'application/json',
              text: '{"account":"gp_test_app_01","captcha_token":"valid-captcha-demo"}',
            },
          },
        },
        {
          request: {
            method: 'POST',
            url: 'http://127.0.0.1:8080/lab/api/v1/email/send-code',
            headers: [{ name: 'Content-Type', value: 'application/json' }],
            postData: {
              mimeType: 'application/json',
              text: '{"email":"gp_test_01@mail-lab.example.org"}',
            },
          },
        },
      ],
    },
  },
  null,
  2,
)

function loadSample() {
  content.value = format.value === 'curl' ? SAMPLE_CURL : SAMPLE_HAR
}

function handleFileUpload(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => {
    content.value = String(reader.result ?? '')
    if (file.name.toLowerCase().endsWith('.har') || file.name.toLowerCase().endsWith('.json')) {
      format.value = 'har'
    }
  }
  reader.readAsText(file)
}

function submitImport() {
  if (!content.value.trim()) return
  emit('import', {
    format: format.value,
    content: content.value.trim(),
  })
}
</script>

<template>
  <Dialog
    :open="open"
    title="Import HAR / cURL Registration Traffic"
    :description="`Auto-discover registration entry points and build the Asset Graph for ${projectName}.`"
    @close="emit('close')"
  >
    <div class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <Tabs
          :model-value="format"
          :items="[
            { id: 'curl', label: 'cURL Command' },
            { id: 'har', label: 'HAR 1.2 JSON' },
          ]"
          @update:model-value="(v) => (format = v as 'curl' | 'har')"
        />

        <div class="flex items-center gap-2">
          <Button size="sm" variant="outline" @click="loadSample">
            <Terminal v-if="format === 'curl'" class="h-3.5 w-3.5 text-cyan-400" />
            <FileCode2 v-else class="h-3.5 w-3.5 text-cyan-400" />
            Load Sample {{ format.toUpperCase() }}
          </Button>
          <label
            class="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg border border-[#1E293B] bg-[#020617] px-3 text-xs font-medium text-slate-300 transition-colors hover:border-cyan-500/40 hover:text-cyan-300"
          >
            <Upload class="h-3.5 w-3.5" />
            <span>Upload File</span>
            <input type="file" accept=".har,.json,.txt,.sh" class="hidden" @change="handleFileUpload" />
          </label>
        </div>
      </div>

      <div>
        <textarea
          v-model="content"
          rows="12"
          :placeholder="
            format === 'curl'
              ? 'Paste one or more curl commands copied from browser DevTools...'
              : 'Paste exported .har JSON payload from browser Network tab...'
          "
          class="w-full rounded-xl border border-[#1E293B] bg-[#020617] p-3.5 font-mono-code text-xs leading-relaxed text-slate-200 placeholder:text-slate-500 focus:border-cyan-500/60 focus:outline-none focus:ring-2 focus:ring-cyan-500/20"
        />
      </div>
    </div>

    <template #footer>
      <Button variant="ghost" @click="emit('close')">Cancel</Button>
      <Button variant="primary" :disabled="!content.trim()" @click="submitImport">
        Parse &amp; Import to Asset Graph
      </Button>
    </template>
  </Dialog>
</template>
