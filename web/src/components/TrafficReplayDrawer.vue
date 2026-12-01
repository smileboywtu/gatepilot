<script setup lang="ts">
import { computed, ref } from 'vue'
import { Check, Copy, Shield, Tag } from 'lucide-vue-next'
import Drawer from '@/components/ui/Drawer.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import { formatTime, prettyJson } from '@/lib/utils'
import type { TrafficRecord } from '@/api/types'

const props = defineProps<{
  open: boolean
  record: TrafficRecord | null
}>()

const emit = defineEmits<{
  close: []
}>()

const copied = ref(false)

const dyeTag = computed(() => {
  if (!props.record) return ''
  if (props.record.dye_header && props.record.dye_value) {
    return `${props.record.dye_header}: ${props.record.dye_value}`
  }
  const headers = props.record.request_headers || {}
  const key = Object.keys(headers).find((k) => k.toLowerCase().includes('gatepilot-dye'))
  if (key) return `${key}: ${headers[key]}`
  return props.record.dyed ? 'X-GatePilot-Dye' : ''
})

function statusVariant(code: number): 'emerald' | 'amber' | 'coral' | 'cyan' {
  if (code >= 200 && code < 300) return 'emerald'
  if (code === 429 || code === 403) return 'amber'
  if (code >= 400) return 'coral'
  return 'cyan'
}

async function copyCurl() {
  if (!props.record) return
  const headerFlags = Object.entries(props.record.request_headers || {})
    .map(([k, v]) => `-H '${k}: ${v}'`)
    .join(' ')
  const bodyFlag = props.record.request_body ? `--data-raw '${props.record.request_body.replace(/'/g, "'\\''")}'` : ''
  const cmd = `curl -X ${props.record.method} '${props.record.url}' ${headerFlags} ${bodyFlag}`.trim()
  try {
    await navigator.clipboard.writeText(cmd)
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 1800)
  } catch {
    // 剪贴板权限不可用时静默忽略
  }
}
</script>

<template>
  <Drawer
    :open="open"
    title="染色流量详情与回放"
    :subtitle="record ? `${record.method} ${record.url}` : ''"
    @close="emit('close')"
  >
    <div v-if="record" class="space-y-5">
      <!-- 顶部元数据条 -->
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-neutral-200/90 bg-white p-4 shadow-[0_1px_2px_rgba(9,9,11,0.05)]">
        <div class="flex flex-wrap items-center gap-2">
          <Badge variant="cyan" class="font-mono-code">{{ record.method }}</Badge>
          <Badge :variant="statusVariant(record.status_code)" class="font-mono-code">
            HTTP {{ record.status_code }}
          </Badge>
          <Badge variant="slate" class="font-mono-code">{{ record.latency_ms }} ms</Badge>
          <Badge v-if="dyeTag" variant="emerald">
            <Tag class="h-3 w-3" />
            <span>{{ dyeTag }}</span>
          </Badge>
          <Badge
            v-if="record.probe_meta?.tls_profile"
            variant="cyan"
            class="font-mono-code"
          >
            TLS: {{ record.probe_meta.tls_profile }}
          </Badge>
          <Badge
            v-if="record.probe_meta?.header_profile"
            variant="slate"
            class="font-mono-code"
          >
            Header: {{ record.probe_meta.header_profile }}
          </Badge>
          <Badge
            v-if="record.probe_meta?.browser_profile"
            variant="amber"
            class="font-mono-code"
          >
            Browser: {{ record.probe_meta.browser_profile }}
          </Badge>
          <Badge v-if="record.redacted !== false" variant="slate">
            <Shield class="h-3 w-3 text-neutral-700" />
            <span>敏感字段已脱敏</span>
          </Badge>
        </div>
        <div class="flex items-center gap-2">
          <span class="font-mono-code text-xs text-neutral-500">{{ formatTime(record.created_at) }}</span>
          <Button variant="outline" size="sm" @click="copyCurl">
            <Check v-if="copied" class="h-3.5 w-3.5 text-emerald-600" />
            <Copy v-else class="h-3.5 w-3.5" />
            <span>{{ copied ? '已复制 cURL' : '复制 cURL' }}</span>
          </Button>
        </div>
      </div>

      <!-- 请求详情 -->
      <section class="space-y-2.5">
        <h3 class="text-xs font-semibold tracking-wide text-neutral-900">请求详情（Request）</h3>
        <div class="rounded-xl border border-neutral-200/90 bg-white p-4 shadow-[0_1px_2px_rgba(9,9,11,0.05)]">
          <div class="mb-2 text-[11px] font-semibold text-neutral-500">请求头（Headers）</div>
          <div class="space-y-1 font-mono-code text-xs">
            <div
              v-for="(value, key) in record.request_headers"
              :key="key"
              class="flex gap-2 break-all"
            >
              <span
                class="shrink-0"
                :class="key.toLowerCase().includes('gatepilot-dye') ? 'font-semibold text-emerald-700' : 'font-medium text-neutral-900'"
              >
                {{ key }}:
              </span>
              <span class="text-neutral-700">{{ value }}</span>
            </div>
            <div v-if="!Object.keys(record.request_headers || {}).length" class="text-neutral-500">无请求头记录</div>
          </div>

          <div class="mt-4 mb-2 text-[11px] font-semibold text-neutral-500">请求体（Body）</div>
          <pre
            class="max-h-60 overflow-auto rounded-lg border border-neutral-200 bg-neutral-50 p-3 font-mono-code text-xs text-neutral-900"
          >{{ prettyJson(record.request_body) || '（空）' }}</pre>
        </div>
      </section>

      <!-- 响应详情 -->
      <section class="space-y-2.5">
        <h3 class="text-xs font-semibold tracking-wide text-neutral-900">响应详情（Response）</h3>
        <div class="rounded-xl border border-neutral-200/90 bg-white p-4 shadow-[0_1px_2px_rgba(9,9,11,0.05)]">
          <div class="mb-2 text-[11px] font-semibold text-neutral-500">响应头（Headers）</div>
          <div class="space-y-1 font-mono-code text-xs">
            <div
              v-for="(value, key) in record.response_headers"
              :key="key"
              class="flex gap-2 break-all"
            >
              <span class="shrink-0 font-medium text-neutral-900">{{ key }}:</span>
              <span class="text-neutral-700">{{ value }}</span>
            </div>
            <div v-if="!Object.keys(record.response_headers || {}).length" class="text-neutral-500">无响应头记录</div>
          </div>

          <div class="mt-4 mb-2 text-[11px] font-semibold text-neutral-500">响应体（Body）</div>
          <pre
            class="max-h-80 overflow-auto rounded-lg border border-neutral-200 bg-neutral-50 p-3 font-mono-code text-xs text-neutral-900"
          >{{ prettyJson(record.response_body) || '（空）' }}</pre>
        </div>
      </section>
    </div>
  </Drawer>
</template>
