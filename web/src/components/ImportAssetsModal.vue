<script setup lang="ts">
import { ref } from 'vue'
import { Upload } from 'lucide-vue-next'
import Dialog from '@/components/ui/Dialog.vue'
import Button from '@/components/ui/Button.vue'
import { importAssets } from '@/api/client'
import type { ImportAssetResult } from '@/api/types'

defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  close: []
  imported: [result: ImportAssetResult]
}>()

const format = ref<'auto' | 'curl' | 'har'>('auto')
const content = ref('')
const submitting = ref(false)
const errorMsg = ref('')

function fillSampleCurl() {
  format.value = 'curl'
  content.value = `curl -X POST 'https://app.example.com/api/v1/auth/register' \\
  -H 'Content-Type: application/json' \\
  -H 'X-Device-Id: demo-device-001' \\
  --data-raw '{"phone":"13800138000","code":"123456"}'`
}

async function handleImport() {
  errorMsg.value = ''
  if (!content.value.trim()) {
    errorMsg.value = '请先粘贴 HAR JSON 或 cURL 命令内容'
    return
  }
  submitting.value = true
  try {
    const res = await importAssets({
      format: format.value,
      content: content.value.trim(),
    })
    content.value = ''
    emit('imported', res)
    emit('close')
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '导入资产失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <Dialog
    :open="open"
    title="手动导入 HAR / cURL 资产"
    description="解析浏览器导出的 HAR 或注册接口 cURL，自动构建「公司 → 域名 → URL」三层注册资产图"
    max-width-class="max-w-2xl"
    @close="emit('close')"
  >
    <div class="space-y-4">
      <div
        v-if="errorMsg"
        class="rounded-lg border border-red-300 bg-red-50 px-3.5 py-2.5 text-xs text-red-700"
      >
        {{ errorMsg }}
      </div>

      <div class="flex items-center justify-between">
        <div class="inline-flex rounded-lg border border-neutral-200 bg-neutral-100 p-1">
          <button
            v-for="item in [
              { id: 'auto' as const, label: '自动识别' },
              { id: 'curl' as const, label: 'cURL 命令' },
              { id: 'har' as const, label: 'HAR JSON' },
            ]"
            :key="item.id"
            type="button"
            class="rounded-md px-3 py-1 text-xs font-medium transition-colors cursor-pointer"
            :class="format === item.id ? 'bg-neutral-950 text-white' : 'text-neutral-600 hover:text-neutral-950'"
            @click="format = item.id"
          >
            {{ item.label }}
          </button>
        </div>
        <button
          type="button"
          class="text-xs font-medium text-neutral-900 underline decoration-neutral-400 underline-offset-2 hover:decoration-neutral-900 cursor-pointer"
          @click="fillSampleCurl"
        >
          填入 cURL 示例
        </button>
      </div>

      <textarea
        v-model="content"
        rows="9"
        placeholder="在此粘贴 cURL 命令或完整 HAR JSON..."
        class="w-full rounded-xl border border-neutral-300 bg-white p-3.5 font-mono-code text-xs text-neutral-950 placeholder:text-neutral-400 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15"
      />
    </div>

    <template #footer>
      <Button variant="outline" @click="emit('close')">取消</Button>
      <Button variant="primary" :disabled="submitting" @click="handleImport">
        <Upload class="h-4 w-4" />
        <span>{{ submitting ? '正在解析导入...' : '解析并写入资产图' }}</span>
      </Button>
    </template>
  </Dialog>
</template>
