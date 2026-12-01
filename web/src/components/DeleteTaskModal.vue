<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { AlertTriangle, Eye, Loader2, ShieldAlert, Trash2 } from 'lucide-vue-next'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Dialog from '@/components/ui/Dialog.vue'
import Input from '@/components/ui/Input.vue'
import {
  deleteTask,
  deleteTasksBatch,
  previewBatchTaskDelete,
  previewTaskDelete,
} from '@/api/client'
import type {
  BatchDeleteTaskResult,
  BatchTaskDeletePreview,
  DeleteTaskOptions,
  DeleteTaskResult,
  Task,
  TaskDeletePreview,
} from '@/api/types'

export interface TaskDeleteDonePayload {
  mode: 'single' | 'batch'
  deletedIds: string[]
  failedIds: string[]
  summaryText: string
  warnings: string[]
  singleResult?: DeleteTaskResult
  batchResult?: BatchDeleteTaskResult
}

const props = defineProps<{
  open: boolean
  tasks: Task[]
}>()

const emit = defineEmits<{
  close: []
  deleted: [payload: TaskDeleteDonePayload]
}>()

const isBatch = computed(() => props.tasks.length > 1)
const primaryTask = computed(() => props.tasks[0] ?? null)

const previewLoading = ref(false)
const previewError = ref('')
const singlePreview = ref<TaskDeletePreview | null>(null)
const batchPreview = ref<BatchTaskDeletePreview | null>(null)

const submitting = ref(false)
const submitError = ref('')
const confirmInput = ref('')

const options = reactive<DeleteTaskOptions>({
  delete_conversations: false,
  delete_traces: false,
  delete_traffic: false,
  delete_findings: false,
  delete_assets: false,
  prune_orphan_target: false,
  force: false,
})

function resetState() {
  options.delete_conversations = false
  options.delete_traces = false
  options.delete_traffic = false
  options.delete_findings = false
  options.delete_assets = false
  options.prune_orphan_target = false
  options.force = false
  confirmInput.value = ''
  submitError.value = ''
  previewError.value = ''
  singlePreview.value = null
  batchPreview.value = null
}

async function loadPreview() {
  if (!props.open || props.tasks.length === 0) return
  previewLoading.value = true
  previewError.value = ''
  try {
    if (isBatch.value) {
      batchPreview.value = await previewBatchTaskDelete(props.tasks.map((t) => t.id))
    } else if (primaryTask.value) {
      singlePreview.value = await previewTaskDelete(primaryTask.value.id)
    }
  } catch (err) {
    previewError.value = err instanceof Error ? err.message : '加载删除预检数据失败'
  } finally {
    previewLoading.value = false
  }
}

watch(
  () => [props.open, props.tasks.map((t) => t.id).join(',')] as const,
  ([isOpen]) => {
    if (isOpen) {
      resetState()
      void loadPreview()
    }
  },
  { immediate: true },
)

const summary = computed(() => {
  if (isBatch.value && batchPreview.value) {
    return batchPreview.value.summary
  }
  if (!isBatch.value && singlePreview.value) {
    const p = singlePreview.value
    return {
      total_tasks: 1,
      active_tasks: p.is_active ? 1 : 0,
      requires_force: p.requires_force,
      active_sessions: p.active_sessions,
      active_ws_observers: p.active_ws_observers,
      active_sse_subscribers: p.active_sse_subscribers,
      cached_keyframes: p.cached_keyframes,
      conversations_count: p.conversations_count,
      traces_count: p.traces_count,
      traffic_count: p.traffic_count,
      findings_count: p.findings_count,
      exclusive_assets_count: p.exclusive_assets_count,
      shared_assets_count: p.shared_assets_count,
      orphan_targets_count: p.orphan_targets_count,
    }
  }
  const activeFallback = props.tasks.filter(
    (t) => t.status === 'running' || t.status === 'paused' || t.status === 'wrapping_up',
  ).length
  return {
    total_tasks: props.tasks.length,
    active_tasks: activeFallback,
    requires_force: activeFallback > 0,
    active_sessions: 0,
    active_ws_observers: 0,
    active_sse_subscribers: 0,
    cached_keyframes: 0,
    conversations_count: 0,
    traces_count: 0,
    traffic_count: 0,
    findings_count: 0,
    exclusive_assets_count: 0,
    shared_assets_count: 0,
    orphan_targets_count: 0,
  }
})

const optionalKeys: Array<keyof Omit<DeleteTaskOptions, 'force'>> = [
  'delete_conversations',
  'delete_traces',
  'delete_traffic',
  'delete_findings',
  'delete_assets',
  'prune_orphan_target',
]

const selectedOptionalCount = computed(() => optionalKeys.filter((k) => options[k]).length)
const allOptionalSelected = computed(() => selectedOptionalCount.value === optionalKeys.length)
const someOptionalSelected = computed(
  () => selectedOptionalCount.value > 0 && selectedOptionalCount.value < optionalKeys.length,
)

function toggleAllOptional(checked: boolean) {
  for (const k of optionalKeys) {
    options[k] = checked
  }
}

const activeObserversTotal = computed(
  () => summary.value.active_ws_observers + summary.value.active_sse_subscribers,
)

const isHighRisk = computed(
  () =>
    options.delete_findings ||
    options.delete_assets ||
    options.prune_orphan_target ||
    (summary.value.requires_force && options.force) ||
    isBatch.value,
)

const expectedConfirmToken = computed(() => {
  if (!isHighRisk.value) return ''
  if (isBatch.value) {
    return (primaryTask.value?.id ?? 'DELETE').slice(-4)
  }
  return (primaryTask.value?.id ?? '').slice(-4)
})

const confirmMatched = computed(() => {
  if (!isHighRisk.value) return true
  return confirmInput.value.trim().toLowerCase() === expectedConfirmToken.value.toLowerCase()
})

const blockedByActiveStatus = computed(() => summary.value.requires_force && !options.force)

const canSubmit = computed(
  () =>
    !submitting.value &&
    !previewLoading.value &&
    props.tasks.length > 0 &&
    !blockedByActiveStatus.value &&
    confirmMatched.value,
)

const dialogTitle = computed(() =>
  isBatch.value
    ? `批量删除 ${props.tasks.length} 个评估任务`
    : `删除任务 ${primaryTask.value?.name || primaryTask.value?.id || ''}`,
)

function formatSingleSummary(res: DeleteTaskResult): string {
  if (res.already_deleted) {
    return `任务 ${res.deleted} 已处于删除状态（幂等返回）`
  }
  const c = res.counts
  const parts: string[] = [`已删除任务 ${res.deleted}`]
  if (c.conversations_deleted > 0) parts.push(`删对话 ${c.conversations_deleted}`)
  else if (c.conversations_detached > 0) parts.push(`保留对话 ${c.conversations_detached}`)
  if (c.traces_deleted > 0) parts.push(`删追踪 ${c.traces_deleted}`)
  if (c.traffic_deleted > 0) parts.push(`删流量 ${c.traffic_deleted}`)
  if (c.findings_deleted > 0) parts.push(`删漏洞 ${c.findings_deleted}`)
  else if (c.findings_detached > 0) parts.push(`保留漏洞 ${c.findings_detached}`)
  if (c.assets_deleted > 0) parts.push(`删独占资产 ${c.assets_deleted}`)
  if (c.assets_detached > 0) parts.push(`解绑资产 ${c.assets_detached}`)
  if (c.targets_pruned > 0) parts.push(`清理孤儿目标 ${c.targets_pruned}`)
  return parts.join(' · ')
}

function handleClose() {
  if (submitting.value) return
  emit('close')
}

async function handleConfirmDelete() {
  if (!canSubmit.value) return
  submitting.value = true
  submitError.value = ''
  const payload: DeleteTaskOptions = { ...options }

  try {
    if (isBatch.value) {
      const batchRes = await deleteTasksBatch(
        props.tasks.map((t) => t.id),
        payload,
      )
      const deletedIds = batchRes.items.filter((i) => i.ok).map((i) => i.task_id)
      const failedItems = batchRes.items.filter((i) => !i.ok)
      const failedIds = failedItems.map((i) => i.task_id)
      const warnings: string[] = []
      for (const it of batchRes.items) {
        if (it.result?.warnings?.length) {
          warnings.push(...it.result.warnings.map((w) => `[${it.task_id}] ${w}`))
        }
        if (!it.ok && it.error) {
          warnings.push(`[${it.task_id}] ${it.error}`)
        }
      }
      const summaryText = `批量删除完成：成功 ${batchRes.succeeded} 个，失败 ${batchRes.failed} 个`
      emit('deleted', {
        mode: 'batch',
        deletedIds,
        failedIds,
        summaryText,
        warnings,
        batchResult: batchRes,
      })
      emit('close')
    } else if (primaryTask.value) {
      const res = await deleteTask(primaryTask.value.id, payload)
      emit('deleted', {
        mode: 'single',
        deletedIds: [primaryTask.value.id],
        failedIds: [],
        summaryText: formatSingleSummary(res),
        warnings: res.warnings ?? [],
        singleResult: res,
      })
      emit('close')
    }
  } catch (err) {
    submitError.value = err instanceof Error ? err.message : '删除任务失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <Dialog
    :open="open"
    :title="dialogTitle"
    description="基础任务记录与探索链路将被永久硬删除，无回收站；以下可选数据默认保留，请按需勾选清理范围。"
    max-width-class="max-w-2xl"
    @close="handleClose"
  >
    <div class="space-y-4 text-xs">
      <!-- 任务预览摘要 -->
      <div class="rounded-xl border border-neutral-200 bg-neutral-50/80 px-3.5 py-2.5">
        <div v-if="!isBatch && primaryTask" class="flex items-center justify-between gap-2">
          <div class="min-w-0">
            <div class="truncate font-semibold text-neutral-950">{{ primaryTask.name }}</div>
            <div class="mt-0.5 truncate font-mono-code text-[11px] text-neutral-600">
              {{ primaryTask.id }} · {{ primaryTask.target_url }}
            </div>
          </div>
          <Badge :variant="summary.requires_force ? 'amber' : 'slate'">
            {{ primaryTask.status }}
          </Badge>
        </div>
        <div v-else class="space-y-1.5">
          <div class="font-semibold text-neutral-950">
            已选择 {{ props.tasks.length }} 个任务（其中活跃/暂停任务 {{ summary.active_tasks }} 个）
          </div>
          <div class="flex flex-wrap gap-1">
            <span
              v-for="t in props.tasks.slice(0, 12)"
              :key="t.id"
              class="rounded border border-neutral-200 bg-white px-1.5 py-0.5 font-mono-code text-[11px] text-neutral-700"
            >
              {{ t.id }}
            </span>
            <span v-if="props.tasks.length > 12" class="px-1 py-0.5 text-[11px] text-neutral-500">
              …等共 {{ props.tasks.length }} 个
            </span>
          </div>
        </div>
      </div>

      <!-- 预检加载态 / 失败提示 -->
      <div
        v-if="previewLoading"
        class="flex items-center gap-2 rounded-xl border border-neutral-200 bg-white px-4 py-3 text-neutral-600"
      >
        <Loader2 class="h-4 w-4 animate-spin text-neutral-500" />
        <span>正在统计关联对话、追踪、流量、漏洞与资产影响面…</span>
      </div>
      <div
        v-else-if="previewError"
        class="rounded-xl border border-amber-200 bg-amber-50 px-4 py-2.5 text-amber-800"
      >
        预检统计获取失败（仍可按勾选范围删除）：{{ previewError }}
      </div>

      <!-- 运行中任务默认拦截与强停确认 -->
      <div
        v-if="summary.requires_force"
        class="space-y-2 rounded-xl border border-red-200 bg-red-50/90 px-4 py-3 text-red-900"
      >
        <div class="flex items-start gap-2">
          <ShieldAlert class="mt-0.5 h-4 w-4 shrink-0 text-red-600" />
          <div class="space-y-1">
            <div class="font-semibold">
              检测到 {{ summary.active_tasks }} 个运行中/暂停任务，系统默认拦截删除
            </div>
            <p class="text-[11px] text-red-800">
              必须显式勾选下方强制停止项才会向后端传递 <code class="font-mono-code">force=true</code>，触发中止、10s 排空并关闭实时连接。
            </p>
          </div>
        </div>
        <label class="flex cursor-pointer items-center gap-2 rounded-lg border border-red-200 bg-white/80 px-3 py-2 font-medium text-red-900">
          <input
            v-model="options.force"
            type="checkbox"
            :disabled="submitting"
            class="h-3.5 w-3.5 accent-red-600"
          />
          <span>强制停止运行中/暂停任务并继续删除（不可恢复）</span>
        </label>
      </div>

      <!-- 活跃观察者与浏览器运行时提示 -->
      <div
        v-if="activeObserversTotal > 0 || summary.active_sessions > 0 || summary.cached_keyframes > 0"
        class="flex items-start gap-2 rounded-xl border border-amber-200 bg-amber-50/80 px-4 py-2.5 text-amber-900"
      >
        <Eye class="mt-0.5 h-4 w-4 shrink-0 text-amber-600" />
        <div class="text-[11px]">
          当前挂有运行时资源：浏览器会话 <strong>{{ summary.active_sessions }}</strong>、WS 观察者
          <strong>{{ summary.active_ws_observers }}</strong>、SSE 订阅
          <strong>{{ summary.active_sse_subscribers }}</strong>、内存关键帧
          <strong>{{ summary.cached_keyframes }}</strong>。删除时将随 L0 基础层自动强关并释放。
        </div>
      </div>

      <!-- L0 基础必删层 -->
      <div class="rounded-xl border border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] text-neutral-700">
        <div class="font-semibold text-neutral-900">L0 基础任务与运行态（必删）</div>
        <p class="mt-0.5">
          永久删除任务快照、探索图、活动日志、审批/广播索引，并回收浏览器会话、关键帧与 WS/SSE 连接。
          <strong class="text-emerald-700">全局 LLM Token 用量统计将完整保留用于成本对账。</strong>
        </p>
      </div>

      <!-- L1–L4 可选清理范围 -->
      <div class="space-y-2">
        <div class="flex items-center justify-between">
          <span class="font-semibold text-neutral-900">可选清理范围（默认全部不删）</span>
          <label class="inline-flex cursor-pointer items-center gap-1.5 text-xs font-medium text-neutral-700">
            <input
              type="checkbox"
              :checked="allOptionalSelected"
              :indeterminate="someOptionalSelected"
              :disabled="submitting"
              class="h-3.5 w-3.5 accent-neutral-900"
              @change="toggleAllOptional(($event.target as HTMLInputElement).checked)"
            />
            <span>全选所有可选层</span>
          </label>
        </div>

        <div class="divide-y divide-neutral-200 rounded-xl border border-neutral-200 bg-white">
          <!-- L1a 对话 -->
          <label class="flex cursor-pointer items-start gap-3 px-4 py-3 hover:bg-neutral-50/70">
            <input
              v-model="options.delete_conversations"
              type="checkbox"
              :disabled="submitting"
              class="mt-0.5 h-3.5 w-3.5 accent-neutral-900"
            />
            <div class="min-w-0 flex-1">
              <div class="flex items-center justify-between gap-2">
                <span class="font-semibold text-neutral-900">L1a · 删除主控对话记录</span>
                <span class="font-mono-code text-[11px] text-neutral-500">
                  {{ summary.conversations_count }} 条
                </span>
              </div>
              <p class="mt-0.5 text-[11px] text-neutral-600">
                不勾选时将自动解除任务关联并<strong>保留对话</strong>（归档至独立对话表，支持事后复盘）；勾选后永久删除。
              </p>
            </div>
          </label>

          <!-- L1b 执行追踪 -->
          <label class="flex cursor-pointer items-start gap-3 px-4 py-3 hover:bg-neutral-50/70">
            <input
              v-model="options.delete_traces"
              type="checkbox"
              :disabled="submitting"
              class="mt-0.5 h-3.5 w-3.5 accent-neutral-900"
            />
            <div class="min-w-0 flex-1">
              <div class="flex items-center justify-between gap-2">
                <span class="font-semibold text-neutral-900">L1b · 删除 Agent 与 Worker 执行追踪</span>
                <span class="font-mono-code text-[11px] text-neutral-500">
                  {{ summary.traces_count }} 条
                </span>
              </div>
              <p class="mt-0.5 text-[11px] text-neutral-600">
                清理 PG <code class="font-mono-code">worker_traces</code> 与 <code class="font-mono-code">agent_traces</code> 详细步骤记录。
              </p>
            </div>
          </label>

          <!-- L2 流量与探针 -->
          <label class="flex cursor-pointer items-start gap-3 px-4 py-3 hover:bg-neutral-50/70">
            <input
              v-model="options.delete_traffic"
              type="checkbox"
              :disabled="submitting"
              class="mt-0.5 h-3.5 w-3.5 accent-neutral-900"
            />
            <div class="min-w-0 flex-1">
              <div class="flex items-center justify-between gap-2">
                <span class="font-semibold text-neutral-900">L2 · 删除录制流量与探针记录</span>
                <span class="font-mono-code text-[11px] text-neutral-500">
                  {{ summary.traffic_count }} 条
                </span>
              </div>
              <p class="mt-0.5 text-[11px] text-neutral-600">
                清理本次任务录制的 HTTP / CDP 流量与探针元数据（<code class="font-mono-code">traffic_records</code>）。
              </p>
            </div>
          </label>

          <!-- L3 漏洞发现 -->
          <label class="flex cursor-pointer items-start gap-3 px-4 py-3 hover:bg-red-50/40">
            <input
              v-model="options.delete_findings"
              type="checkbox"
              :disabled="submitting"
              class="mt-0.5 h-3.5 w-3.5 accent-red-600"
            />
            <div class="min-w-0 flex-1">
              <div class="flex items-center justify-between gap-2">
                <span class="font-semibold text-red-700">L3 · 永久删除关联漏洞与复测历史</span>
                <span class="font-mono-code text-[11px] font-semibold text-red-700">
                  {{ summary.findings_count }} 条
                </span>
              </div>
              <p class="mt-0.5 text-[11px] text-neutral-600">
                不勾选时将保留在目标工作区（仅解绑 <code class="font-mono-code">run_id</code>）；<span class="font-medium text-red-700">勾选后将从目标工作区同步永久移除，不可恢复。</span>
              </p>
            </div>
          </label>

          <!-- L4a 独占资产 -->
          <label class="flex cursor-pointer items-start gap-3 px-4 py-3 hover:bg-red-50/40">
            <input
              v-model="options.delete_assets"
              type="checkbox"
              :disabled="submitting"
              class="mt-0.5 h-3.5 w-3.5 accent-red-600"
            />
            <div class="min-w-0 flex-1">
              <div class="flex items-center justify-between gap-2">
                <span class="font-semibold text-red-700">L4a · 删除任务独占资产节点</span>
                <span class="font-mono-code text-[11px] text-neutral-600">
                  独占 <strong class="text-red-700">{{ summary.exclusive_assets_count }}</strong> · 共享
                  <strong>{{ summary.shared_assets_count }}</strong>
                </span>
              </div>
              <p class="mt-0.5 text-[11px] text-neutral-600">
                仅删除无其他任务引用的独占资产及关联边；被其他任务共享的
                <strong>{{ summary.shared_assets_count }}</strong> 个资产仅解除关联、绝不误删。
              </p>
            </div>
          </label>

          <!-- L4b 孤儿目标工作区 -->
          <label class="flex cursor-pointer items-start gap-3 px-4 py-3 hover:bg-red-50/40">
            <input
              v-model="options.prune_orphan_target"
              type="checkbox"
              :disabled="submitting"
              class="mt-0.5 h-3.5 w-3.5 accent-red-600"
            />
            <div class="min-w-0 flex-1">
              <div class="flex items-center justify-between gap-2">
                <span class="font-semibold text-neutral-900">L4b · 清理孤儿目标工作区</span>
                <span class="font-mono-code text-[11px] text-neutral-500">
                  候选 {{ summary.orphan_targets_count }} 个
                </span>
              </div>
              <p class="mt-0.5 text-[11px] text-neutral-600">
                仅当目标下已无其他任务、漏洞与残留资产时移除目标记录；否则仅自动重算最近任务指针。
              </p>
            </div>
          </label>
        </div>
      </div>

      <!-- 高危操作二次输入确认 -->
      <div
        v-if="isHighRisk"
        class="space-y-2 rounded-xl border border-red-200 bg-red-50/60 px-4 py-3"
      >
        <div class="flex items-center gap-1.5 font-semibold text-red-800">
          <AlertTriangle class="h-4 w-4 shrink-0 text-red-600" />
          <span>高危操作不可逆确认</span>
        </div>
        <p class="text-[11px] text-red-800">
          当前操作包含高危清理项或批量/强停删除。请输入任务 ID 后 4 位
          <code class="rounded bg-white px-1.5 py-0.5 font-mono-code font-bold text-red-700">{{ expectedConfirmToken }}</code>
          以解锁删除按钮：
        </p>
        <Input
          v-model="confirmInput"
          :disabled="submitting"
          :placeholder="`请输入 ${expectedConfirmToken}`"
          class="bg-white font-mono-code"
        />
      </div>

      <div
        v-if="submitError"
        class="rounded-xl border border-red-300 bg-red-50 px-4 py-2.5 text-red-700"
      >
        {{ submitError }}
      </div>
    </div>

    <template #footer>
      <Button variant="outline" size="sm" :disabled="submitting" @click="handleClose">
        取消
      </Button>
      <Button
        variant="destructive"
        size="sm"
        :disabled="!canSubmit"
        @click="handleConfirmDelete"
      >
        <Loader2 v-if="submitting" class="h-3.5 w-3.5 animate-spin" />
        <Trash2 v-else class="h-3.5 w-3.5" />
        <span>
          {{ submitting ? '正在删除…' : isBatch ? `确认删除 ${props.tasks.length} 个任务` : '确认永久删除' }}
        </span>
      </Button>
    </template>
  </Dialog>
</template>
