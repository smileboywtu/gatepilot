<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowUp, FileCode2, FileText, Paperclip, Square, X } from 'lucide-vue-next'

export interface ChatAttachment {
  id: string
  name: string
  ext: string
  size: number
  content: string
  truncated: boolean
}

const ALLOWED_EXTENSIONS = [
  '.txt',
  '.md',
  '.log',
  '.json',
  '.yaml',
  '.yml',
  '.xml',
  '.csv',
  '.har',
  '.http',
  '.html',
  '.js',
  '.ts',
  '.py',
  '.go',
  '.sh',
  '.sql',
] as const

const MAX_FILES = 3
const MAX_FILE_BYTES = 256 * 1024 // 256 KB raw limit
const MAX_INJECT_CHARS = 24_000 // 24K chars per file injected into prompt

const props = withDefaults(
  defineProps<{
    modelValue: string
    busy?: boolean
    placeholder?: string
    sendLabel?: string
    stopLabel?: string
    allowAttachments?: boolean
    rows?: number
  }>(),
  {
    busy: false,
    placeholder: '输入消息（Enter 发送，Shift+Enter 换行）...',
    sendLabel: '发送',
    stopLabel: '暂停',
    allowAttachments: true,
    rows: 2,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
  send: [payload: { text: string; attachments: ChatAttachment[] }]
  stop: []
}>()

const fileInputRef = ref<HTMLInputElement | null>(null)
const attachments = ref<ChatAttachment[]>([])
const uploadError = ref('')

const acceptAttr = computed(() => ALLOWED_EXTENSIONS.join(','))
const canSend = computed(() => !props.busy && (props.modelValue.trim().length > 0 || attachments.value.length > 0))

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function getExt(filename: string): string {
  const idx = filename.lastIndexOf('.')
  if (idx < 0) return ''
  return filename.slice(idx).toLowerCase()
}

function isCodeExt(ext: string): boolean {
  return ['.json', '.yaml', '.yml', '.xml', '.har', '.http', '.html', '.js', '.ts', '.py', '.go', '.sh', '.sql'].includes(
    ext,
  )
}

function triggerFilePicker() {
  if (props.busy) return
  uploadError.value = ''
  fileInputRef.value?.click()
}

function removeAttachment(id: string) {
  attachments.value = attachments.value.filter((a) => a.id !== id)
  uploadError.value = ''
}

function clearAttachments() {
  attachments.value = []
  uploadError.value = ''
}

async function onFilesSelected(e: Event) {
  const input = e.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  if (!files.length) return

  uploadError.value = ''
  const errors: string[] = []

  for (const file of files) {
    if (attachments.value.length >= MAX_FILES) {
      errors.push(`单条消息最多附加 ${MAX_FILES} 个文件`)
      break
    }
    const ext = getExt(file.name)
    if (!ALLOWED_EXTENSIONS.includes(ext as (typeof ALLOWED_EXTENSIONS)[number])) {
      errors.push(`不支持 ${file.name}（仅支持 txt/md/log/json/yaml/xml/csv/har/http/代码片段等文本文件）`)
      continue
    }
    if (file.size > MAX_FILE_BYTES) {
      errors.push(`${file.name} 超过 256 KB 上限（当前 ${formatSize(file.size)}）`)
      continue
    }
    try {
      const text = await file.text()
      if (text.includes('\u0000')) {
        errors.push(`${file.name} 包含二进制内容，不支持上传`)
        continue
      }
      const truncated = text.length > MAX_INJECT_CHARS
      const content = truncated ? `${text.slice(0, MAX_INJECT_CHARS)}\n...(已截断，仅保留前 ${MAX_INJECT_CHARS} 字符)` : text
      attachments.value = [
        ...attachments.value,
        {
          id: `att_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`,
          name: file.name,
          ext: ext.replace(/^\./, '') || 'text',
          size: file.size,
          content,
          truncated,
        },
      ]
    } catch {
      errors.push(`读取 ${file.name} 失败`)
    }
  }

  if (errors.length) {
    uploadError.value = errors.join('；')
  }
}

function submit() {
  if (!canSend.value) return
  const text = props.modelValue.trim()
  const files = attachments.value.slice()
  uploadError.value = ''
  emit('send', { text, attachments: files })
  attachments.value = []
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    if (canSend.value) {
      submit()
    }
  }
}

defineExpose({
  clearAttachments,
  setAttachments(items: ChatAttachment[]) {
    attachments.value = items
  },
})
</script>

<template>
  <div class="space-y-1.5">
    <div
      class="rounded-xl border border-neutral-300 bg-white transition-all focus-within:border-neutral-900 focus-within:ring-2 focus-within:ring-neutral-900/12"
      :class="busy && 'bg-neutral-50/60'"
    >
      <!-- 已选附件列表 -->
      <div
        v-if="attachments.length"
        class="flex flex-wrap items-center gap-1.5 border-b border-neutral-200/80 px-3 pt-2.5 pb-2"
      >
        <span
          v-for="att in attachments"
          :key="att.id"
          class="inline-flex max-w-[220px] items-center gap-1.5 rounded-lg border border-neutral-200 bg-neutral-50 px-2 py-1 text-xs text-neutral-800"
          :title="`${att.name} (${formatSize(att.size)})${att.truncated ? ' · 内容已截断' : ''}`"
        >
          <FileCode2 v-if="isCodeExt(`.${att.ext}`)" class="h-3.5 w-3.5 shrink-0 text-neutral-600" />
          <FileText v-else class="h-3.5 w-3.5 shrink-0 text-neutral-600" />
          <span class="truncate font-medium">{{ att.name }}</span>
          <span class="shrink-0 font-mono-code text-[10px] text-neutral-500">{{ formatSize(att.size) }}</span>
          <button
            type="button"
            class="ml-0.5 rounded p-0.5 text-neutral-400 transition-colors hover:bg-neutral-200 hover:text-neutral-900 cursor-pointer"
            title="移除附件"
            @click="removeAttachment(att.id)"
          >
            <X class="h-3 w-3" />
          </button>
        </span>
      </div>

      <!-- 多行输入区 -->
      <textarea
        :value="modelValue"
        :rows="rows"
        :disabled="busy"
        :placeholder="placeholder"
        class="gp-composer-textarea block w-full resize-none border-0 bg-transparent px-3.5 pt-2.5 pb-1.5 text-sm text-neutral-950 placeholder:text-neutral-400 focus:outline-none focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-65"
        @input="emit('update:modelValue', ($event.target as HTMLTextAreaElement).value)"
        @keydown="onKeydown"
      />

      <!-- 输入框内置底部工具栏（左：上传附件 + 类型说明；右：发送 / 暂停按钮） -->
      <div class="flex items-center justify-between gap-2 px-2.5 pb-2 pt-1">
        <div class="flex min-w-0 items-center gap-2">
          <template v-if="allowAttachments">
            <input
              ref="fileInputRef"
              type="file"
              multiple
              :accept="acceptAttr"
              class="hidden"
              @change="onFilesSelected"
            />
            <button
              type="button"
              :disabled="busy || attachments.length >= MAX_FILES"
              class="inline-flex h-7 items-center gap-1 rounded-lg border border-transparent px-2 text-xs font-medium text-neutral-600 transition-colors hover:border-neutral-200 hover:bg-neutral-100 hover:text-neutral-950 disabled:cursor-not-allowed disabled:opacity-45 cursor-pointer"
              title="上传文本/接口/日志文件（支持 txt/md/log/json/yaml/xml/csv/har/http/代码片段，单文件 ≤256KB，最多 3 个）"
              @click="triggerFilePicker"
            >
              <Paperclip class="h-3.5 w-3.5" />
              <span class="hidden sm:inline">附件</span>
              <span v-if="attachments.length" class="font-mono-code text-[11px] text-neutral-500">
                {{ attachments.length }}/{{ MAX_FILES }}
              </span>
            </button>
            <span class="hidden truncate text-[11px] text-neutral-400 md:inline">
              支持 txt / md / json / yaml / har / http / log 等文本文件（≤256KB）
            </span>
          </template>
        </div>

        <div class="flex shrink-0 items-center gap-1.5">
          <!-- 生成中：内置暂停/停止按钮 -->
          <button
            v-if="busy"
            type="button"
            class="inline-flex h-8 items-center gap-1.5 rounded-lg border border-red-300 bg-red-50 px-3 text-xs font-semibold text-red-700 transition-colors hover:bg-red-100 cursor-pointer"
            title="暂停/中止当前生成"
            @click="emit('stop')"
          >
            <Square class="h-3 w-3 fill-current" />
            <span>{{ stopLabel }}</span>
          </button>

          <!-- 空闲：内置发送按钮 -->
          <button
            v-else
            type="button"
            :disabled="!canSend"
            class="inline-flex h-8 items-center gap-1 rounded-lg bg-neutral-950 px-3 text-xs font-medium text-white shadow-xs transition-all hover:bg-neutral-800 disabled:cursor-not-allowed disabled:bg-neutral-200 disabled:text-neutral-400 cursor-pointer"
            :title="`${sendLabel}（Enter）`"
            @click="submit"
          >
            <ArrowUp class="h-3.5 w-3.5" />
            <span>{{ sendLabel }}</span>
          </button>
        </div>
      </div>
    </div>

    <!-- 上传校验错误提示 -->
    <p v-if="uploadError" class="px-1 text-xs text-red-600">
      {{ uploadError }}
    </p>
  </div>
</template>

<style scoped>
.gp-composer-textarea,
.gp-composer-textarea:focus,
.gp-composer-textarea:focus-visible {
  outline: none !important;
  box-shadow: none !important;
  border: 0 !important;
}
</style>
