<script setup lang="ts">
import { computed } from 'vue'
import { ChevronLeft, ChevronRight } from 'lucide-vue-next'
import Button from '@/components/ui/Button.vue'

const props = defineProps<{
  page: number
  pageSize: number
  total: number
  loading?: boolean
}>()

const emit = defineEmits<{
  'update:page': [page: number]
}>()

const totalPages = computed(() => Math.max(1, Math.ceil(props.total / Math.max(1, props.pageSize))))
const rangeStart = computed(() => (props.total === 0 ? 0 : (props.page - 1) * props.pageSize + 1))
const rangeEnd = computed(() => Math.min(props.total, props.page * props.pageSize))

function go(target: number) {
  const clamped = Math.max(1, Math.min(totalPages.value, target))
  if (clamped !== props.page) {
    emit('update:page', clamped)
  }
}
</script>

<template>
  <div class="flex flex-wrap items-center justify-between gap-3 border-t border-neutral-200 bg-neutral-50/60 px-4 py-2.5 text-xs text-neutral-500">
    <span class="tabular-nums">
      显示第 <span class="font-medium text-neutral-700">{{ rangeStart }}</span> -
      <span class="font-medium text-neutral-700">{{ rangeEnd }}</span> 条，共
      <span class="font-medium text-neutral-700">{{ total }}</span> 条
    </span>
    <div class="flex items-center gap-1.5">
      <Button
        variant="outline"
        size="sm"
        class="h-7 px-2.5 text-xs"
        :disabled="loading || page <= 1"
        @click="go(page - 1)"
      >
        <ChevronLeft class="h-3.5 w-3.5" />
        <span>上一页</span>
      </Button>
      <span class="px-2 font-mono-code text-xs text-slate-600 tabular-nums">
        {{ page }} / {{ totalPages }}
      </span>
      <Button
        variant="outline"
        size="sm"
        class="h-7 px-2.5 text-xs"
        :disabled="loading || page >= totalPages"
        @click="go(page + 1)"
      >
        <span>下一页</span>
        <ChevronRight class="h-3.5 w-3.5" />
      </Button>
    </div>
  </div>
</template>
