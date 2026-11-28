<script setup lang="ts">
import { ref } from 'vue'
import {
  CheckCircle2,
  Droplets,
  FlaskConical,
  Plus,
  RefreshCw,
  ShieldCheck,
  Upload,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import CreateProjectModal from '@/components/CreateProjectModal.vue'
import ImportTrafficModal from '@/components/ImportTrafficModal.vue'
import type { CreateProjectPayload, ImportPayload, LabInfo, Project } from '@/api/types'

defineProps<{
  projects: Project[]
  activeProjectId: string
  labInfo: LabInfo
  resettingLab: boolean
}>()

const emit = defineEmits<{
  selectProject: [projectId: string]
  createProject: [payload: CreateProjectPayload]
  importTraffic: [projectId: string, payload: ImportPayload]
  resetLab: []
  runDemo: []
}>()

const showCreateModal = ref(false)
const importTargetProject = ref<Project | null>(null)

function onCreate(payload: CreateProjectPayload) {
  emit('createProject', payload)
  showCreateModal.value = false
}

function onImport(payload: ImportPayload) {
  if (!importTargetProject.value) return
  emit('importTraffic', importTargetProject.value.id, payload)
  importTargetProject.value = null
}
</script>

<template>
  <div class="space-y-6">
    <!-- Header Actions -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 class="text-lg font-semibold text-slate-100">Projects &amp; Registration Entries</h2>
        <p class="text-xs text-slate-400">
          Manage authorized Guardrails scopes, Traffic Dyeing headers, and import HAR / cURL captures.
        </p>
      </div>
      <div class="flex items-center gap-2">
        <Button variant="primary" @click="showCreateModal = true">
          <Plus class="h-4 w-4" />
          New Project
        </Button>
      </div>
    </div>

    <!-- Project Cards -->
    <div class="grid gap-4 lg:grid-cols-2">
      <Card
        v-for="project in projects"
        :key="project.id"
        :class="
          project.id === activeProjectId
            ? 'transition-all border-cyan-500/50 ring-1 ring-cyan-500/20'
            : 'transition-all hover:border-slate-700'
        "
      >
        <div class="flex items-start justify-between gap-3">
          <div>
            <div class="flex flex-wrap items-center gap-2">
              <h3 class="text-sm font-semibold text-slate-100">{{ project.name }}</h3>
              <Badge v-if="project.id === activeProjectId" variant="cyan">Active</Badge>
              <Badge :variant="project.authorized ? 'emerald' : 'coral'">
                <ShieldCheck class="h-3 w-3" />
                {{ project.authorized ? 'Authorized' : 'Locked' }}
              </Badge>
            </div>
            <p class="mt-1 text-xs text-slate-400">{{ project.description || 'No description provided.' }}</p>
          </div>
          <Button
            v-if="project.id !== activeProjectId"
            size="sm"
            variant="outline"
            @click="emit('selectProject', project.id)"
          >
            Select
          </Button>
        </div>

        <div class="mt-4 grid gap-3 rounded-lg border border-[#1E293B] bg-[#020617]/75 p-3 text-xs sm:grid-cols-2">
          <div>
            <div class="text-[11px] uppercase tracking-wider text-slate-500">Allowed Hosts</div>
            <div class="mt-1 flex flex-wrap gap-1">
              <Badge v-for="h in project.allowed_hosts" :key="h" variant="slate" class="font-mono-code text-[11px]">
                {{ h }}
              </Badge>
            </div>
          </div>
          <div>
            <div class="text-[11px] uppercase tracking-wider text-slate-500">Allowed Paths</div>
            <div class="mt-1 flex flex-wrap gap-1">
              <Badge v-for="p in project.allowed_paths" :key="p" variant="slate" class="font-mono-code text-[11px]">
                {{ p }}
              </Badge>
            </div>
          </div>
          <div>
            <div class="text-[11px] uppercase tracking-wider text-slate-500">Guardrails Budget</div>
            <div class="mt-1 font-mono-code text-slate-200">
              {{ project.max_qps }} QPS · {{ project.max_requests }} req max
            </div>
          </div>
          <div>
            <div class="text-[11px] uppercase tracking-wider text-slate-500">Traffic Dyeing</div>
            <div class="mt-1 flex items-center gap-1.5 font-mono-code text-cyan-300">
              <Droplets class="h-3.5 w-3.5 shrink-0" />
              <span class="truncate">{{ project.dye_header }}: {{ project.dye_value }}</span>
            </div>
          </div>
        </div>

        <div class="mt-4 flex flex-wrap items-center justify-between gap-2">
          <span class="font-mono-code text-[11px] text-slate-500">
            ID: {{ project.id }} · Prefix: {{ project.credential_prefix }}
          </span>
          <div class="flex items-center gap-2">
            <Button size="sm" variant="cyan" @click="importTargetProject = project">
              <Upload class="h-3.5 w-3.5" />
              Import HAR / cURL
            </Button>
          </div>
        </div>
      </Card>
    </div>

    <!-- Built-in Target Lab Panel -->
    <Card>
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-[#1E293B] pb-4">
        <div class="flex items-center gap-2.5">
          <div class="flex h-9 w-9 items-center justify-center rounded-lg bg-emerald-500/12 text-emerald-400">
            <FlaskConical class="h-5 w-5" />
          </div>
          <div>
            <h3 class="text-sm font-semibold text-slate-100">{{ labInfo.name }}</h3>
            <p class="text-xs text-slate-400">
              Built-in multi-entry simulator for deterministic local red-team demos without touching production.
            </p>
          </div>
        </div>

        <div class="flex items-center gap-2">
          <Button size="sm" variant="outline" :disabled="resettingLab" @click="emit('resetLab')">
            <RefreshCw class="h-3.5 w-3.5" :class="{ 'animate-spin': resettingLab }" />
            Reset Lab Counters
          </Button>
          <Button size="sm" variant="emerald" @click="emit('runDemo')">
            <CheckCircle2 class="h-3.5 w-3.5" />
            Run Lab Assessment
          </Button>
        </div>
      </div>

      <div class="mt-4 grid gap-3 md:grid-cols-3">
        <div
          v-for="entry in labInfo.entries"
          :key="entry.id"
          class="rounded-xl border border-[#1E293B] bg-[#020617]/80 p-3.5"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="font-mono-code text-xs font-semibold text-slate-100">{{ entry.id }}</span>
            <Badge :variant="entry.profile.startsWith('strong') ? 'emerald' : 'coral'">
              {{ entry.profile.startsWith('strong') ? 'Strong Baseline' : 'Weak Link' }}
            </Badge>
          </div>
          <div class="mt-2 font-mono-code text-[11px] text-cyan-300 break-all">
            {{ entry.method }} {{ entry.path }}
          </div>
          <p class="mt-1.5 text-xs text-slate-400">{{ entry.profile }}</p>
        </div>
      </div>
    </Card>

    <CreateProjectModal
      :open="showCreateModal"
      @close="showCreateModal = false"
      @submit="onCreate"
    />

    <ImportTrafficModal
      :open="Boolean(importTargetProject)"
      :project-name="importTargetProject?.name ?? ''"
      @close="importTargetProject = null"
      @import="onImport"
    />
  </div>
</template>
