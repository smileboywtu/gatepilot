<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { Bot, Command, Loader2, MessageCircleQuestion, Send, Sparkles, User, Zap } from 'lucide-vue-next'
import Card from '@/components/ui/Card.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import MarkdownContent from '@/components/ui/MarkdownContent.vue'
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
  openSideQuestion: []
}>()

const inputText = ref('')
const sending = ref(false)
const pendingUserMessage = ref<ChatMessage | null>(null)
const scrollContainer = ref<HTMLElement | null>(null)

const displayMessages = computed<ChatMessage[]>(() => {
  if (!pendingUserMessage.value) return props.messages
  const pending = pendingUserMessage.value
  // 若服务端已同步返回该条用户消息，则去重不重复展示
  const alreadySynced = props.messages.some(
    (m) => m.role === 'user' && m.content.trim() === pending.content.trim() && m.created_at >= pending.created_at,
  )
  return alreadySynced ? props.messages : [...props.messages, pending]
})

const quickCommands: Array<{ label: string; prompt: string }> = [
  {
    label: '查看在途 Worker',
    prompt: '查看当前在途 Worker 状态，若有卡住或低效探测请直接纠偏',
  },
  {
    label: '列出未测注册入口',
    prompt: '列出当前已发现但尚未覆盖测试的注册入口与发码接口，并按薄弱度排序',
  },
  {
    label: '聚焦最薄弱入口',
    prompt: '聚焦当前最薄弱的注册入口，优先围绕邮箱别名绕过或旧版发码接口发起串联突破',
  },
  {
    label: '添加红线约束',
    prompt: '添加禁止约束：禁止访问 /pay、/order 及生产短信群发接口',
  },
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

async function scrollToBottom() {
  await nextTick()
  if (scrollContainer.value) {
    scrollContainer.value.scrollTop = scrollContainer.value.scrollHeight
  }
}

watch(
  () => [displayMessages.value.length, sending.value],
  () => {
    scrollToBottom()
  },
)

watch(
  () => props.messages.length,
  () => {
    if (!sending.value) {
      pendingUserMessage.value = null
    }
  },
)

function onInputKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    handleSend()
  }
}

async function handleSend() {
  const text = inputText.value.trim()
  if (!text || sending.value) return
  sending.value = true
  inputText.value = ''
  pendingUserMessage.value = {
    id: `pending_user_${Date.now()}`,
    role: 'user',
    content: text,
    created_at: new Date().toISOString(),
  }
  await scrollToBottom()

  try {
    const reply = await sendMainAgentChat(props.taskId, text)
    const actionCount = reply.actions_taken?.length ?? 0
    emit(
      'feedback',
      actionCount > 0
        ? `MainAgent 已响应并实时执行了 ${actionCount} 项指挥动作`
        : 'MainAgent 已响应并同步至任务规划器',
    )
    emit('updated')
    pendingUserMessage.value = null
  } catch (err) {
    pendingUserMessage.value = null
    inputText.value = text
    emit('error', err instanceof Error ? err.message : '向 MainAgent 发送指挥指令失败')
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <Card class="flex flex-col space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 pb-3">
      <div class="flex min-w-0 items-center gap-2.5">
        <div class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-100 text-neutral-900">
          <Command class="h-4 w-4" />
        </div>
        <div class="min-w-0">
          <div class="flex flex-wrap items-center gap-2">
            <h2 class="text-sm font-semibold text-neutral-950">主控指挥</h2>
            <Badge variant="default" class="text-[11px]">MainAgent 工具闭环</Badge>
          </div>
          <p class="mt-0.5 truncate text-xs text-neutral-500">
            实时下达战术指令、增删目标约束或纠偏在途 Worker；只读态势咨询请点右侧「旁路提问」
          </p>
        </div>
      </div>

      <Button
        variant="outline"
        size="sm"
        class="shrink-0"
        title="打开旁路提问抽屉（只读实时态势，不打断探索执行）"
        @click="emit('openSideQuestion')"
      >
        <MessageCircleQuestion class="h-3.5 w-3.5" />
        <span>旁路提问</span>
      </Button>
    </div>

    <!-- 对话历史流 -->
    <div
      ref="scrollContainer"
      class="min-h-[340px] max-h-[460px] space-y-3 overflow-y-auto rounded-xl border border-neutral-200 bg-neutral-50 p-4"
    >
      <div v-if="!displayMessages.length && !sending" class="flex flex-col items-center justify-center py-12 text-center">
        <Sparkles class="mb-2.5 h-8 w-8 text-neutral-400" />
        <div class="text-sm font-medium text-neutral-800">MainAgent 主控指挥官已就绪</div>
        <p class="mt-1 max-w-lg text-xs leading-relaxed text-neutral-500">
          你可以直接指挥它调整红队目标、追加允许/禁止红线约束、查看并纠偏运行中的 Worker，所有已执行动作将以结构化标签实时回显。
        </p>
      </div>

      <div
        v-for="msg in displayMessages"
        :key="msg.id"
        class="flex flex-col gap-1.5"
        :class="msg.role === 'user' ? 'items-end' : 'items-start'"
      >
        <div
          class="max-w-[88%] rounded-2xl border px-3.5 py-2.5 text-xs leading-relaxed"
          :class="
            msg.role === 'user'
              ? 'border-neutral-950 bg-neutral-950 text-white'
              : 'border-neutral-200 bg-white text-neutral-900 shadow-[0_1px_2px_rgba(9,9,11,0.04)]'
          "
        >
          <div class="mb-1.5 flex items-center justify-between gap-3">
            <span class="inline-flex items-center gap-1.5 text-xs font-semibold">
              <User v-if="msg.role === 'user'" class="h-3.5 w-3.5 text-neutral-300" />
              <Bot v-else class="h-3.5 w-3.5 text-neutral-700" />
              <span :class="msg.role === 'user' ? 'text-neutral-200' : 'text-neutral-950'">
                {{ msg.role === 'user' ? '指挥官（人工）' : 'MainAgent 主控指挥官' }}
              </span>
            </span>
            <span
              class="font-mono-code text-[11px]"
              :class="msg.role === 'user' ? 'text-neutral-400' : 'text-neutral-500'"
            >
              {{ formatTime(msg.created_at) }}
            </span>
          </div>

          <div v-if="msg.role === 'user'" class="whitespace-pre-wrap">{{ msg.content }}</div>
          <MarkdownContent v-else :content="msg.content" />

          <!-- 已执行动作标签（actions_taken） -->
          <div
            v-if="msg.actions_taken?.length"
            class="mt-2.5 flex flex-wrap items-center gap-1.5 border-t border-neutral-200 pt-2"
          >
            <span class="inline-flex items-center gap-1 text-[11px] font-medium text-neutral-500">
              <Zap class="h-3 w-3 text-emerald-600" />
              <span>已执行动作：</span>
            </span>
            <Badge
              v-for="(action, idx) in msg.actions_taken"
              :key="`${msg.id}_act_${idx}`"
              :variant="getActionBadgeVariant(action)"
              class="text-[11px]"
            >
              {{ action }}
            </Badge>
          </div>
        </div>
      </div>

      <!-- 等待 MainAgent 响应的实时思考气泡 -->
      <div v-if="sending" class="flex items-start">
        <div class="inline-flex items-center gap-2 rounded-2xl border border-neutral-200 bg-white px-4 py-3 text-xs text-neutral-700 shadow-[0_1px_2px_rgba(9,9,11,0.04)]">
          <Loader2 class="h-3.5 w-3.5 animate-spin text-neutral-700" />
          <span>MainAgent 正在分析指令并执行指挥工具...</span>
        </div>
      </div>
    </div>

    <!-- 快捷指挥指令 -->
    <div class="flex flex-wrap items-center gap-1.5">
      <span class="text-xs text-neutral-500">快捷指令：</span>
      <button
        v-for="cmd in quickCommands"
        :key="cmd.label"
        type="button"
        class="rounded-full border border-neutral-300 bg-white px-3 py-1 text-xs text-neutral-700 transition-colors hover:border-neutral-950 hover:bg-neutral-950 hover:text-white cursor-pointer"
        :title="cmd.prompt"
        @click="inputText = cmd.prompt"
      >
        {{ cmd.label }}
      </button>
    </div>

    <!-- 指令输入框 -->
    <div class="flex flex-col gap-2.5 sm:flex-row">
      <textarea
        v-model="inputText"
        rows="2"
        placeholder="向 MainAgent 下达实时指挥指令（Enter 发送，Shift+Enter 换行）：如新增目标、添加禁止约束、纠偏或终止指定 Worker..."
        class="flex-1 rounded-xl border border-neutral-300 bg-white px-3.5 py-2.5 text-sm text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
        @keydown="onInputKeydown"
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
