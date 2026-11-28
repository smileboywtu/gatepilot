<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'
import { X } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    subtitle?: string
  }>(),
  {
    subtitle: '',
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
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex justify-end bg-slate-950/75 backdrop-blur-sm"
      @click.self="emit('close')"
    >
      <aside class="flex h-full w-full max-w-4xl flex-col border-l border-[#1E293B] bg-[#020617] shadow-[-24px_0_80px_rgba(2,6,23,0.95)]">
        <div class="flex items-start justify-between border-b border-[#1E293B] bg-[#0F172A] px-6 py-4">
          <div>
            <h2 class="text-base font-semibold text-slate-100">{{ title }}</h2>
            <p v-if="subtitle" class="mt-0.5 text-xs text-slate-400">{{ subtitle }}</p>
          </div>
          <button
            type="button"
            class="rounded-lg p-1.5 text-slate-400 transition-colors hover:bg-[#1E293B] hover:text-slate-100 cursor-pointer"
            aria-label="Close drawer"
            @click="emit('close')"
          >
            <X class="h-4 w-4" />
          </button>
        </div>
        <div class="flex-1 overflow-y-auto p-6">
          <slot />
        </div>
      </aside>
    </div>
  </Teleport>
</template>
