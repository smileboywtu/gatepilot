<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowUpRight, Download, FileJson, FileText, ShieldAlert, ShieldCheck } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Tabs from '@/components/ui/Tabs.vue'
import type { FindingSeverity, PlaybookStatus, RunReport } from '@/api/types'

const props = defineProps<{
  activeRun: RunReport
  exporting: boolean
}>()

const emit = defineEmits<{
  exportReport: [format: 'markdown' | 'json']
  openEvidence: [payload: { recordId?: string; filter?: string }]
}>()

const statusFilter = ref<'all' | 'bypassed' | 'weak' | 'blocked'>('all')

const filteredResults = computed(() => {
  if (statusFilter.value === 'all') return props.activeRun.results
  return props.activeRun.results.filter((r) => r.status === statusFilter.value)
})

function severityVariant(sev: FindingSeverity) {
  switch (sev) {
    case 'critical':
    case 'high':
      return 'coral' as const
    case 'medium':
      return 'amber' as const
    case 'low':
      return 'cyan' as const
    default:
      return 'slate' as const
  }
}

function statusVariant(st: PlaybookStatus) {
  switch (st) {
    case 'blocked':
      return 'emerald' as const
    case 'weak':
      return 'amber' as const
    case 'bypassed':
      return 'coral' as const
    default:
      return 'slate' as const
  }
}
</script>

<template>
  <div class="space-y-6">
    <!-- Top Bar -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 class="text-lg font-semibold text-slate-100">Assessment Findings &amp; Report Export</h2>
        <p class="text-xs text-slate-400">
          Evidence-backed vulnerabilities, remediation guidance, and one-click Markdown / JSON reports for
          <span class="font-mono-code text-cyan-300">{{ activeRun.run_id }}</span>.
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <Button variant="cyan" :disabled="exporting" @click="emit('exportReport', 'markdown')">
          <FileText class="h-4 w-4" />
          Download Markdown (.md)
        </Button>
        <Button variant="outline" :disabled="exporting" @click="emit('exportReport', 'json')">
          <FileJson class="h-4 w-4" />
          Download JSON (.json)
        </Button>
      </div>
    </div>

    <!-- Filter Bar -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <Tabs
        :model-value="statusFilter"
        :items="[
          { id: 'all', label: 'All Findings', badge: activeRun.results.length },
          { id: 'bypassed', label: 'Bypassed', badge: activeRun.results.filter((r) => r.status === 'bypassed').length },
          { id: 'weak', label: 'Weak', badge: activeRun.results.filter((r) => r.status === 'weak').length },
          { id: 'blocked', label: 'Blocked', badge: activeRun.results.filter((r) => r.status === 'blocked').length },
        ]"
        @update:model-value="(v) => (statusFilter = v as 'all' | 'bypassed' | 'weak' | 'blocked')"
      />

      <div class="flex items-center gap-2 text-xs text-slate-400">
        <Download class="h-3.5 w-3.5 text-cyan-400" />
        <span>Every finding links directly to reproducible dyed HTTP evidence.</span>
      </div>
    </div>

    <!-- Findings List -->
    <div class="space-y-4">
      <Card v-for="(item, idx) in filteredResults" :key="`${item.playbook_id}-${item.entry_point_id}-${idx}`">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="flex items-start gap-3">
            <div
              :class="[
                'mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                item.status === 'blocked'
                  ? 'bg-emerald-500/12 text-emerald-400'
                  : item.status === 'weak'
                    ? 'bg-amber-500/12 text-amber-400'
                    : 'bg-red-500/12 text-red-400',
              ]"
            >
              <ShieldCheck v-if="item.status === 'blocked'" class="h-4 w-4" />
              <ShieldAlert v-else class="h-4 w-4" />
            </div>
            <div>
              <div class="flex flex-wrap items-center gap-2">
                <Badge variant="slate" class="font-mono-code">{{ item.playbook_id }}</Badge>
                <h3 class="text-sm font-semibold text-slate-100">{{ item.playbook_name }}</h3>
                <Badge variant="cyan" class="font-mono-code">{{ item.entry_point_id }}</Badge>
              </div>
              <p class="mt-1.5 text-xs leading-relaxed text-slate-300">{{ item.summary }}</p>
            </div>
          </div>

          <div class="flex items-center gap-2">
            <Badge :variant="statusVariant(item.status)" class="uppercase font-mono-code">
              {{ item.status }}
            </Badge>
            <Badge :variant="severityVariant(item.severity)" class="uppercase font-mono-code">
              {{ item.severity }}
            </Badge>
          </div>
        </div>

        <div class="mt-4 rounded-lg border border-[#1E293B] bg-[#020617]/80 p-3.5">
          <div class="text-[11px] font-semibold uppercase tracking-wider text-emerald-400">Remediation Advice</div>
          <p class="mt-1 text-xs leading-relaxed text-slate-300">{{ item.remediation }}</p>
        </div>

        <div class="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-slate-500">Evidence:</span>
            <button
              v-for="ev in item.evidence_ids"
              :key="ev"
              type="button"
              class="inline-flex items-center gap-1 rounded border border-cyan-500/30 bg-cyan-500/10 px-2 py-0.5 font-mono-code text-[11px] text-cyan-300 transition-colors hover:bg-cyan-500/20 cursor-pointer"
              @click="emit('openEvidence', { recordId: ev })"
            >
              {{ ev }}
              <ArrowUpRight class="h-3 w-3" />
            </button>
            <span v-if="!item.evidence_ids.length" class="text-slate-500">None</span>
          </div>

          <div v-if="item.metrics" class="flex flex-wrap items-center gap-2 font-mono-code text-[11px] text-slate-400">
            <span v-for="(val, key) in item.metrics" :key="key" class="rounded bg-[#020617] px-2 py-0.5">
              {{ key }}={{ val }}
            </span>
          </div>
        </div>
      </Card>
    </div>
  </div>
</template>
