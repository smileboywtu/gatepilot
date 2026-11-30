<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  Bot,
  Eye,
  Loader2,
  MessageCircleQuestion,
  RefreshCw,
  Sparkles,
  User,
} from 'lucide-vue-next'
import Drawer from '@/components/ui/Drawer.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
import ChatComposer, { type ChatAttachment } from '@/components/ui/ChatComposer.vue'
import MarkdownContent from '@/components/ui/MarkdownContent.vue'
import { askTaskQuestion, getTaskQA } from '@/api/client'
import { formatTime } from '@/lib/utils'
import type { TaskQAItem } from '@/api/types'

const props = defineProps<{
  open: boolean
  taskId: string
  taskName?: string
}>()

const emit = defineEmits<{
  close: []
}>()

const QUICK_QUESTIONS = [
  '现在测到哪一步了？',
  '目前发现了哪些高危短板？',
  '为什么这些入口会被绕过，怎么修最快？',
  '还剩多少预算，接下来会测什么？',
]

const loadingHistory = ref(false)
const asking = ref(false)
const errorMsg = ref('')
const infoMsg = ref('')
const questionInput = ref('')
const pendingQuestion = ref('')
const qaList = ref<TaskQAItem[]>([])
const scrollAnchorRef = ref<HTMLElement | null>(null)
const composerRef = ref<InstanceType<typeof ChatComposer> | null>(null)
let activeAbortController: AbortController | null = null

async function scrollToBottom() {
  await nextTick()
  scrollAnchorRef.value?.scrollIntoView({ behavior: 'smooth', block: 'end' })
}

async function loadHistory() {
  if (!props.taskId) return
  loadingHistory.value = true
  errorMsg.value = ''
  try {
    qaList.value = await getTaskQA(props.taskId)
    await scrollToBottom()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '加载旁路问答历史失败'
  } finally {
    loadingHistory.value = false
  }
}

function buildQuestionWithAttachments(text: string, attachments: ChatAttachment[]): string {
  const parts: string[] = []
  if (text.trim()) {
    parts.push(text.trim())
  }
  if (attachments.length) {
    if (!parts.length) {
      parts.push('请结合当前任务态势分析以下附件内容：')
    }
    for (const att of attachments) {
      parts.push(`\n[附件: ${att.name} (${(att.size / 1024).toFixed(1)} KB)]\n\`\`\`${att.ext}\n${att.content}\n\`\`\``)
    }
  }
  return parts.join('\n')
}

function stopAsking() {
  if (activeAbortController) {
    activeAbortController.abort()
    activeAbortController = null
  }
}

onBeforeUnmount(() => {
  stopAsking()
})

async function submitQuestion(rawQuestion?: string, attachments: ChatAttachment[] = []) {
  const baseText = rawQuestion ?? questionInput.value
  const q = buildQuestionWithAttachments(baseText, attachments)
  if (!q || asking.value) return
  asking.value = true
  pendingQuestion.value = q
  errorMsg.value = ''
  infoMsg.value = ''
  if (!rawQuestion) {
    questionInput.value = ''
  }
  await scrollToBottom()

  const controller = new AbortController()
  activeAbortController = controller

  try {
    const res = await askTaskQuestion(props.taskId, q, controller.signal)
    qaList.value = [
      ...qaList.value,
      {
        id: res.id || `qa_${Date.now()}`,
        task_id: props.taskId,
        question: res.question || q,
        answer: res.answer,
        model: res.model,
        created_at: res.created_at || new Date().toISOString(),
      },
    ]
    pendingQuestion.value = ''
    await scrollToBottom()
  } catch (err) {
    pendingQuestion.value = ''
    if (!rawQuestion) {
      questionInput.value = baseText
      if (attachments.length) {
        composerRef.value?.setAttachments(attachments)
      }
    }
    if (err instanceof DOMException && err.name === 'AbortError') {
      infoMsg.value = '已暂停本次旁路提问生成'
    } else {
      errorMsg.value = err instanceof Error ? err.message : '旁路提问失败，请稍后重试'
    }
  } finally {
    if (activeAbortController === controller) {
      activeAbortController = null
    }
    asking.value = false
  }
}

function handleComposerSend(payload: { text: string; attachments: ChatAttachment[] }) {
  submitQuestion(undefined, payload.attachments)
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      loadHistory()
    }
  },
)

watch(
  () => props.taskId,
  () => {
    qaList.value = []
    if (props.open) {
      loadHistory()
    }
  },
)
</script>

<template>
  <Drawer
    :open="open"
    title="旁路提问模式（Side Question）"
    :subtitle="taskName ? `任务：${taskName}` : '实时态势只读问答'"
    @close="emit('close')"
  >
    <div class="flex h-full min-h-[calc(100vh-140px)] flex-col gap-4">
      <!-- 只读无打扰说明横幅 -->
      <div class="flex items-start gap-2.5 rounded-xl border border-neutral-200 bg-white px-3.5 py-3 text-xs text-neutral-700 shadow-[0_1px_2px_rgba(9,9,11,0.04)]">
        <Eye class="mt-0.5 h-4 w-4 shrink-0 text-neutral-900" />
        <div class="space-y-1">
          <div class="font-semibold text-neutral-950">只读实时态势 · 零干扰探索执行</div>
          <p class="leading-relaxed text-neutral-600">
            只读当前任务实时态势，绝不干扰正在运行的探索流程，适合随时了解进展、风险与修复建议。
          </p>
        </div>
      </div>

      <!-- 4 个通俗快捷问题胶囊 -->
      <div class="space-y-2">
        <div class="flex items-center justify-between">
          <span class="flex items-center gap-1.5 text-xs font-medium text-neutral-700">
            <Sparkles class="h-3.5 w-3.5 text-neutral-700" />
            <span>快捷提问</span>
          </span>
          <Button
            variant="ghost"
            size="sm"
            class="h-7 px-2 text-xs"
            :disabled="loadingHistory"
            @click="loadHistory"
          >
            <RefreshCw class="h-3 w-3" :class="loadingHistory && 'animate-spin'" />
            <span>刷新记录</span>
          </Button>
        </div>
        <div class="flex flex-wrap gap-2">
          <button
            v-for="q in QUICK_QUESTIONS"
            :key="q"
            type="button"
            :disabled="asking"
            class="rounded-full border border-neutral-300 bg-white px-3 py-1.5 text-xs text-neutral-800 transition-colors hover:border-neutral-950 hover:bg-neutral-950 hover:text-white disabled:opacity-50 cursor-pointer"
            @click="submitQuestion(q)"
          >
            {{ q }}
          </button>
        </div>
      </div>

      <!-- 错误 / 状态提示 -->
      <div
        v-if="errorMsg"
        class="rounded-xl border border-red-300 bg-red-50 px-3.5 py-2.5 text-xs text-red-700"
      >
        {{ errorMsg }}
      </div>
      <div
        v-else-if="infoMsg"
        class="rounded-xl border border-neutral-300 bg-neutral-100 px-3.5 py-2 text-xs text-neutral-700"
      >
        {{ infoMsg }}
      </div>

      <!-- 历史问答列表 -->
      <div class="flex-1 space-y-4 overflow-y-auto rounded-xl border border-neutral-200 bg-neutral-50 p-4">
        <div
          v-if="loadingHistory && !qaList.length"
          class="flex items-center justify-center gap-2 py-12 text-xs text-neutral-500"
        >
          <Loader2 class="h-4 w-4 animate-spin text-neutral-700" />
          <span>正在加载历史问答...</span>
        </div>

        <div
          v-else-if="!qaList.length && !asking"
          class="flex flex-col items-center justify-center py-12 text-center"
        >
          <MessageCircleQuestion class="mb-2.5 h-8 w-8 text-neutral-400" />
          <div class="text-sm font-medium text-neutral-800">尚未发起旁路提问</div>
          <p class="mt-1 max-w-sm text-xs text-neutral-500">
            点击上方任意快捷问题胶囊，或在下方输入您关心的问题，AI 将基于当前最新探索日志、发现短板与预算状态即时作答。
          </p>
        </div>

        <template v-else>
          <div v-for="(item, idx) in qaList" :key="item.id || `${item.created_at}-${idx}`" class="space-y-2.5">
            <!-- 用户提问 -->
            <div class="flex justify-end">
              <div class="max-w-[85%] rounded-2xl rounded-tr-sm border border-neutral-950 bg-neutral-950 px-3.5 py-2.5 text-xs text-white">
                <div class="mb-1 flex items-center justify-end gap-1.5 text-[11px] text-neutral-300">
                  <span>我的提问</span>
                  <User class="h-3 w-3" />
                </div>
                <div class="whitespace-pre-wrap leading-relaxed">{{ item.question }}</div>
              </div>
            </div>

            <!-- AI 旁路回答 -->
            <div class="flex justify-start">
              <div class="max-w-[92%] rounded-2xl rounded-tl-sm border border-neutral-200 bg-white px-4 py-3 text-xs text-neutral-900 shadow-[0_1px_2px_rgba(9,9,11,0.04)]">
                <div class="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                  <div class="flex items-center gap-1.5">
                    <Bot class="h-3.5 w-3.5 text-neutral-700" />
                    <span class="font-semibold text-neutral-950">旁路态势助手</span>
                    <Badge v-if="item.model" variant="slate" class="font-mono-code text-[11px]">
                      {{ item.model }}
                    </Badge>
                  </div>
                  <span v-if="item.created_at" class="font-mono-code text-[11px] text-neutral-500">
                    {{ formatTime(item.created_at) }}
                  </span>
                </div>
                <MarkdownContent :content="item.answer" />
              </div>
            </div>
          </div>

          <!-- 乐观展示刚刚发出的用户提问 + 等待回答气泡 -->
          <div v-if="asking" class="space-y-2.5">
            <div v-if="pendingQuestion" class="flex justify-end">
              <div class="max-w-[85%] rounded-2xl rounded-tr-sm border border-neutral-950 bg-neutral-950 px-3.5 py-2.5 text-xs text-white">
                <div class="mb-1 flex items-center justify-end gap-1.5 text-[11px] text-neutral-300">
                  <span>我的提问</span>
                  <User class="h-3 w-3" />
                </div>
                <div class="whitespace-pre-wrap leading-relaxed">{{ pendingQuestion }}</div>
              </div>
            </div>
            <div class="flex justify-start">
              <div class="flex items-center gap-2 rounded-2xl rounded-tl-sm border border-neutral-200 bg-white px-4 py-3 text-xs text-neutral-700">
                <Loader2 class="h-3.5 w-3.5 animate-spin text-neutral-700" />
                <span>正在读取当前任务实时态势并生成回答...</span>
              </div>
            </div>
          </div>
        </template>

        <div ref="scrollAnchorRef" />
      </div>

      <!-- 底部自由提问输入区（内置附件上传 + 发送/暂停按钮） -->
      <ChatComposer
        ref="composerRef"
        v-model="questionInput"
        :busy="asking"
        send-label="发送"
        stop-label="暂停"
        placeholder="输入关于当前任务的进展、绕过原理或修复建议问题，或上传日志/HAR/JSON 附件（Enter 发送，Shift+Enter 换行）..."
        @send="handleComposerSend"
        @stop="stopAsking"
      />
    </div>
  </Drawer>
</template>
