<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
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

function getRemainingSeconds(expiresAt?: string): number | null {
  if (!expiresAt) return null
  const expMs = new Date(expiresAt).getTime()
  if (Number.isNaN(expMs)) return null
  return Math.max(0, Math.ceil((expMs - nowMs.value) / 1000))
}

function formatCountdown(expiresAt?: string): string {
  const rem = getRemainingSeconds(expiresAt)
  if (rem === null) return ''
  if (rem <= 0) return '即将超时自动拒绝'
  if (rem < 60) return `剩余 ${rem}s`
  const mins = Math.floor(rem / 60)
  const secs = rem % 60
  return `剩余 ${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`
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
        <ShieldAlert class="h-4 w-4 text-amber-400" />
        <span class="text-xs font-semibold text-slate-100">当前高危动作拦截模式</span>
        <Badge :variant="INTERCEPT_MODE_META[interceptMode]?.badge ?? 'slate'">
          {{ INTERCEPT_MODE_META[interceptMode]?.label ?? interceptMode }}
        </Badge>
        <span class="text-[11px] text-slate-400">
          {{ INTERCEPT_MODE_META[interceptMode]?.description }}
        </span>
      </div>
      <div class="flex items-center gap-1.5">
        <button
          v-for="mode in (['off', 'manual', 'custody'] as InterceptMode[])"
          :key="mode"
          type="button"
          class="rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer"
          :class="
            interceptMode === mode
              ? mode === 'custody'
                ? 'border-purple-500/60 bg-purple-500/15 text-purple-200'
                : mode === 'manual'
                  ? 'border-amber-500/60 bg-amber-500/15 text-amber-200'
                  : 'border-cyan-500/60 bg-cyan-500/15 text-cyan-200'
              : 'border-[#1E293B] bg-[#020617] text-slate-400 hover:text-slate-200'
          "
          @click="emit('changeMode', mode)"
        >
          {{ INTERCEPT_MODE_META[mode].shortLabel }}
        </button>
      </div>
    </Card>

    <!-- 待审批队列 -->
    <Card class="space-y-3.5">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
        <div class="flex items-center gap-2">
          <span
            class="h-2 w-2 rounded-full"
            :class="pendingApprovals.length ? 'bg-red-400 animate-pulse' : 'bg-emerald-400'"
          />
          <h2 class="text-sm font-semibold text-slate-100">待人工确认的高危调用</h2>
          <Badge :variant="pendingApprovals.length ? 'coral' : 'emerald'" class="font-mono-code text-[10px]">
            {{ pendingApprovals.length }} 项待审
          </Badge>
        </div>
        <span class="text-[11px] text-slate-400">
          挂起中的 Worker 将在放行或拒绝后立即恢复执行
        </span>
      </div>

      <div v-if="!pendingApprovals.length" class="py-10 text-center">
        <ShieldCheck class="mx-auto mb-2.5 h-8 w-8 text-emerald-500/60" />
        <div class="text-xs font-medium text-slate-300">当前无挂起待审批的高危工具调用</div>
        <p class="mt-1 text-[11px] text-slate-500">
          切换为「人工审批」或「Agent托管」模式后，命中内置风险规则库或自定义规则的高危调用将实时推送至此。
        </p>
      </div>

      <div v-else class="space-y-3">
        <div
          v-for="item in pendingApprovals"
          :key="item.id"
          class="space-y-3 rounded-xl border border-red-500/45 bg-red-500/8 p-4"
        >
          <div class="flex flex-wrap items-start justify-between gap-2">
            <div class="flex flex-wrap items-center gap-2">
              <Badge variant="coral" class="animate-pulse text-[10px]">待人工审批</Badge>
              <Badge
                v-if="item.expires_at"
                :variant="(getRemainingSeconds(item.expires_at) ?? 999) <= 30 ? 'coral' : 'amber'"
                :class="
                  (getRemainingSeconds(item.expires_at) ?? 999) <= 30
                    ? 'font-mono-code text-[10px] animate-pulse'
                    : 'font-mono-code text-[10px]'
                "
              >
                <Clock class="h-3 w-3" />
                <span>{{ formatCountdown(item.expires_at) }}</span>
              </Badge>
              <span class="rounded border border-amber-500/40 bg-amber-500/15 px-2 py-0.5 font-mono-code text-xs font-semibold text-amber-200">
                {{ item.tool_name }}
              </span>
              <Badge v-if="item.worker" variant="cyan" class="font-mono-code text-[10px]">
                {{ item.worker }}
              </Badge>
              <Badge v-if="item.rule_key" variant="slate" class="font-mono-code text-[10px]">
                规则：{{ item.rule_key }}
              </Badge>
            </div>
            <span class="font-mono-code text-[11px] text-slate-400">
              <Clock class="mr-1 inline h-3 w-3" />
              {{ formatTime(item.created_at) }}
            </span>
          </div>

          <div class="rounded-lg border border-red-500/25 bg-[#020617]/80 px-3 py-2 text-xs text-red-200">
            <span class="font-semibold text-red-300">风险触发原因：</span>
            <span>{{ item.risk_reason }}</span>
          </div>

          <!-- 可展开 JSON 参数 -->
          <div>
            <button
              type="button"
              class="inline-flex items-center gap-1 text-[11px] font-medium text-cyan-300 hover:underline cursor-pointer"
              @click="toggleExpand(item.id)"
            >
              <ChevronUp v-if="expandedIds[item.id]" class="h-3.5 w-3.5" />
              <ChevronDown v-else class="h-3.5 w-3.5" />
              <span>{{ expandedIds[item.id] ? '收起调用参数 JSON' : '展开查看调用参数 JSON' }}</span>
            </button>
            <pre
              v-if="expandedIds[item.id]"
              class="mt-2 max-h-60 overflow-auto rounded-lg border border-[#1E293B] bg-[#020617] p-3 font-mono-code text-[11px] leading-relaxed text-slate-200"
            >{{ formatArgs(item.arguments) }}</pre>
          </div>

          <!-- 备注 + 3 个清晰审批按钮 -->
          <div class="flex flex-col gap-2 border-t border-red-500/20 pt-3 sm:flex-row sm:items-center sm:justify-between">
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
                variant="cyan"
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
    </Card>

    <!-- 审批与托管审计历史 -->
    <Card class="space-y-3.5">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
        <h3 class="text-sm font-semibold text-slate-100">拦截与托管审计历史</h3>
        <Badge variant="slate" class="font-mono-code text-[10px]">共 {{ historyApprovals.length }} 条记录</Badge>
      </div>

      <div v-if="!historyApprovals.length" class="py-8 text-center text-xs text-slate-500">
        暂无已决定的高危拦截审计记录。
      </div>

      <div v-else class="space-y-2.5">
        <div
          v-for="item in historyApprovals"
          :key="item.id"
          class="space-y-2 rounded-xl border border-[#1E293B] bg-[#020617]/80 p-3.5"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <Badge :variant="APPROVAL_STATUS_META[item.status]?.badge ?? 'slate'" class="text-[10px]">
                {{ APPROVAL_STATUS_META[item.status]?.label ?? item.status }}
              </Badge>
              <Badge
                :variant="isTimeoutDecision(item) ? 'coral' : isCustodyDecision(item) ? 'purple' : 'amber'"
                class="text-[10px]"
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
              <span class="rounded border border-[#334155] bg-[#0F172A] px-2 py-0.5 font-mono-code text-[11px] text-cyan-300">
                {{ item.tool_name }}
              </span>
              <Badge v-if="item.worker" variant="outline" class="font-mono-code text-[10px]">
                {{ item.worker }}
              </Badge>
            </div>
            <span class="font-mono-code text-[11px] text-slate-500">
              {{ formatTime(item.decided_at || item.created_at) }}
            </span>
          </div>

          <div class="text-xs text-slate-300">
            <span class="text-slate-500">触发原因：</span>{{ item.risk_reason }}
          </div>
          <div v-if="item.decision_note" class="rounded-lg border border-[#1E293B] bg-[#0F172A]/70 px-3 py-2 text-xs text-slate-200">
            <span class="font-medium text-slate-400">
              {{ isCustodyDecision(item) ? '托管研判理由：' : '审批备注：' }}
            </span>
            <span>{{ item.decision_note }}</span>
          </div>

          <div>
            <button
              type="button"
              class="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-cyan-300 cursor-pointer"
              @click="toggleExpand(item.id)"
            >
              <ChevronUp v-if="expandedIds[item.id]" class="h-3 w-3" />
              <ChevronDown v-else class="h-3 w-3" />
              <span>{{ expandedIds[item.id] ? '收起参数' : '查看调用参数' }}</span>
            </button>
            <pre
              v-if="expandedIds[item.id]"
              class="mt-1.5 max-h-48 overflow-auto rounded-lg border border-[#1E293B] bg-[#020617] p-2.5 font-mono-code text-[11px] text-slate-300"
            >{{ formatArgs(item.arguments) }}</pre>
          </div>
        </div>
      </div>
    </Card>
  </div>
</template>
