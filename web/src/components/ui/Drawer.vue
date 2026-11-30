<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'
import { X } from 'lucide-vue-next'
import { cn } from '@/lib/utils'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    subtitle?: string
    maxWidthClass?: string
  }>(),
  {
    subtitle: '',
    maxWidthClass: 'max-w-4xl',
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
    <Transition name="drawer-fade">
      <div
        v-if="open"
        class="fixed inset-0 z-[70] flex justify-end bg-slate-950/75 backdrop-blur-sm"
        @click.self="emit('close')"
      >
        <aside
          :class="
            cn(
              'drawer-panel flex h-full w-full flex-col border-l border-[#1E293B] bg-[#020617] shadow-[-24px_0_80px_rgba(2,6,23,0.95)]',
              maxWidthClass,
            )
          "
        >
          <div class="flex items-start justify-between gap-4 border-b border-[#1E293B] bg-[#0F172A]/95 px-6 py-4">
            <div class="min-w-0">
              <h2 class="truncate text-base font-semibold text-slate-100">{{ title }}</h2>
              <p v-if="subtitle" class="mt-0.5 truncate font-mono-code text-xs text-slate-400">{{ subtitle }}</p>
            </div>
            <button
              type="button"
              class="shrink-0 rounded-lg p-1.5 text-slate-400 transition-colors duration-150 hover:bg-[#1E293B] hover:text-slate-100 cursor-pointer"
              aria-label="关闭抽屉"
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
    </Transition>
  </Teleport>
</template>

<style scoped>
.drawer-fade-enter-active,
.drawer-fade-leave-active {
  transition: opacity 180ms ease;
}

.drawer-fade-enter-active .drawer-panel,
.drawer-fade-leave-active .drawer-panel {
  transition: transform 200ms cubic-bezier(0.16, 1, 0.3, 1);
}

.drawer-fade-enter-from,
.drawer-fade-leave-to {
  opacity: 0;
}

.drawer-fade-enter-from .drawer-panel,
.drawer-fade-leave-to .drawer-panel {
  transform: translateX(24px);
}
</style>
