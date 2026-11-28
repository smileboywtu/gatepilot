<script setup lang="ts">
import { computed } from 'vue'
import {
  Activity,
  AlertTriangle,
  ArrowUpRight,
  Droplets,
  Play,
  RotateCcw,
  ShieldAlert,
  ShieldCheck,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Table from '@/components/ui/Table.vue'
import DefenseScoreGauge from '@/components/DefenseScoreGauge.vue'
import WeakLinkHeatmap from '@/components/WeakLinkHeatmap.vue'
import { formatTime } from '@/lib/utils'
import type { MatrixCell, RunReport } from '@/api/types'

const props = defineProps<{
  activeRun: RunReport
  runs: RunReport[]
  running: boolean
}>()

const emit = defineEmits<{
  runDemo: []
  retest: [runId: string]
  selectRun: [runId: string]
  openEvidence: [payload: { recordId?: string; filter?: string }]
  navigate: [view: 'overview' | 'projects' | 'graph' | 'mail' | 'reports']
}>()

const stats = computed(() => {
  const results = props.activeRun.results ?? []
  const bypassed = results.filter((r) => r.status === 'bypassed').length
  const weak = results.filter((r) => r.status === 'weak').length
  const blocked = results.filter((r) => r.status === 'blocked').length
  const entries = new Set(props.activeRun.matrix.map((m) => m.entry_point_id)).size
  return { bypassed, weak, blocked, entries, total: results.length }
})

const scoreGrade = computed(() => {
  const s = props.activeRun.score
  if (s >= 85) return { label: 'Hardened', variant: 'emerald' as const }
  if (s >= 60) return { label: 'Moderate Risk', variant: 'amber' as const }
  return { label: 'Critical Weak-Link', variant: 'coral' as const }
})

function onHeatmapClick(cell: MatrixCell) {
  emit('openEvidence', {
    recordId: cell.evidence_id,
    filter: cell.evidence_id ? '' : cell.playbook_id,
  })
}
</script>

<template>
  <div class="space-y-6">
    <!-- Weakest-Link Alert Banner -->
    <div
      class="flex flex-col gap-4 rounded-xl border border-red-500/35 bg-gradient-to-r from-red-500/12 via-[#0F172A] to-[#0F172A] p-4 sm:flex-row sm:items-center sm:justify-between"
    >
      <div class="flex items-start gap-3">
        <div class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-red-500/15 text-red-400">
          <AlertTriangle class="h-5 w-5" />
        </div>
        <div>
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-xs font-semibold uppercase tracking-wider text-red-400">Weakest-Link Detected</span>
            <Badge variant="coral" class="font-mono-code">Score {{ activeRun.score }}/100</Badge>
          </div>
          <p class="mt-1 text-sm font-medium text-slate-100">
            {{ activeRun.weakest_link }}
          </p>
          <p class="mt-0.5 text-xs text-slate-400">
            {{ activeRun.summary }}
          </p>
        </div>
      </div>

      <div class="flex shrink-0 flex-wrap items-center gap-2">
        <Button size="sm" variant="destructive" @click="emit('openEvidence', { filter: 'PB-01' })">
          Inspect Evidence
          <ArrowUpRight class="h-3.5 w-3.5" />
        </Button>
        <Button size="sm" variant="cyan" :disabled="running" @click="emit('retest', activeRun.run_id)">
          <RotateCcw class="h-3.5 w-3.5" :class="{ 'animate-spin': running }" />
          One-Click Retest
        </Button>
      </div>
    </div>

    <!-- Top Row: Defense Score Gauge + KPI Cards -->
    <div class="grid gap-4 lg:grid-cols-12">
      <Card class="lg:col-span-4 flex flex-col justify-between">
        <div class="flex items-center justify-between">
          <div>
            <h3 class="text-sm font-semibold text-slate-100">Overall Defense Score</h3>
            <p class="text-xs text-slate-400">Weighted across PB-01 ~ PB-07</p>
          </div>
          <Badge :variant="scoreGrade.variant">{{ scoreGrade.label }}</Badge>
        </div>

        <DefenseScoreGauge :score="activeRun.score" />

        <div class="flex items-center justify-between border-t border-[#1E293B] pt-3 text-xs text-slate-400">
          <span class="font-mono-code">Run: {{ activeRun.run_id }}</span>
          <button
            type="button"
            class="text-cyan-400 hover:text-cyan-300 cursor-pointer"
            @click="emit('navigate', 'reports')"
          >
            Full Report →
          </button>
        </div>
      </Card>

      <div class="lg:col-span-8 grid gap-4 sm:grid-cols-2">
        <Card class="flex flex-col justify-between">
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium uppercase tracking-wider text-slate-400">Bypassed Playbooks</span>
            <ShieldAlert class="h-4 w-4 text-red-400" />
          </div>
          <div class="mt-3 flex items-baseline gap-2">
            <span class="font-mono-code text-3xl font-bold text-red-400">{{ stats.bypassed }}</span>
            <span class="text-xs text-slate-400">/ {{ stats.total }} checks ({{ stats.weak }} weak)</span>
          </div>
          <p class="mt-2 text-xs text-slate-400">
            Immediate promo-abuse exposure on H5 &amp; Email channels.
          </p>
        </Card>

        <Card class="flex flex-col justify-between">
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium uppercase tracking-wider text-slate-400">Defenses Held</span>
            <ShieldCheck class="h-4 w-4 text-emerald-400" />
          </div>
          <div class="mt-3 flex items-baseline gap-2">
            <span class="font-mono-code text-3xl font-bold text-emerald-400">{{ stats.blocked }}</span>
            <span class="text-xs text-slate-400">blocked with HTTP 403 / 429</span>
          </div>
          <p class="mt-2 text-xs text-slate-400">
            Main App v2 enforces real-IP, UUID device cap &amp; captcha.
          </p>
        </Card>

        <Card class="flex flex-col justify-between">
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium uppercase tracking-wider text-slate-400">Dyed Requests Used</span>
            <Droplets class="h-4 w-4 text-cyan-400" />
          </div>
          <div class="mt-3 flex items-baseline gap-2">
            <span class="font-mono-code text-3xl font-bold text-cyan-300">{{ activeRun.requests_used }}</span>
            <span class="text-xs text-slate-400">100% X-GatePilot-Dye tagged</span>
          </div>
          <p class="mt-2 text-xs text-slate-400">
            Shadow bonus isolated; zero production pollution.
          </p>
        </Card>

        <Card class="flex flex-col justify-between">
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium uppercase tracking-wider text-slate-400">Quick Assessment Actions</span>
            <Activity class="h-4 w-4 text-amber-400" />
          </div>
          <div class="mt-3 flex flex-wrap gap-2">
            <Button variant="primary" size="sm" :disabled="running" @click="emit('runDemo')">
              <Play class="h-3.5 w-3.5" />
              {{ running ? 'Running PB-01~07...' : 'Run Target Lab Demo' }}
            </Button>
            <Button variant="outline" size="sm" :disabled="running" @click="emit('retest', activeRun.run_id)">
              <RotateCcw class="h-3.5 w-3.5" />
              Retest
            </Button>
          </div>
          <p class="mt-2 text-xs text-slate-400">
            Covers {{ stats.entries }} registration entries across 7 OSS playbooks.
          </p>
        </Card>
      </div>
    </div>

    <!-- ECharts Entry x Method Weak-Link Heatmap -->
    <Card>
      <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 class="text-sm font-semibold text-slate-100">Entry × Playbook Weak-Link Heatmap</h3>
          <p class="text-xs text-slate-400">
            Compare defense parity across registration channels. Click any cell to replay its dyed traffic evidence.
          </p>
        </div>
        <div class="flex items-center gap-2">
          <Badge variant="emerald">80–100 Strong</Badge>
          <Badge variant="amber">40–79 Weak</Badge>
          <Badge variant="coral">0–39 Bypassed</Badge>
        </div>
      </div>

      <WeakLinkHeatmap :matrix="activeRun.matrix" @select-cell="onHeatmapClick" />
    </Card>

    <!-- Recent Assessment Runs -->
    <Card :padded="false">
      <div class="flex items-center justify-between border-b border-[#1E293B] px-5 py-3.5">
        <div>
          <h3 class="text-sm font-semibold text-slate-100">Recent Assessment Runs</h3>
          <p class="text-xs text-slate-400">Select a run to inspect its heatmap, findings, and traffic evidence.</p>
        </div>
        <Button size="sm" variant="ghost" @click="emit('navigate', 'graph')">
          View Exploration Graph →
        </Button>
      </div>

      <Table class="border-0 rounded-none">
        <thead class="border-b border-[#1E293B] bg-[#020617]/60 text-[11px] uppercase tracking-wider text-slate-400">
          <tr>
            <th class="px-5 py-2.5">Run ID</th>
            <th class="px-5 py-2.5">Score</th>
            <th class="px-5 py-2.5">Weakest Link</th>
            <th class="px-5 py-2.5">Requests</th>
            <th class="px-5 py-2.5">Time</th>
            <th class="px-5 py-2.5 text-right">Actions</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-[#1E293B]/60 text-xs">
          <tr
            v-for="run in runs"
            :key="run.run_id"
            :class="[
              'transition-colors cursor-pointer',
              run.run_id === activeRun.run_id ? 'bg-cyan-500/8' : 'hover:bg-[#1E293B]/35',
            ]"
            @click="emit('selectRun', run.run_id)"
          >
            <td class="px-5 py-3 font-mono-code text-cyan-300">{{ run.run_id }}</td>
            <td class="px-5 py-3">
              <Badge :variant="run.score >= 80 ? 'emerald' : run.score >= 50 ? 'amber' : 'coral'" class="font-mono-code">
                {{ run.score }} / 100
              </Badge>
            </td>
            <td class="px-5 py-3 max-w-md truncate text-slate-300">{{ run.weakest_link }}</td>
            <td class="px-5 py-3 font-mono-code text-slate-400">{{ run.requests_used }}</td>
            <td class="px-5 py-3 text-slate-400">{{ formatTime(run.created_at) }}</td>
            <td class="px-5 py-3 text-right">
              <Button size="sm" variant="outline" @click.stop="emit('retest', run.run_id)">
                <RotateCcw class="h-3 w-3" />
                Retest
              </Button>
            </td>
          </tr>
        </tbody>
      </Table>
    </Card>
  </div>
</template>
