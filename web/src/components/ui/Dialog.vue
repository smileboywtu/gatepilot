<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'
import { X } from 'lucide-vue-next'
import { cn } from '@/lib/utils'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    description?: string
    maxWidthClass?: string
  }>(),
  {
    description: '',
    maxWidthClass: 'max-w-2xl',
  },
)

const emit = defineEmits<{
  close: []
}>()

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.open) {
    emit('close')
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      window.addEventListener('keydown', onKeydown)
    } else {
      window.removeEventListener('keydown', onKeydown)
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="fade">
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/35 p-4 backdrop-blur-[2px]"
        @click.self="emit('close')"
      >
        <div
          :class="
            cn(
              'w-full overflow-hidden rounded-2xl border border-neutral-200 bg-white shadow-[0_20px_50px_-12px_rgba(15,23,42,0.22)]',
              maxWidthClass,
            )
          "
        >
          <div class="relative flex items-center justify-between border-b border-neutral-200 px-6 py-4">
            <div class="min-w-0 pr-8">
              <h3 class="text-base font-semibold text-neutral-950">{{ title }}</h3>
              <p v-if="description" class="mt-0.5 text-xs text-neutral-500">{{ description }}</p>
            </div>
            <button
              type="button"
              class="absolute top-1/2 right-4 -translate-y-1/2 rounded-lg p-1.5 text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-neutral-700 cursor-pointer"
              aria-label="关闭弹窗"
              @click="emit('close')"
            >
              <X class="h-4 w-4" />
            </button>
          </div>
          <div class="max-h-[75vh] overflow-y-auto px-6 py-5 text-neutral-700">
            <slot />
          </div>
          <div v-if="$slots.footer" class="flex items-center justify-end gap-2 border-t border-neutral-200 bg-neutral-50/80 px-6 py-3.5">
            <slot name="footer" />
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
