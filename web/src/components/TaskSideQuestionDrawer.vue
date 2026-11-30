<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import {
  Bot,
  Eye,
  Loader2,
  MessageCircleQuestion,
  RefreshCw,
  Send,
  Sparkles,
  User,
} from 'lucide-vue-next'
import Drawer from '@/components/ui/Drawer.vue'
import Badge from '@/components/ui/Badge.vue'
import Button from '@/components/ui/Button.vue'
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
const questionInput = ref('')
const qaList = ref<TaskQAItem[]>([])
const scrollAnchorRef = ref<HTMLElement | null>(null)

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

async function submitQuestion(rawQuestion?: string) {
  const q = (rawQuestion ?? questionInput.value).trim()
  if (!q || asking.value) return
  asking.value = true
  errorMsg.value = ''
  if (!rawQuestion) {
    questionInput.value = ''
  }
  try {
    const res = await askTaskQuestion(props.taskId, q)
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
    await scrollToBottom()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '旁路提问失败，请稍后重试'
    if (!rawQuestion) {
      questionInput.value = q
    }
  } finally {
    asking.value = false
  }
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
      <div class="flex items-start gap-2.5 rounded-xl border border-cyan-500/35 bg-cyan-500/10 px-3.5 py-3 text-xs text-cyan-100">
        <Eye class="mt-0.5 h-4 w-4 shrink-0 text-cyan-400" />
        <div class="space-y-1">
          <div class="font-semibold text-cyan-200">只读实时态势 · 零干扰探索执行</div>
          <p class="leading-relaxed text-cyan-100/85">
            只读当前任务实时态势，绝不干扰正在运行的探索流程，适合随时了解进展、风险与修复建议。
          </p>
        </div>
      </div>

      <!-- 4 个通俗快捷问题胶囊 -->
      <div class="space-y-2">
        <div class="flex items-center justify-between">
          <span class="flex items-center gap-1.5 text-xs font-medium text-slate-300">
            <Sparkles class="h-3.5 w-3.5 text-purple-400" />
            <span>快捷提问</span>
          </span>
          <Button
            variant="ghost"
            size="sm"
            class="h-7 px-2 text-[11px]"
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
            class="rounded-full border border-[#1E293B] bg-[#0F172A] px-3 py-1.5 text-xs text-slate-200 transition-all hover:border-cyan-500/50 hover:bg-cyan-500/12 hover:text-cyan-200 disabled:opacity-50 cursor-pointer"
            @click="submitQuestion(q)"
          >
            {{ q }}
          </button>
        </div>
      </div>

      <!-- 错误提示 -->
      <div
        v-if="errorMsg"
        class="rounded-xl border border-red-500/40 bg-red-500/10 px-3.5 py-2.5 text-xs text-red-300"
      >
        {{ errorMsg }}
      </div>

      <!-- 历史问答列表 -->
      <div class="flex-1 space-y-4 overflow-y-auto rounded-xl border border-[#1E293B] bg-[#0F172A]/55 p-4">
        <div
          v-if="loadingHistory && !qaList.length"
          class="flex items-center justify-center gap-2 py-12 text-xs text-slate-400"
        >
          <Loader2 class="h-4 w-4 animate-spin text-cyan-400" />
          <span>正在加载历史问答...</span>
        </div>

        <div
          v-else-if="!qaList.length && !asking"
          class="flex flex-col items-center justify-center py-12 text-center"
        >
          <MessageCircleQuestion class="mb-2.5 h-8 w-8 text-slate-600" />
          <div class="text-xs font-medium text-slate-300">尚未发起旁路提问</div>
          <p class="mt-1 max-w-sm text-[11px] text-slate-500">
            点击上方任意快捷问题胶囊，或在下方输入您关心的问题，AI 将基于当前最新探索日志、发现短板与预算状态即时作答。
          </p>
        </div>

        <template v-else>
          <div v-for="(item, idx) in qaList" :key="item.id || `${item.created_at}-${idx}`" class="space-y-2.5">
            <!-- 用户提问 -->
            <div class="flex justify-end">
              <div class="max-w-[85%] rounded-2xl rounded-tr-sm border border-cyan-500/35 bg-cyan-500/12 px-3.5 py-2.5 text-xs text-slate-100">
                <div class="mb-1 flex items-center justify-end gap-1.5 text-[10px] text-cyan-300/80">
                  <span>我的提问</span>
                  <User class="h-3 w-3" />
                </div>
                <div class="whitespace-pre-wrap leading-relaxed">{{ item.question }}</div>
              </div>
            </div>

            <!-- AI 旁路回答 -->
            <div class="flex justify-start">
              <div class="max-w-[92%] rounded-2xl rounded-tl-sm border border-[#1E293B] bg-[#020617]/90 px-4 py-3 text-xs text-slate-200">
                <div class="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                  <div class="flex items-center gap-1.5">
                    <Bot class="h-3.5 w-3.5 text-emerald-400" />
                    <span class="font-semibold text-emerald-300">旁路态势助手</span>
                    <Badge v-if="item.model" variant="slate" class="font-mono-code text-[10px]">
                      {{ item.model }}
                    </Badge>
                  </div>
                  <span v-if="item.created_at" class="font-mono-code text-[10px] text-slate-500">
                    {{ formatTime(item.created_at) }}
                  </span>
                </div>
                <MarkdownContent :content="item.answer" />
              </div>
            </div>
          </div>

          <div v-if="asking" class="flex justify-start">
            <div class="flex items-center gap-2 rounded-2xl rounded-tl-sm border border-cyan-500/30 bg-[#020617]/90 px-4 py-3 text-xs text-cyan-200">
              <Loader2 class="h-3.5 w-3.5 animate-spin text-cyan-400" />
              <span>正在读取当前任务实时态势并生成回答...</span>
            </div>
          </div>
        </template>

        <div ref="scrollAnchorRef" />
      </div>

      <!-- 底部自由提问输入区 -->
      <div class="flex flex-col gap-2 sm:flex-row">
        <textarea
          v-model="questionInput"
          rows="2"
          :disabled="asking"
          placeholder="输入任意关于当前任务的进展、绕过原理或修复建议问题（Ctrl + Enter 发送）..."
          class="flex-1 rounded-xl border border-[#1E293B] bg-[#0F172A] px-3.5 py-2.5 text-xs text-slate-100 placeholder:text-slate-500 focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20 disabled:opacity-60"
          @keydown.ctrl.enter="submitQuestion()"
        />
        <Button
          variant="primary"
          class="sm:self-end"
          :disabled="asking || !questionInput.trim()"
          @click="submitQuestion()"
        >
          <Loader2 v-if="asking" class="h-4 w-4 animate-spin" />
          <Send v-else class="h-4 w-4" />
          <span>{{ asking ? '分析中...' : '发送提问' }}</span>
        </Button>
      </div>
    </div>
  </Drawer>
</template>
