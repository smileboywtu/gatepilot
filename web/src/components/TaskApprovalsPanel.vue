<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  Bot,
  Check,
  CheckCheck,
  ChevronDown,
  ChevronUp,
  Clock,
  ShieldAlert,
  ShieldCheck,
  UserCheck,
  X,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import PaginationBar from '@/components/ui/PaginationBar.vue'
import { decideApproval } from '@/api/client'
import { APPROVAL_STATUS_META, INTERCEPT_MODE_META } from '@/api/fallbackData'
import { formatTime } from '@/lib/utils'
import type { ApprovalDecision, ApprovalRecord, InterceptMode } from '@/api/types'

const props = defineProps<{
  approvals: ApprovalRecord[]
  interceptMode: InterceptMode
}>()

const emit = defineEmits<{
  refresh: []
  changeMode: [mode: InterceptMode]
  feedback: [message: string]
  error: [message: string]
}>()

const expandedIds = ref<Record<string, boolean>>({})
const decisionNotes = ref<Record<string, string>>({})
const decidingId = ref<string | null>(null)
const nowMs = ref(Date.now())
let countdownTimer: ReturnType<typeof setInterval> | null = null

const pendingApprovals = computed(() =>
  props.approvals
    .filter((a) => a.status === 'pending')
    .sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime()),
)

const historyApprovals = computed(() =>
  props.approvals
    .filter((a) => a.status !== 'pending')
    .sort(
      (a, b) =>
        new Date(b.decided_at || b.created_at).getTime() -
        new Date(a.decided_at || a.created_at).getTime(),
    ),
)

const historyPage = ref(1)
const historyPageSize = 20

const paginatedHistoryApprovals = computed(() => {
  const start = (historyPage.value - 1) * historyPageSize
  return historyApprovals.value.slice(start, start + historyPageSize)
})

watch(
  () => historyApprovals.value.length,
  (len) => {
    const maxPage = Math.max(1, Math.ceil(len / historyPageSize))
    if (historyPage.value > maxPage) {
      historyPage.value = maxPage
    }
  },
)

function getRemainingSeconds(expiresAt?: string): number | null {
  if (!expiresAt) return null
  const expMs = new Date(expiresAt).getTime()
  if (Number.isNaN(expMs)) return null
  return Math.max(0, Math.ceil((expMs - nowMs.value) / 1000))
}

function getCountdownProgress(rec: ApprovalRecord): number | null {
  if (!rec.expires_at || !rec.created_at) return null
  const startMs = new Date(rec.created_at).getTime()
  const expMs = new Date(rec.expires_at).getTime()
  if (Number.isNaN(startMs) || Number.isNaN(expMs) || expMs <= startMs) return null
  const pct = ((expMs - nowMs.value) / (expMs - startMs)) * 100
  return Math.max(0, Math.min(100, pct))
}

function formatCountdownClock(expiresAt?: string): string {
  const rem = getRemainingSeconds(expiresAt)
  if (rem === null) return ''
  if (rem <= 0) return '00:00'
  const mins = Math.floor(rem / 60)
  const secs = rem % 60
  return `${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`
}

function getCountdownUrgency(expiresAt?: string): 'critical' | 'warn' | 'normal' {
  const rem = getRemainingSeconds(expiresAt)
  if (rem === null) return 'normal'
  if (rem <= 30) return 'critical'
  if (rem <= 60) return 'warn'
  return 'normal'
}

function isEscalatedFromCustody(rec: ApprovalRecord): boolean {
  return rec.mode === 'custody'
}

function isTimeoutDecision(rec: ApprovalRecord): boolean {
  return rec.status === 'timeout_rejected' || rec.decision_by === 'timeout'
}

onMounted(() => {
  countdownTimer = setInterval(() => {
    if (pendingApprovals.value.length > 0) {
      nowMs.value = Date.now()
    }
  }, 1000)
})

onBeforeUnmount(() => {
  if (countdownTimer) {
    clearInterval(countdownTimer)
    countdownTimer = null
  }
})

function toggleExpand(id: string) {
  expandedIds.value = {
    ...expandedIds.value,
    [id]: !expandedIds.value[id],
  }
}

function formatArgs(args: ApprovalRecord['arguments']): string {
  if (!args) return '{}'
  if (typeof args === 'string') {
    try {
      return JSON.stringify(JSON.parse(args), null, 2)
    } catch {
      return args
    }
  }
  try {
    return JSON.stringify(args, null, 2)
  } catch {
    return String(args)
  }
}

function isCustodyDecision(rec: ApprovalRecord): boolean {
  return (
    rec.decision_by === 'custody_agent' ||
    rec.status === 'auto_approved' ||
    rec.status === 'auto_rejected'
  )
}

async function handleDecide(rec: ApprovalRecord, decision: ApprovalDecision) {
  decidingId.value = rec.id
  try {
    const note = (decisionNotes.value[rec.id] || '').trim() || undefined
    await decideApproval(rec.id, decision, note)
    const labelMap: Record<ApprovalDecision, string> = {
      approve: '单次放行',
      approve_similar: '放行同类规则',
      reject: '拒绝执行',
    }
    emit('feedback', `已对「${rec.tool_name}」执行：${labelMap[decision]}`)
    emit('refresh')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '提交审批决策失败')
  } finally {
    decidingId.value = null
  }
}
</script>

<template>
  <div class="space-y-4">
    <!-- 顶部拦截模式状态条 -->
    <Card class="flex flex-wrap items-center justify-between gap-3 py-3.5">
      <div class="flex flex-wrap items-center gap-2.5">
        <ShieldAlert class="h-4 w-4 text-amber-600" />
        <span class="text-xs font-semibold text-neutral-950">当前高危动作拦截模式</span>
        <Badge :variant="INTERCEPT_MODE_META[interceptMode]?.badge ?? 'slate'">
          {{ INTERCEPT_MODE_META[interceptMode]?.label ?? interceptMode }}
        </Badge>
        <span class="text-xs text-neutral-500">
          {{ INTERCEPT_MODE_META[interceptMode]?.description }}
        </span>
      </div>
      <div class="flex items-center gap-1.5">
        <button
          v-for="mode in (['off', 'manual', 'custody'] as InterceptMode[])"
          :key="mode"
          type="button"
          class="rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer"
          :class="
            interceptMode === mode
              ? 'border-neutral-950 bg-neutral-950 text-white'
              : 'border-neutral-300 bg-white text-neutral-700 hover:bg-neutral-100 hover:text-neutral-950'
          "
          @click="emit('changeMode', mode)"
        >
          {{ INTERCEPT_MODE_META[mode].shortLabel }}
        </button>
      </div>
    </Card>

    <!-- 待审批队列 -->
    <Card class="space-y-3.5">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
        <div class="flex items-center gap-2">
          <span
            class="h-2 w-2 rounded-full"
            :class="pendingApprovals.length ? 'bg-red-600 animate-pulse' : 'bg-emerald-600'"
          />
          <h2 class="text-sm font-semibold text-neutral-950">待人工确认的高危调用</h2>
          <Badge :variant="pendingApprovals.length ? 'coral' : 'emerald'" class="font-mono-code text-[11px]">
            {{ pendingApprovals.length }} 项待审
          </Badge>
        </div>
        <span class="text-xs text-neutral-500">
          挂起中的 Worker 将在放行或拒绝后立即恢复执行
        </span>
      </div>

      <div v-if="!pendingApprovals.length" class="py-10 text-center">
        <ShieldCheck class="mx-auto mb-2.5 h-8 w-8 text-emerald-600" />
        <div class="text-sm font-medium text-neutral-800">当前无挂起待审批的高危工具调用</div>
        <p class="mt-1 text-xs text-neutral-500">
          切换为「人工审批」或「Agent托管」模式后，命中内置风险规则库或自定义规则的高危调用将实时推送至此。
        </p>
      </div>

      <div v-else class="space-y-3">
        <div
          v-for="item in pendingApprovals"
          :key="item.id"
          class="overflow-hidden rounded-xl border-2 shadow-xs transition-colors"
          :class="
            getCountdownUrgency(item.expires_at) === 'critical'
              ? 'border-red-500 bg-red-50/70'
              : 'border-amber-400 bg-amber-50/45'
          "
        >
          <!-- 顶部实时倒计时进度条 -->
          <div v-if="item.expires_at" class="h-1.5 w-full bg-neutral-200/80">
            <div
              class="h-full transition-all duration-1000 ease-linear"
              :class="
                getCountdownUrgency(item.expires_at) === 'critical'
                  ? 'bg-red-600'
                  : getCountdownUrgency(item.expires_at) === 'warn'
                    ? 'bg-orange-500'
                    : 'bg-amber-500'
              "
              :style="{ width: `${getCountdownProgress(item) ?? 100}%` }"
            />
          </div>

          <div class="space-y-3 p-4">
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div class="flex min-w-0 flex-wrap items-center gap-2">
                <span
                  v-if="isEscalatedFromCustody(item)"
                  class="inline-flex items-center gap-1.5 rounded-full border border-purple-300 bg-purple-100 px-2.5 py-0.5 text-xs font-semibold text-purple-900"
                >
                  <Bot class="h-3.5 w-3.5" />
                  <span>Agent 托管转人工</span>
                </span>
                <span
                  v-else
                  class="inline-flex items-center gap-1.5 rounded-full border border-red-300 bg-red-100 px-2.5 py-0.5 text-xs font-semibold text-red-800"
                >
                  <span class="h-2 w-2 animate-pulse rounded-full bg-red-600" />
                  <span>等待人工审批</span>
                </span>
                <span class="rounded-md border border-amber-300 bg-white px-2 py-0.5 font-mono-code text-xs font-semibold text-amber-950">
                  {{ item.tool_name }}
                </span>
                <Badge v-if="item.worker" variant="cyan" class="font-mono-code text-[11px]">
                  {{ item.worker }}
                </Badge>
                <Badge v-if="item.rule_key" variant="slate" class="font-mono-code text-[11px]">
                  规则：{{ item.rule_key }}
                </Badge>
              </div>

              <!-- 醒目大号数字倒计时模块 -->
              <div
                v-if="item.expires_at"
                class="flex shrink-0 items-center gap-2 rounded-xl border px-3 py-1.5"
                :class="
                  getCountdownUrgency(item.expires_at) === 'critical'
                    ? 'animate-pulse border-red-500 bg-red-600 text-white shadow-sm'
                    : getCountdownUrgency(item.expires_at) === 'warn'
                      ? 'border-orange-400 bg-orange-500 text-white'
                      : 'border-amber-400 bg-amber-100 text-amber-950'
                "
              >
                <Clock class="h-4 w-4 shrink-0" />
                <div class="flex items-baseline gap-1.5">
                  <span class="font-mono-code text-base font-bold leading-none tabular-nums">
                    {{ formatCountdownClock(item.expires_at) }}
                  </span>
                  <span class="text-[11px] font-medium opacity-90">
                    {{ (getRemainingSeconds(item.expires_at) ?? 1) <= 0 ? '即将超时自动拒绝' : '后超时自动拒绝' }}
                  </span>
                </div>
              </div>
              <span v-else class="font-mono-code text-xs text-neutral-500">
                <Clock class="mr-1 inline h-3 w-3" />
                {{ formatTime(item.created_at) }}
              </span>
            </div>

            <div class="rounded-lg border border-red-200/90 bg-white px-3 py-2 text-xs text-neutral-800">
              <span class="font-semibold text-red-700">风险触发原因：</span>
              <span>{{ item.risk_reason }}</span>
            </div>

            <div
              v-if="isEscalatedFromCustody(item) && item.decision_note"
              class="flex items-start gap-2 rounded-lg border border-purple-200 bg-purple-50/70 px-3 py-2 text-xs text-purple-950"
            >
              <Bot class="mt-0.5 h-3.5 w-3.5 shrink-0 text-purple-700" />
              <div>
                <span class="font-semibold">托管 Agent 转人工说明：</span>
                <span>{{ item.decision_note }}</span>
              </div>
            </div>

          <!-- 可展开 JSON 参数 -->
          <div>
            <button
              type="button"
              class="inline-flex items-center gap-1 text-xs font-medium text-neutral-700 hover:text-neutral-950 hover:underline cursor-pointer"
              @click="toggleExpand(item.id)"
            >
              <ChevronUp v-if="expandedIds[item.id]" class="h-3.5 w-3.5" />
              <ChevronDown v-else class="h-3.5 w-3.5" />
              <span>{{ expandedIds[item.id] ? '收起调用参数 JSON' : '展开查看调用参数 JSON' }}</span>
            </button>
            <pre
              v-if="expandedIds[item.id]"
              class="mt-2 max-h-60 overflow-auto rounded-lg border border-neutral-200 bg-neutral-50 p-3 font-mono-code text-xs leading-relaxed text-neutral-900"
            >{{ formatArgs(item.arguments) }}</pre>
          </div>

          <!-- 备注 + 3 个清晰审批按钮 -->
          <div class="flex flex-col gap-2 border-t border-red-200 pt-3 sm:flex-row sm:items-center sm:justify-between">
            <Input
              :model-value="decisionNotes[item.id] || ''"
              placeholder="可选：填写审批备注（如：已确认目标为测试环境）"
              class="sm:max-w-sm"
              @update:model-value="(v) => (decisionNotes = { ...decisionNotes, [item.id]: v })"
            />
            <div class="flex flex-wrap items-center gap-2">
              <Button
                variant="emerald"
                size="sm"
                :disabled="decidingId === item.id"
                @click="handleDecide(item, 'approve')"
              >
                <Check class="h-3.5 w-3.5" />
                <span>单次放行</span>
              </Button>
              <Button
                variant="primary"
                size="sm"
                :disabled="decidingId === item.id"
                @click="handleDecide(item, 'approve_similar')"
              >
                <CheckCheck class="h-3.5 w-3.5" />
                <span>放行同类</span>
              </Button>
                <Button
                  variant="destructive"
                  size="sm"
                  :disabled="decidingId === item.id"
                  @click="handleDecide(item, 'reject')"
                >
                  <X class="h-3.5 w-3.5" />
                  <span>拒绝</span>
                </Button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Card>

    <!-- 审批与托管审计历史 -->
    <Card class="space-y-3.5">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
        <h3 class="text-sm font-semibold text-neutral-950">拦截与托管审计历史</h3>
        <Badge variant="slate" class="font-mono-code text-[11px]">共 {{ historyApprovals.length }} 条记录</Badge>
      </div>

      <div v-if="!historyApprovals.length" class="py-8 text-center text-xs text-neutral-500">
        暂无已决定的高危拦截审计记录。
      </div>

      <div v-else class="space-y-2.5">
        <div
          v-for="item in paginatedHistoryApprovals"
          :key="item.id"
          class="space-y-2 rounded-xl border border-neutral-200 bg-neutral-50/70 p-3.5"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <Badge :variant="APPROVAL_STATUS_META[item.status]?.badge ?? 'slate'" class="text-[11px]">
                {{ APPROVAL_STATUS_META[item.status]?.label ?? item.status }}
              </Badge>
              <Badge
                :variant="isTimeoutDecision(item) ? 'coral' : isCustodyDecision(item) ? 'default' : 'amber'"
                class="text-[11px]"
              >
                <Clock v-if="isTimeoutDecision(item)" class="h-3 w-3" />
                <Bot v-else-if="isCustodyDecision(item)" class="h-3 w-3" />
                <UserCheck v-else class="h-3 w-3" />
                <span>
                  {{
                    isTimeoutDecision(item)
                      ? '超时自动拒绝'
                      : isCustodyDecision(item)
                        ? 'Agent 高危托管'
                        : '人工审批'
                  }}
                </span>
              </Badge>
              <span class="rounded-md border border-neutral-300 bg-white px-2 py-0.5 font-mono-code text-xs font-medium text-neutral-900">
                {{ item.tool_name }}
              </span>
              <Badge v-if="item.worker" variant="outline" class="font-mono-code text-[11px]">
                {{ item.worker }}
              </Badge>
            </div>
            <span class="font-mono-code text-xs text-neutral-500">
              {{ formatTime(item.decided_at || item.created_at) }}
            </span>
          </div>

          <div class="text-xs text-neutral-700">
            <span class="text-neutral-500">触发原因：</span>{{ item.risk_reason }}
          </div>
          <div v-if="item.decision_note" class="rounded-lg border border-neutral-200 bg-white px-3 py-2 text-xs text-neutral-800">
            <span class="font-medium text-neutral-500">
              {{ isCustodyDecision(item) ? '托管研判理由：' : '审批备注：' }}
            </span>
            <span>{{ item.decision_note }}</span>
          </div>

          <div>
            <button
              type="button"
              class="inline-flex items-center gap-1 text-xs font-medium text-neutral-600 hover:text-neutral-950 cursor-pointer"
              @click="toggleExpand(item.id)"
            >
              <ChevronUp v-if="expandedIds[item.id]" class="h-3.5 w-3.5" />
              <ChevronDown v-else class="h-3.5 w-3.5" />
              <span>{{ expandedIds[item.id] ? '收起参数' : '查看调用参数' }}</span>
            </button>
            <pre
              v-if="expandedIds[item.id]"
              class="mt-1.5 max-h-48 overflow-auto rounded-lg border border-neutral-200 bg-white p-2.5 font-mono-code text-xs text-neutral-900"
            >{{ formatArgs(item.arguments) }}</pre>
          </div>
        </div>
        <PaginationBar
          v-if="historyApprovals.length > historyPageSize"
          v-model:page="historyPage"
          :page-size="historyPageSize"
          :total="historyApprovals.length"
          class="-mx-4 -mb-4 mt-2 rounded-b-xl"
        />
      </div>
    </Card>
  </div>
</template>
