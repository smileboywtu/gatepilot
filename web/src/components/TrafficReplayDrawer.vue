<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Droplets, Filter, ShieldAlert, ShieldCheck } from 'lucide-vue-next'
import Drawer from '@/components/ui/Drawer.vue'
import Badge from '@/components/ui/Badge.vue'
import Input from '@/components/ui/Input.vue'
import Table from '@/components/ui/Table.vue'
import Tabs from '@/components/ui/Tabs.vue'
import { formatTime, prettyJson } from '@/lib/utils'
import type { TrafficRecord } from '@/api/types'

const props = defineProps<{
  open: boolean
  records: TrafficRecord[]
  initialRecordId?: string
  initialFilter?: string
}>()

const emit = defineEmits<{
  close: []
}>()

const search = ref('')
const selectedId = ref<string>('')
const detailTab = ref<'headers' | 'body' | 'diff'>('headers')

watch(
  () => [props.open, props.initialRecordId, props.initialFilter, props.records.length],
  () => {
    if (!props.open) return
    if (props.initialFilter !== undefined) {
      search.value = props.initialFilter
    }
    if (props.initialRecordId) {
      selectedId.value = props.initialRecordId
    } else if (props.records.length > 0 && !props.records.some((r) => r.id === selectedId.value)) {
      selectedId.value = props.records[0].id
    }
  },
  { immediate: true },
)

const filteredRecords = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return props.records
  return props.records.filter(
    (r) =>
      r.id.toLowerCase().includes(q) ||
      r.step_id.toLowerCase().includes(q) ||
      r.url.toLowerCase().includes(q) ||
      String(r.status_code).includes(q),
  )
})

const activeRecord = computed(
  () => filteredRecords.value.find((r) => r.id === selectedId.value) ?? filteredRecords.value[0] ?? null,
)

function statusBadgeVariant(code: number) {
  if (code >= 200 && code < 300) return 'coral'
  if (code === 403 || code === 429) return 'emerald'
  if (code >= 400 && code < 500) return 'amber'
  return 'slate'
}

function shortPath(url: string): string {
  try {
    return new URL(url).pathname
  } catch {
    return url
  }
}

function isSensitiveOrDyeHeader(key: string): 'dye' | 'redacted' | 'spoof' | 'normal' {
  const lower = key.toLowerCase()
  if (lower.includes('gatepilot-dye') || lower.includes('gatepilot-run')) return 'dye'
  if (lower.includes('sig') || lower.includes('auth') || lower.includes('cookie')) return 'redacted'
  if (lower === 'x-forwarded-for' || lower === 'x-device-id') return 'spoof'
  return 'normal'
}
</script>

<template>
  <Drawer
    :open="open"
    title="Traffic Evidence Replay Drawer"
    subtitle="Every probe request is dyed, redacted, and stored for deterministic replay and auditability."
    @close="emit('close')"
  >
    <div class="space-y-5">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="relative flex-1 min-w-[220px]">
          <Filter class="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-slate-500" />
          <Input
            v-model="search"
            placeholder="Filter by step (PB-01), URL path, evidence ID, or HTTP status..."
            class="pl-9 font-mono-code text-xs"
          />
        </div>
        <div class="flex items-center gap-2 text-xs text-slate-400">
          <Badge variant="cyan">
            <Droplets class="h-3 w-3" />
            {{ filteredRecords.length }} Dyed Record(s)
          </Badge>
        </div>
      </div>

      <Table>
        <thead class="border-b border-[#1E293B] bg-[#0F172A] text-[11px] uppercase tracking-wider text-slate-400">
          <tr>
            <th class="px-3.5 py-2.5">Evidence</th>
            <th class="px-3.5 py-2.5">Playbook</th>
            <th class="px-3.5 py-2.5">Endpoint</th>
            <th class="px-3.5 py-2.5">Status</th>
            <th class="px-3.5 py-2.5">Dye</th>
            <th class="px-3.5 py-2.5 text-right">Latency</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-[#1E293B]/70 bg-[#020617]/60 text-xs">
          <tr
            v-for="rec in filteredRecords"
            :key="rec.id"
            :class="[
              'cursor-pointer transition-colors',
              activeRecord?.id === rec.id ? 'bg-cyan-500/10' : 'hover:bg-[#0F172A]/80',
            ]"
            @click="selectedId = rec.id"
          >
            <td class="px-3.5 py-2.5 font-mono-code text-cyan-300">{{ rec.id }}</td>
            <td class="px-3.5 py-2.5">
              <Badge variant="slate" class="font-mono-code">{{ rec.step_id || 'PROBE' }}</Badge>
            </td>
            <td class="px-3.5 py-2.5 font-mono-code text-slate-200">
              <span class="mr-1.5 text-slate-500">{{ rec.method }}</span>
              <span>{{ shortPath(rec.url) }}</span>
            </td>
            <td class="px-3.5 py-2.5">
              <Badge :variant="statusBadgeVariant(rec.status_code)" class="font-mono-code">
                {{ rec.status_code }}
              </Badge>
            </td>
            <td class="px-3.5 py-2.5">
              <Badge :variant="rec.dyed ? 'cyan' : 'amber'">
                <Droplets class="h-3 w-3" />
                {{ rec.dyed ? 'DYED' : 'PLAIN' }}
              </Badge>
            </td>
            <td class="px-3.5 py-2.5 text-right font-mono-code text-slate-400">{{ rec.duration_ms }}ms</td>
          </tr>
          <tr v-if="filteredRecords.length === 0">
            <td colspan="6" class="px-4 py-8 text-center text-slate-500">
              No recorded traffic matches the current filter.
            </td>
          </tr>
        </tbody>
      </Table>

      <!-- Selected Record Inspector -->
      <div v-if="activeRecord" class="rounded-xl border border-[#1E293B] bg-[#0F172A]/90 p-4 space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
          <div class="flex flex-wrap items-center gap-2">
            <Badge variant="cyan" class="font-mono-code">{{ activeRecord.id }}</Badge>
            <span class="font-mono-code text-xs font-semibold text-slate-100">
              {{ activeRecord.method }} {{ activeRecord.url }}
            </span>
          </div>
          <div class="flex items-center gap-2 text-xs text-slate-400">
            <span>{{ formatTime(activeRecord.created_at) }}</span>
            <Badge :variant="statusBadgeVariant(activeRecord.status_code)" class="font-mono-code">
              HTTP {{ activeRecord.status_code }}
            </Badge>
          </div>
        </div>

        <div class="flex items-center justify-between gap-2">
          <Tabs
            :model-value="detailTab"
            :items="[
              { id: 'headers', label: 'Redacted Headers' },
              { id: 'body', label: 'Request / Response Body' },
              { id: 'diff', label: 'Defense Diff Preview' },
            ]"
            @update:model-value="(v) => (detailTab = v as 'headers' | 'body' | 'diff')"
          />
          <div class="flex items-center gap-1.5 text-xs">
            <ShieldCheck v-if="activeRecord.status_code === 403 || activeRecord.status_code === 429" class="h-4 w-4 text-emerald-400" />
            <ShieldAlert v-else class="h-4 w-4 text-red-400" />
            <span
              :class="
                activeRecord.status_code === 403 || activeRecord.status_code === 429
                  ? 'text-emerald-300'
                  : 'text-red-300'
              "
            >
              {{
                activeRecord.status_code === 403 || activeRecord.status_code === 429
                  ? 'Defense Held (Blocked)'
                  : 'Potential Bypass / Info Leak'
              }}
            </span>
          </div>
        </div>

        <!-- Headers View -->
        <div v-if="detailTab === 'headers'" class="grid gap-4 md:grid-cols-2">
          <div class="rounded-lg border border-[#1E293B] bg-[#020617] p-3">
            <div class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-slate-400">
              Request Headers (Redacted)
            </div>
            <div class="space-y-1.5 font-mono-code text-xs">
              <div
                v-for="(vals, key) in activeRecord.req_headers"
                :key="key"
                class="flex items-start justify-between gap-2 rounded px-1.5 py-0.5"
                :class="{
                  'bg-cyan-500/10 text-cyan-200': isSensitiveOrDyeHeader(String(key)) === 'dye',
                  'bg-amber-500/10 text-amber-200': isSensitiveOrDyeHeader(String(key)) === 'spoof',
                  'bg-slate-800/70 text-slate-400': isSensitiveOrDyeHeader(String(key)) === 'redacted',
                }"
              >
                <span class="shrink-0 text-slate-400">{{ key }}:</span>
                <span class="break-all text-right">{{ vals.join(', ') }}</span>
              </div>
            </div>
          </div>

          <div class="rounded-lg border border-[#1E293B] bg-[#020617] p-3">
            <div class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-slate-400">
              Response Headers
            </div>
            <div class="space-y-1.5 font-mono-code text-xs">
              <div
                v-for="(vals, key) in activeRecord.resp_headers"
                :key="key"
                class="flex items-start justify-between gap-2 px-1.5 py-0.5"
              >
                <span class="shrink-0 text-slate-400">{{ key }}:</span>
                <span class="break-all text-right text-slate-200">{{ vals.join(', ') }}</span>
              </div>
            </div>
          </div>
        </div>

        <!-- Body View -->
        <div v-else-if="detailTab === 'body'" class="grid gap-4 md:grid-cols-2">
          <div class="rounded-lg border border-[#1E293B] bg-[#020617] p-3">
            <div class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-slate-400">
              Request Body (Redacted)
            </div>
            <pre class="overflow-x-auto font-mono-code text-xs leading-relaxed text-cyan-200">{{ prettyJson(activeRecord.req_body) || '(empty)' }}</pre>
          </div>
          <div class="rounded-lg border border-[#1E293B] bg-[#020617] p-3">
            <div class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-slate-400">
              Response Body
            </div>
            <pre class="overflow-x-auto font-mono-code text-xs leading-relaxed text-emerald-200">{{ prettyJson(activeRecord.resp_body) || '(empty)' }}</pre>
          </div>
        </div>

        <!-- Diff Preview -->
        <div v-else class="rounded-lg border border-[#1E293B] bg-[#020617] p-3.5 font-mono-code text-xs space-y-1.5">
          <div class="text-slate-400"># Expected Strong Baseline vs Observed Probe Response</div>
          <div class="rounded bg-emerald-500/10 px-2 py-1 text-emerald-300">
            - Expected (Strong Gate): HTTP 403 / 429 {"error": "rate limit or attestation check failed"}
          </div>
          <div
            :class="[
              'rounded px-2 py-1',
              activeRecord.status_code === 403 || activeRecord.status_code === 429
                ? 'bg-emerald-500/10 text-emerald-300'
                : 'bg-red-500/12 text-red-300',
            ]"
          >
            + Observed ({{ activeRecord.step_id }}): HTTP {{ activeRecord.status_code }} {{ activeRecord.resp_body }}
          </div>
          <div class="rounded bg-cyan-500/10 px-2 py-1 text-cyan-300">
            ~ Traffic Dye Marker: {{ activeRecord.dyed ? 'X-GatePilot-Dye verified (shadow bonus isolated)' : 'Not dyed' }}
          </div>
        </div>
      </div>
    </div>
  </Drawer>
</template>
