<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  Activity,
  Ban,
  Bot,
  Check,
  CheckCircle2,
  Edit3,
  Plus,
  ShieldCheck,
  Sparkles,
  Target,
  Trash2,
  X,
} from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import Select from '@/components/ui/Select.vue'
import Input from '@/components/ui/Input.vue'
import {
  createTaskConstraint,
  createTaskGoal,
  deleteTaskConstraint,
  deleteTaskGoal,
  updateTaskGoal,
} from '@/api/client'
import { DEFAULT_PRIMARY_OBJECTIVE } from '@/api/fallbackData'
import { formatTokens, formatTokensWithExact } from '@/lib/format'
import type {
  ConstraintItem,
  ConstraintType,
  GoalItem,
  Intent,
  LLMProfile,
  LLMUsageResponse,
  Task,
} from '@/api/types'

const props = defineProps<{
  taskId: string
  task?: Task | null
  primaryObjectiveFallback?: string
  goals: GoalItem[]
  constraints: ConstraintItem[]
  intents?: Intent[]
  llmProfiles?: LLMProfile[]
  llmUsage?: LLMUsageResponse | null
}>()

const emit = defineEmits<{
  refresh: []
  feedback: [message: string]
  error: [message: string]
}>()

function getConstraintText(item: ConstraintItem): string {
  return (item.rule || item.description || '').trim() || '（未填写具体约束规则）'
}

function getConstraintKind(item: ConstraintItem): 'deny' | 'allow' | 'system' {
  const t = (item.type || '').toLowerCase().trim()
  if (t === 'deny') return 'deny'
  if (t === 'allow') return 'allow'
  return 'system'
}

function getConstraintSourceLabel(item: ConstraintItem): string {
  const raw = (item.source || item.severity || '').toLowerCase().trim()
  if (!raw || raw === 'builtin' || raw === 'hard' || raw === 'safety') return '内置安全基线'
  if (raw === 'decomposer') return '目标拆解器'
  if (raw === 'runtime' || raw === 'planner') return 'Planner 动态补充'
  if (raw === 'human' || raw === 'manual' || raw === 'user') return '人工添加'
  return item.source || item.severity || ''
}

const profileMap = computed(() => {
  const m = new Map<string, LLMProfile>()
  for (const p of props.llmProfiles || []) {
    m.set(p.id, p)
  }
  return m
})

const taskChainProfiles = computed(() => {
  const ids = props.task?.llm_chain || []
  return ids.map((id) => ({
    id,
    profile: profileMap.value.get(id) || null,
  }))
})

const roleBindings = computed(() => {
  const t = props.task
  if (!t) return []
  const items: Array<{ role: string; profileId: string; profile: LLMProfile | null }> = []
  if (t.planner_profile_id) {
    items.push({ role: 'Planner', profileId: t.planner_profile_id, profile: profileMap.value.get(t.planner_profile_id) || null })
  }
  if (t.worker_profile_id) {
    items.push({ role: 'Worker', profileId: t.worker_profile_id, profile: profileMap.value.get(t.worker_profile_id) || null })
  }
  if (t.retester_profile_id) {
    items.push({ role: 'Retester', profileId: t.retester_profile_id, profile: profileMap.value.get(t.retester_profile_id) || null })
  }
  return items
})

const intentStatsByGoal = computed(() => {
  const stats = new Map<string, { total: number; running: number }>()
  for (const intent of props.intents || []) {
    const gid = (intent.goal_id || '').trim()
    if (!gid) continue
    const cur = stats.get(gid) || { total: 0, running: 0 }
    cur.total++
    if (intent.status === 'running') cur.running++
    stats.set(gid, cur)
  }
  return stats
})

function isPrimaryGoal(g: GoalItem): boolean {
  return Boolean(g.is_primary || g.metadata?.is_primary === true)
}

function getGoalTitle(g: GoalItem): string {
  return (g.title || '').trim()
}

function getGoalText(g: GoalItem): string {
  return (g.text || g.description || g.title || g.label || '').trim()
}

const isTaskTerminal = computed(() => {
  const s = (props.task?.status || '').toLowerCase()
  return s === 'completed' || s === 'stopped' || s === 'failed'
})

function isGoalProven(g: GoalItem): boolean {
  const s = (g.status || '').toLowerCase()
  return s === 'proven' || s === 'completed' || s === 'done'
}

function getGoalStatusMeta(g: GoalItem): { label: string; badge: 'emerald' | 'cyan' | 'slate' } {
  const s = (g.status || '').toLowerCase()
  if (isGoalProven(g)) return { label: '已证明', badge: 'emerald' }
  if (s === 'cancelled') return { label: '已取消', badge: 'slate' }
  if (isTaskTerminal.value) return { label: '未证成', badge: 'slate' }
  if ((props.task?.status || '').toLowerCase() === 'pending') return { label: '待执行', badge: 'slate' }
  return { label: '进行中', badge: 'cyan' }
}

const primaryGoal = computed<GoalItem | null>(
  () => props.goals.find((g) => isPrimaryGoal(g)) ?? null,
)

const primaryTextDisplay = computed(
  () =>
    (primaryGoal.value ? getGoalText(primaryGoal.value) : '') ||
    props.primaryObjectiveFallback ||
    DEFAULT_PRIMARY_OBJECTIVE,
)

const subGoals = computed<GoalItem[]>(() => props.goals.filter((g) => !isPrimaryGoal(g)))

const subGoalCompletion = computed(() => {
  const active = subGoals.value.filter((g) => (g.status || '').toLowerCase() !== 'cancelled')
  const total = active.length
  const proven = active.filter((g) => isGoalProven(g)).length
  const percent = total > 0 ? Math.round((proven / total) * 100) : 0
  return { proven, total, percent }
})

const provenSubGoalCount = computed(() => subGoals.value.filter((g) => isGoalProven(g)).length)

// 编辑顶层突破目标
const editingPrimary = ref(false)
const primaryDraft = ref('')
const savingPrimary = ref(false)

function startEditPrimary() {
  primaryDraft.value = primaryTextDisplay.value
  editingPrimary.value = true
}

async function savePrimaryGoal() {
  const text = primaryDraft.value.trim()
  if (!text) return
  savingPrimary.value = true
  try {
    if (primaryGoal.value) {
      await updateTaskGoal(props.taskId, primaryGoal.value.id, { text })
    } else {
      await createTaskGoal(props.taskId, { text, is_primary: true, category: 'primary' })
    }
    editingPrimary.value = false
    emit('feedback', '顶层突破目标已更新并通知 Planner 重新对齐规划')
    emit('refresh')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '更新顶层突破目标失败')
  } finally {
    savingPrimary.value = false
  }
}

// 新增子目标
const showAddGoal = ref(false)
const newGoalText = ref('')
const newGoalCategory = ref('自定义战术目标')
const addingGoal = ref(false)

async function handleCreateGoal() {
  const text = newGoalText.value.trim()
  if (!text) return
  addingGoal.value = true
  try {
    await createTaskGoal(props.taskId, {
      text,
      is_primary: false,
      category: newGoalCategory.value.trim() || undefined,
    })
    newGoalText.value = ''
    showAddGoal.value = false
    emit('feedback', '已新增战术子目标并唤醒 Planner')
    emit('refresh')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '新增子目标失败')
  } finally {
    addingGoal.value = false
  }
}

// 编辑子目标
const editingGoalId = ref<string | null>(null)
const editGoalText = ref('')
const editGoalStatus = ref('pending')
const busyGoalId = ref<string | null>(null)

function startEditGoal(goal: GoalItem) {
  editingGoalId.value = goal.id
  editGoalText.value = getGoalText(goal)
  editGoalStatus.value = isGoalProven(goal) ? 'proven' : 'pending'
}

async function saveEditGoal(goalId: string) {
  const text = editGoalText.value.trim()
  if (!text) return
  busyGoalId.value = goalId
  try {
    await updateTaskGoal(props.taskId, goalId, { text, status: editGoalStatus.value })
    editingGoalId.value = null
    emit('feedback', '子目标已更新并同步至 Planner')
    emit('refresh')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '更新子目标失败')
  } finally {
    busyGoalId.value = null
  }
}

async function toggleGoalProven(goal: GoalItem) {
  busyGoalId.value = goal.id
  try {
    const nextStatus = isGoalProven(goal) ? 'pending' : 'proven'
    await updateTaskGoal(props.taskId, goal.id, {
      text: getGoalText(goal),
      status: nextStatus,
    })
    emit('feedback', nextStatus === 'proven' ? '已标记子目标为「已证明」' : '已重新激活子目标为「进行中」')
    emit('refresh')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '切换子目标状态失败')
  } finally {
    busyGoalId.value = null
  }
}

async function handleDeleteGoal(goal: GoalItem) {
  busyGoalId.value = goal.id
  try {
    await deleteTaskGoal(props.taskId, goal.id)
    emit('feedback', '已删除子目标并通知 Planner')
    emit('refresh')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '删除子目标失败')
  } finally {
    busyGoalId.value = null
  }
}

// 新增 / 删除红线约束
const showAddConstraint = ref(false)
const newConstraintType = ref<ConstraintType>('deny')
const newConstraintDesc = ref('')
const addingConstraint = ref(false)
const deletingConstraintId = ref<string | null>(null)

async function handleCreateConstraint() {
  const description = newConstraintDesc.value.trim()
  if (!description) return
  addingConstraint.value = true
  try {
    await createTaskConstraint(props.taskId, {
      type: newConstraintType.value,
      description,
    })
    newConstraintDesc.value = ''
    showAddConstraint.value = false
    emit(
      'feedback',
      `已添加${newConstraintType.value === 'deny' ? '禁止' : '允许'}红线约束，将立即作用于规划与高危拦截规则`,
    )
    emit('refresh')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '新增约束失败')
  } finally {
    addingConstraint.value = false
  }
}

async function handleDeleteConstraint(item: ConstraintItem) {
  deletingConstraintId.value = item.id
  try {
    await deleteTaskConstraint(props.taskId, item.id)
    emit('feedback', '已移除该操作红线约束')
    emit('refresh')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '删除约束失败')
  } finally {
    deletingConstraintId.value = null
  }
}
</script>

<template>
  <div class="space-y-4">
    <!-- 顶部总览区：任务 LLM 配置情况 + Token 消耗统计 -->
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <!-- 左侧：任务 LLM 链路与角色模型 -->
      <Card class="space-y-3 lg:col-span-6">
        <div class="flex items-center justify-between gap-2 border-b border-neutral-200 pb-2.5">
          <div class="flex items-center gap-2">
            <Bot class="h-4 w-4 text-neutral-700" />
            <h3 class="text-sm font-semibold text-neutral-950">任务 LLM 模型配置</h3>
          </div>
          <Badge variant="slate" class="font-mono-code text-[11px]">
            {{ taskChainProfiles.length > 0 ? `已绑 ${taskChainProfiles.length} 个模型` : '沿用全局激活模型' }}
          </Badge>
        </div>

        <div v-if="taskChainProfiles.length" class="space-y-2">
          <div class="text-xs font-medium text-neutral-600">任务优先级与容灾链</div>
          <div class="flex flex-wrap gap-2">
            <div
              v-for="(item, idx) in taskChainProfiles"
              :key="item.id"
              class="flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs"
              :class="
                idx === 0
                  ? 'border-neutral-950 bg-neutral-950 text-white'
                  : 'border-neutral-200 bg-neutral-50 text-neutral-800'
              "
            >
              <span
                class="font-mono-code text-[11px]"
                :class="idx === 0 ? 'text-neutral-300' : 'text-neutral-500'"
              >
                #{{ idx + 1 }}
              </span>
              <span class="font-medium">{{ item.profile?.name || item.id }}</span>
              <span
                v-if="item.profile?.model"
                class="font-mono-code text-[11px]"
                :class="idx === 0 ? 'text-neutral-300' : 'text-neutral-500'"
              >
                ({{ item.profile.model }})
              </span>
              <span
                v-if="item.profile"
                class="h-1.5 w-1.5 rounded-full"
                :class="item.profile.healthy === false ? 'bg-amber-500' : 'bg-emerald-500'"
                :title="item.profile.healthy === false ? '冷却中' : '健康'"
              />
            </div>
          </div>
        </div>
        <div v-else class="rounded-lg border border-dashed border-neutral-300 bg-neutral-50 px-3 py-2 text-xs text-neutral-500">
          未指定专属模型链，当前任务自动使用「LLM 配置」中的默认激活模型与全局容灾链。
        </div>

        <div v-if="roleBindings.length" class="space-y-1.5 border-t border-neutral-200 pt-2.5">
          <div class="text-xs font-medium text-neutral-600">角色专属模型覆写</div>
          <div class="flex flex-wrap gap-2">
            <Badge
              v-for="rb in roleBindings"
              :key="rb.role"
              variant="outline"
              class="font-mono-code text-[11px]"
            >
              {{ rb.role }} → {{ rb.profile?.name || rb.profileId }}
            </Badge>
          </div>
        </div>
      </Card>

      <!-- 右侧：本任务 Token 消耗与调用统计 -->
      <Card class="space-y-3 lg:col-span-6">
        <div class="flex items-center justify-between gap-2 border-b border-neutral-200 pb-2.5">
          <div class="flex items-center gap-2">
            <Activity class="h-4 w-4 text-neutral-700" />
            <h3 class="text-sm font-semibold text-neutral-950">本任务 LLM Token 消耗</h3>
          </div>
          <span class="font-mono-code text-xs text-neutral-600 tabular-nums">
            调用 {{ task?.llm_requests ?? 0 }} 次
            <span v-if="(task?.llm_failed_requests ?? 0) > 0" class="font-medium text-red-700">
              (失败 {{ task?.llm_failed_requests }})
            </span>
          </span>
        </div>

        <div class="grid grid-cols-3 gap-2.5">
          <div
            class="rounded-lg border border-neutral-200 bg-neutral-50 px-3 py-2.5"
            :title="`总 Token：${formatTokensWithExact(task?.llm_total_tokens ?? 0)}`"
          >
            <div class="text-xs text-neutral-500">总 Token</div>
            <div class="mt-0.5 font-mono-code text-base font-semibold text-neutral-950 tabular-nums">
              {{ formatTokens(task?.llm_total_tokens ?? 0) }}
            </div>
          </div>
          <div
            class="rounded-lg border border-neutral-200 bg-neutral-50 px-3 py-2.5"
            :title="`输入 Prompt：${formatTokensWithExact(task?.llm_prompt_tokens ?? 0)}`"
          >
            <div class="text-xs text-neutral-500">输入 Prompt</div>
            <div class="mt-0.5 font-mono-code text-base font-semibold text-neutral-800 tabular-nums">
              {{ formatTokens(task?.llm_prompt_tokens ?? 0) }}
            </div>
          </div>
          <div
            class="rounded-lg border border-neutral-200 bg-neutral-50 px-3 py-2.5"
            :title="`输出 Completion：${formatTokensWithExact(task?.llm_completion_tokens ?? 0)}`"
          >
            <div class="text-xs text-neutral-500">输出 Completion</div>
            <div class="mt-0.5 font-mono-code text-base font-semibold text-neutral-800 tabular-nums">
              {{ formatTokens(task?.llm_completion_tokens ?? 0) }}
            </div>
          </div>
        </div>

        <div v-if="llmUsage?.by_model?.length" class="space-y-1.5 border-t border-neutral-200 pt-2.5">
          <div class="text-xs font-medium text-neutral-500">全局模型池累计分布</div>
          <div
            v-for="row in llmUsage.by_model.slice(0, 4)"
            :key="`${row.profile_id}-${row.model}`"
            class="flex items-center justify-between gap-2 text-xs"
          >
            <span class="truncate text-neutral-800">
              {{ row.profile_name || row.profile_id }}
              <span class="font-mono-code text-[11px] text-neutral-500">({{ row.model }})</span>
            </span>
            <span
              class="shrink-0 font-mono-code text-neutral-600 tabular-nums"
              :title="`共 ${formatTokensWithExact(row.total_tokens)}（输入 ${formatTokensWithExact(row.prompt_tokens)} / 输出 ${formatTokensWithExact(row.completion_tokens)}）`"
            >
              {{ row.requests }} 次 · <strong class="text-neutral-950">{{ formatTokens(row.total_tokens) }}</strong>
            </span>
          </div>
        </div>
      </Card>
    </div>

    <!-- 顶部卡片：顶层突破目标（红队主目标） -->
    <Card class="border-neutral-300 bg-white space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
        <div class="flex flex-wrap items-center gap-2">
          <Target class="h-4 w-4 text-neutral-900" />
          <h2 class="text-sm font-semibold text-neutral-950">顶层突破目标（红队主目标）</h2>
          <Badge
            :variant="primaryGoal && isGoalProven(primaryGoal) ? 'emerald' : 'cyan'"
            class="text-[11px]"
          >
            {{ primaryGoal && isGoalProven(primaryGoal) ? '已证明突破' : '持续攻坚中' }}
          </Badge>
          <Badge variant="slate" class="font-mono-code text-[11px]">
            子目标已证明 {{ provenSubGoalCount }} / {{ subGoals.length }}
          </Badge>
        </div>

        <Button
          v-if="!editingPrimary"
          variant="outline"
          size="sm"
          @click="startEditPrimary"
        >
          <Edit3 class="h-3.5 w-3.5" />
          <span>编辑主目标</span>
        </Button>
      </div>

      <div v-if="editingPrimary" class="space-y-2.5">
        <textarea
          v-model="primaryDraft"
          rows="2"
          placeholder="输入红队顶层突破目标..."
          class="w-full rounded-xl border border-neutral-300 bg-neutral-50 px-3.5 py-2.5 text-sm leading-relaxed text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:bg-white focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
        />
        <div class="flex items-center justify-end gap-2">
          <Button variant="ghost" size="sm" @click="editingPrimary = false">
            <X class="h-3.5 w-3.5" />
            <span>取消</span>
          </Button>
          <Button
            variant="primary"
            size="sm"
            :disabled="savingPrimary || !primaryDraft.trim()"
            @click="savePrimaryGoal"
          >
            <Check class="h-3.5 w-3.5" />
            <span>{{ savingPrimary ? '保存中...' : '保存并同步 Planner' }}</span>
          </Button>
        </div>
      </div>

      <p v-else class="text-sm leading-relaxed text-neutral-900">
        {{ primaryTextDisplay }}
      </p>
    </Card>

    <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
      <!-- 左侧：战术攻击面 / 子目标列表 -->
      <Card class="space-y-4 lg:col-span-7">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
          <div class="flex items-center gap-2">
            <Sparkles class="h-4 w-4 text-neutral-700" />
            <div>
              <div class="flex flex-wrap items-center gap-2.5">
                <h3 class="text-sm font-semibold text-neutral-950">战术子目标列表</h3>
                <div
                  v-if="subGoalCompletion.total > 0"
                  class="inline-flex items-center gap-2 rounded-lg border border-neutral-200 bg-neutral-50 px-2.5 py-0.5"
                >
                  <div class="h-1.5 w-16 overflow-hidden rounded-full bg-neutral-200">
                    <div
                      class="h-full rounded-full transition-all duration-300"
                      :class="
                        subGoalCompletion.percent >= 100
                          ? 'bg-emerald-600'
                          : subGoalCompletion.percent > 0
                            ? 'bg-neutral-900'
                            : 'bg-neutral-300'
                      "
                      :style="{ width: `${subGoalCompletion.percent}%` }"
                    />
                  </div>
                  <span
                    class="font-mono-code text-xs font-semibold tabular-nums"
                    :class="subGoalCompletion.percent >= 100 ? 'text-emerald-700' : 'text-neutral-950'"
                  >
                    {{ subGoalCompletion.percent }}%
                  </span>
                  <span class="font-mono-code text-xs text-neutral-500 tabular-nums">
                    {{ subGoalCompletion.proven }}/{{ subGoalCompletion.total }}
                  </span>
                </div>
              </div>
              <p class="mt-0.5 text-xs text-neutral-500">
                实时增删改战术子目标，Planner 将立即响应并调整 Worker 派发方向
              </p>
            </div>
          </div>
          <Button variant="primary" size="sm" @click="showAddGoal = !showAddGoal">
            <Plus class="h-3.5 w-3.5" />
            <span>新增目标</span>
          </Button>
        </div>

        <!-- 内联新增子目标表单 -->
        <div
          v-if="showAddGoal"
          class="space-y-2.5 rounded-xl border border-neutral-300 bg-neutral-50 p-3.5"
        >
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
            <div class="sm:col-span-2">
              <Input
                v-model="newGoalText"
                placeholder="输入新的战术突破子目标（如：验证 /api/v1/h5/register 短信发码无频控）"
                @keyup.enter="handleCreateGoal"
              />
            </div>
            <Input
              v-model="newGoalCategory"
              placeholder="分类标签（可选）"
            />
          </div>
          <div class="flex items-center justify-end gap-2">
            <Button variant="ghost" size="sm" @click="showAddGoal = false">取消</Button>
            <Button
              variant="primary"
              size="sm"
              :disabled="addingGoal || !newGoalText.trim()"
              @click="handleCreateGoal"
            >
              <Check class="h-3.5 w-3.5" />
              <span>{{ addingGoal ? '提交中...' : '确认新增' }}</span>
            </Button>
          </div>
        </div>

        <div v-if="!subGoals.length" class="py-10 text-center text-xs text-neutral-500">
          当前暂无战术子目标，可点击右上角「新增目标」动态注入探索方向。
        </div>

        <div v-else class="space-y-2.5">
          <div
            v-for="goal in subGoals"
            :key="goal.id"
            class="rounded-xl border border-neutral-200 bg-neutral-50/70 p-3.5 transition-colors hover:border-neutral-300 hover:bg-neutral-50"
          >
            <!-- 编辑态 -->
            <div v-if="editingGoalId === goal.id" class="space-y-2.5">
              <textarea
                v-model="editGoalText"
                rows="2"
                class="w-full rounded-lg border border-neutral-300 bg-white px-3 py-2 text-xs text-neutral-950 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
              />
              <div class="flex flex-wrap items-center justify-between gap-2">
                <Select
                  v-model="editGoalStatus"
                  size="sm"
                  class="w-28"
                  :options="[
                    { value: 'pending', label: '进行中' },
                    { value: 'proven', label: '已证明' },
                  ]"
                />
                <div class="flex items-center gap-1.5">
                  <Button variant="ghost" size="sm" @click="editingGoalId = null">取消</Button>
                  <Button
                    variant="primary"
                    size="sm"
                    :disabled="busyGoalId === goal.id || !editGoalText.trim()"
                    @click="saveEditGoal(goal.id)"
                  >
                    <Check class="h-3.5 w-3.5" />
                    <span>保存</span>
                  </Button>
                </div>
              </div>
            </div>

            <!-- 展示态 -->
            <div v-else class="flex items-start justify-between gap-3">
              <div class="min-w-0 flex-1 space-y-1.5">
                <div class="flex flex-wrap items-center gap-1.5">
                  <button
                    type="button"
                    class="cursor-pointer"
                    :title="isGoalProven(goal) ? '点击切回未证成/进行中' : '点击标记已证明'"
                    :disabled="busyGoalId === goal.id"
                    @click="toggleGoalProven(goal)"
                  >
                    <Badge :variant="getGoalStatusMeta(goal).badge" class="text-[11px]">
                      <CheckCircle2 v-if="isGoalProven(goal)" class="h-3 w-3" />
                      <span>{{ getGoalStatusMeta(goal).label }}</span>
                    </Badge>
                  </button>
                  <Badge v-if="goal.category" variant="slate" class="text-[11px]">
                    {{ goal.category }}
                  </Badge>
                  <Badge v-if="goal.source" variant="outline" class="text-[11px]">
                    {{ goal.source }}
                  </Badge>
                  <Badge
                    v-if="intentStatsByGoal.get(goal.id)?.running"
                    variant="cyan"
                    class="font-mono-code text-[11px]"
                  >
                    攻关中 {{ intentStatsByGoal.get(goal.id)?.running }}
                  </Badge>
                  <Badge
                    v-else-if="intentStatsByGoal.get(goal.id)?.total"
                    variant="slate"
                    class="font-mono-code text-[11px]"
                  >
                    已派发 {{ intentStatsByGoal.get(goal.id)?.total }} 意图
                  </Badge>
                </div>
                <div
                  v-if="getGoalTitle(goal) && getGoalTitle(goal) !== getGoalText(goal)"
                  class="text-xs font-semibold text-neutral-950"
                >
                  {{ getGoalTitle(goal) }}
                </div>
                <p
                  class="text-xs leading-relaxed"
                  :class="isGoalProven(goal) ? 'text-neutral-600' : 'text-neutral-900'"
                >
                  {{ getGoalText(goal) }}
                </p>
              </div>

              <div class="flex shrink-0 items-center gap-1">
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-7 w-7 p-0 text-neutral-500 hover:text-neutral-950"
                  title="编辑子目标"
                  :disabled="busyGoalId === goal.id"
                  @click="startEditGoal(goal)"
                >
                  <Edit3 class="h-3.5 w-3.5" />
                </Button>
                <Button
                  variant="ghost"
                  size="sm"
                  class="h-7 w-7 p-0 text-neutral-500 hover:bg-red-50 hover:text-red-700"
                  title="删除子目标"
                  :disabled="busyGoalId === goal.id"
                  @click="handleDeleteGoal(goal)"
                >
                  <Trash2 class="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
          </div>
        </div>
      </Card>

      <!-- 右侧：操作红线约束（allow / deny / 系统基线） -->
      <Card class="space-y-4 lg:col-span-5">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
          <div class="flex items-center gap-2">
            <ShieldCheck class="h-4 w-4 text-neutral-700" />
            <div>
              <h3 class="text-sm font-semibold text-neutral-950">操作红线约束（allow / deny）</h3>
              <p class="mt-0.5 text-xs text-neutral-500">
                实时注入 Planner 与 Worker 提示词并联动高危拦截；支持人工增删
              </p>
            </div>
          </div>
          <Button variant="outline" size="sm" @click="showAddConstraint = !showAddConstraint">
            <Plus class="h-3.5 w-3.5" />
            <span>新增约束</span>
          </Button>
        </div>

        <!-- 内联新增约束表单 -->
        <div
          v-if="showAddConstraint"
          class="space-y-2.5 rounded-xl border border-neutral-300 bg-neutral-50 p-3.5"
        >
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="flex-1 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors cursor-pointer"
              :class="
                newConstraintType === 'deny'
                  ? 'border-red-300 bg-red-50 text-red-700'
                  : 'border-neutral-300 bg-white text-neutral-600 hover:text-neutral-950'
              "
              @click="newConstraintType = 'deny'"
            >
              禁止（deny）
            </button>
            <button
              type="button"
              class="flex-1 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors cursor-pointer"
              :class="
                newConstraintType === 'allow'
                  ? 'border-emerald-300 bg-emerald-50 text-emerald-800'
                  : 'border-neutral-300 bg-white text-neutral-600 hover:text-neutral-950'
              "
              @click="newConstraintType = 'allow'"
            >
              允许（allow）
            </button>
          </div>
          <Input
            v-model="newConstraintDesc"
            :placeholder="
              newConstraintType === 'deny'
                ? '例如：禁止访问 /pay、/order 或触发生产短信轰炸'
                : '例如：仅限测试 H5 拉新注册页与邮箱验证码接口'
            "
            @keyup.enter="handleCreateConstraint"
          />
          <div class="flex items-center justify-end gap-2">
            <Button variant="ghost" size="sm" @click="showAddConstraint = false">取消</Button>
            <Button
              variant="primary"
              size="sm"
              :disabled="addingConstraint || !newConstraintDesc.trim()"
              @click="handleCreateConstraint"
            >
              <Check class="h-3.5 w-3.5" />
              <span>{{ addingConstraint ? '提交中...' : '添加约束' }}</span>
            </Button>
          </div>
        </div>

        <div v-if="!constraints.length" class="py-10 text-center text-xs text-neutral-500">
          暂无操作红线约束。可在新建任务的补充说明中写明「禁止/仅限」条款，或在此手动添加。
        </div>

        <div v-else class="space-y-2.5">
          <div
            v-for="item in constraints"
            :key="item.id"
            class="flex items-start justify-between gap-2.5 rounded-xl border p-3"
            :class="
              getConstraintKind(item) === 'deny'
                ? 'border-red-200 bg-red-50/50'
                : getConstraintKind(item) === 'allow'
                  ? 'border-emerald-200 bg-emerald-50/50'
                  : 'border-neutral-200 bg-neutral-50'
            "
          >
            <div class="min-w-0 flex-1 space-y-1.5">
              <div class="flex flex-wrap items-center gap-1.5">
                <Badge
                  :variant="
                    getConstraintKind(item) === 'deny'
                      ? 'coral'
                      : getConstraintKind(item) === 'allow'
                        ? 'emerald'
                        : 'default'
                  "
                  class="text-[11px]"
                >
                  <Ban v-if="getConstraintKind(item) === 'deny'" class="h-3 w-3" />
                  <ShieldCheck v-else class="h-3 w-3" />
                  <span>
                    {{
                      getConstraintKind(item) === 'deny'
                        ? '禁止红线 (deny)'
                        : getConstraintKind(item) === 'allow'
                          ? '允许范围 (allow)'
                          : '系统安全基线'
                    }}
                  </span>
                </Badge>
                <Badge v-if="getConstraintSourceLabel(item)" variant="slate" class="text-[11px]">
                  {{ getConstraintSourceLabel(item) }}
                </Badge>
              </div>
              <p class="text-xs leading-relaxed text-neutral-900">{{ getConstraintText(item) }}</p>
            </div>
            <Button
              variant="ghost"
              size="sm"
              class="h-7 w-7 shrink-0 p-0 text-neutral-500 hover:bg-red-50 hover:text-red-700"
              title="删除约束"
              :disabled="deletingConstraintId === item.id"
              @click="handleDeleteConstraint(item)"
            >
              <Trash2 class="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      </Card>
    </div>
  </div>
</template>
