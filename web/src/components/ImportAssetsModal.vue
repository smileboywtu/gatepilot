<script setup lang="ts">
import { ref } from 'vue'
import { Building2, Upload } from 'lucide-vue-next'
import Dialog from '@/components/ui/Dialog.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import { importAssets } from '@/api/client'
import type { ImportAssetResult } from '@/api/types'

defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  close: []
  imported: [result: ImportAssetResult]
}>()

const company = ref('')
const format = ref<'auto' | 'curl' | 'har'>('auto')
const content = ref('')
const submitting = ref(false)
const errorMsg = ref('')

function fillSampleCurl() {
  format.value = 'curl'
  if (!company.value.trim()) {
    company.value = '示例出海社交 App'
  }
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
      company: company.value.trim() || undefined,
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
        class="rounded-lg border border-red-500/40 bg-red-500/10 px-3.5 py-2.5 text-xs text-red-300"
      >
        {{ errorMsg }}
      </div>

      <div>
        <label class="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-slate-200">
          <Building2 class="h-3.5 w-3.5 text-purple-400" />
          <span>所属公司 / 业务主体（可选）</span>
        </label>
        <Input
          v-model="company"
          placeholder="例如：某出海社交 App（留空则默认按根域名自动归类）"
        />
      </div>

      <div class="flex items-center justify-between">
        <div class="inline-flex rounded-lg border border-[#1E293B] bg-[#020617] p-1">
          <button
            v-for="item in [
              { id: 'auto' as const, label: '自动识别' },
              { id: 'curl' as const, label: 'cURL 命令' },
              { id: 'har' as const, label: 'HAR JSON' },
            ]"
            :key="item.id"
            type="button"
            class="rounded-md px-3 py-1 text-xs font-medium transition-colors cursor-pointer"
            :class="format === item.id ? 'bg-[#1E293B] text-cyan-300' : 'text-slate-400 hover:text-slate-200'"
            @click="format = item.id"
          >
            {{ item.label }}
          </button>
        </div>
        <button type="button" class="text-xs text-cyan-400 hover:underline cursor-pointer" @click="fillSampleCurl">
          填入 cURL 示例
        </button>
      </div>

      <textarea
        v-model="content"
        rows="9"
        placeholder="在此粘贴 cURL 命令或完整 HAR JSON..."
        class="w-full rounded-xl border border-[#1E293B] bg-[#020617] p-3.5 font-mono-code text-xs text-slate-100 placeholder:text-slate-500 focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20"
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
