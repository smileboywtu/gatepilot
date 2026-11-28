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
        class="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/80 p-4 backdrop-blur-sm"
        @click.self="emit('close')"
      >
        <div
          :class="
            cn(
              'w-full overflow-hidden rounded-2xl border border-[#1E293B] bg-[#0F172A] shadow-[0_24px_80px_rgba(2,6,23,0.95)]',
              maxWidthClass,
            )
          "
        >
          <div class="flex items-start justify-between border-b border-[#1E293B] px-6 py-4">
            <div>
              <h3 class="text-base font-semibold text-slate-100">{{ title }}</h3>
              <p v-if="description" class="mt-0.5 text-xs text-slate-400">{{ description }}</p>
            </div>
            <button
              type="button"
              class="rounded-lg p-1.5 text-slate-400 transition-colors hover:bg-[#1E293B] hover:text-slate-100 cursor-pointer"
              aria-label="Close modal"
              @click="emit('close')"
            >
              <X class="h-4 w-4" />
            </button>
          </div>
          <div class="max-h-[75vh] overflow-y-auto px-6 py-5">
            <slot />
          </div>
          <div v-if="$slots.footer" class="flex items-center justify-end gap-2 border-t border-[#1E293B] bg-[#020617]/50 px-6 py-3.5">
            <slot name="footer" />
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
