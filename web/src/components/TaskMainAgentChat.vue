<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { Bot, Command, Send, Sparkles, User, Zap } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import { sendMainAgentChat } from '@/api/client'
import { formatTime } from '@/lib/utils'
import type { ChatMessage } from '@/api/types'

const props = defineProps<{
  taskId: string
  messages: ChatMessage[]
}>()

const emit = defineEmits<{
  updated: []
  feedback: [message: string]
  error: [message: string]
}>()

const inputText = ref('')
const sending = ref(false)
const scrollContainer = ref<HTMLElement | null>(null)

const quickCommands = [
  '新增目标：重点排查 H5 拉新注册页的发码频控与图形验证码绕过',
  '添加禁止约束：禁止访问 /pay、/order 及生产短信群发接口',
  '查看当前活跃 Worker 状态，若有卡住或低效探测请直接纠偏',
  '优先围绕邮箱注册 +alias 别名绕过与旧版接口短板发起串联突破',
]

function getActionBadgeVariant(action: string): 'emerald' | 'coral' | 'amber' | 'cyan' | 'purple' {
  if (action.includes('禁止') || action.includes('删除') || action.includes('终止') || action.includes('kill')) {
    return 'coral'
  }
  if (action.includes('新增') || action.includes('添加') || action.includes('创建') || action.includes('set_')) {
    return 'emerald'
  }
  if (action.includes('纠偏') || action.includes('steer') || action.includes('编辑')) {
    return 'amber'
  }
  if (action.includes('查询') || action.includes('list')) {
    return 'purple'
  }
  return 'cyan'
}

watch(
  () => props.messages.length,
  async () => {
    await nextTick()
    if (scrollContainer.value) {
      scrollContainer.value.scrollTop = scrollContainer.value.scrollHeight
    }
  },
)

async function handleSend() {
  const text = inputText.value.trim()
  if (!text || sending.value) return
  sending.value = true
  try {
    const reply = await sendMainAgentChat(props.taskId, text)
    inputText.value = ''
    const actionCount = reply.actions_taken?.length ?? 0
    emit(
      'feedback',
      actionCount > 0
        ? `MainAgent 已响应并实时执行了 ${actionCount} 项指挥动作`
        : 'MainAgent 已响应并同步至任务规划器',
    )
    emit('updated')
  } catch (err) {
    emit('error', err instanceof Error ? err.message : '向 MainAgent 发送指挥指令失败')
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <Card class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-[#1E293B] pb-3">
      <div class="flex items-center gap-2.5">
        <div class="flex h-8 w-8 items-center justify-center rounded-lg border border-amber-500/40 bg-amber-500/15 text-amber-300">
          <Command class="h-4 w-4" />
        </div>
        <div>
          <div class="flex items-center gap-2">
            <h2 class="text-sm font-semibold text-slate-100">主控指挥（MainAgent）</h2>
            <Badge variant="amber" class="text-[10px]">可执行工具闭环</Badge>
          </div>
          <p class="text-[11px] text-slate-400">
            通过自然语言下达战术指令，MainAgent 可直接新增/编辑/删除目标、添加红线约束、纠偏或终止在途 Worker（只读提问请使用顶栏「旁路提问」）
          </p>
        </div>
      </div>
    </div>

    <!-- 对话历史流 -->
    <div
      ref="scrollContainer"
      class="max-h-[420px] space-y-3 overflow-y-auto rounded-xl border border-[#1E293B] bg-[#020617]/85 p-4"
    >
      <div v-if="!messages.length" class="flex flex-col items-center justify-center py-12 text-center">
        <Sparkles class="mb-2.5 h-8 w-8 text-amber-400/70" />
        <div class="text-xs font-medium text-slate-200">MainAgent 主控指挥官已就绪</div>
        <p class="mt-1 max-w-lg text-[11px] leading-relaxed text-slate-500">
          你可以直接指挥它调整红队目标、追加允许/禁止红线约束、查看并纠偏运行中的 Worker，所有已执行动作将以结构化标签实时回显。
        </p>
      </div>

      <div
        v-for="msg in messages"
        :key="msg.id"
        class="flex flex-col gap-1.5"
        :class="msg.role === 'user' ? 'items-end' : 'items-start'"
      >
        <div
          class="max-w-[88%] rounded-2xl border px-3.5 py-2.5 text-xs leading-relaxed"
          :class="
            msg.role === 'user'
              ? 'border-cyan-500/40 bg-cyan-500/12 text-slate-100'
              : 'border-amber-500/30 bg-[#0F172A]/95 text-slate-200'
          "
        >
          <div class="mb-1.5 flex items-center justify-between gap-3">
            <span class="inline-flex items-center gap-1.5 text-[11px] font-semibold">
              <User v-if="msg.role === 'user'" class="h-3.5 w-3.5 text-cyan-400" />
              <Bot v-else class="h-3.5 w-3.5 text-amber-400" />
              <span :class="msg.role === 'user' ? 'text-cyan-300' : 'text-amber-300'">
                {{ msg.role === 'user' ? '指挥官（人工）' : 'MainAgent 主控指挥官' }}
              </span>
            </span>
            <span class="font-mono-code text-[10px] text-slate-500">{{ formatTime(msg.created_at) }}</span>
          </div>

          <div class="whitespace-pre-wrap">{{ msg.content }}</div>

          <!-- 已执行动作标签（actions_taken） -->
          <div
            v-if="msg.actions_taken?.length"
            class="mt-2.5 flex flex-wrap items-center gap-1.5 border-t border-[#1E293B] pt-2"
          >
            <span class="inline-flex items-center gap-1 text-[10px] font-medium text-slate-400">
              <Zap class="h-3 w-3 text-emerald-400" />
              <span>已执行动作：</span>
            </span>
            <Badge
              v-for="(action, idx) in msg.actions_taken"
              :key="`${msg.id}_act_${idx}`"
              :variant="getActionBadgeVariant(action)"
              class="text-[10px]"
            >
              {{ action }}
            </Badge>
          </div>
        </div>
      </div>
    </div>

    <!-- 快捷指挥指令 -->
    <div class="flex flex-wrap gap-1.5">
      <button
        v-for="cmd in quickCommands"
        :key="cmd"
        type="button"
        class="rounded-md border border-[#1E293B] bg-[#020617] px-2.5 py-1 text-[11px] text-slate-400 transition-colors hover:border-amber-500/40 hover:text-amber-300 cursor-pointer"
        @click="inputText = cmd"
      >
        + {{ cmd }}
      </button>
    </div>

    <!-- 指令输入框 -->
    <div class="flex flex-col gap-2.5 sm:flex-row">
      <textarea
        v-model="inputText"
        rows="2"
        placeholder="向 MainAgent 下达实时指挥指令（Ctrl+Enter 发送）：如新增目标、添加禁止约束、纠偏或终止指定 Worker..."
        class="flex-1 rounded-xl border border-[#1E293B] bg-[#020617] px-3.5 py-2.5 text-sm text-slate-100 placeholder:text-slate-500 focus:border-amber-500/70 focus:outline-none focus:ring-2 focus:ring-amber-500/20"
        @keydown.ctrl.enter="handleSend"
      />
      <Button
        variant="primary"
        class="sm:self-end"
        :disabled="sending || !inputText.trim()"
        @click="handleSend"
      >
        <Send class="h-4 w-4" />
        <span>{{ sending ? '指挥执行中...' : '下达指挥' }}</span>
      </Button>
    </div>
  </Card>
</template>
