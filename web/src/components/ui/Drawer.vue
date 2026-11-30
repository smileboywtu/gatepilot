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
        class="fixed inset-0 z-[70] flex justify-end bg-slate-900/30 backdrop-blur-[2px]"
        @click.self="emit('close')"
      >
        <aside
          :class="
            cn(
              'drawer-panel flex h-full w-full flex-col border-l border-neutral-200 bg-white shadow-[-16px_0_48px_rgba(15,23,42,0.18)]',
              maxWidthClass,
            )
          "
        >
          <div class="relative flex items-center justify-between gap-4 border-b border-neutral-200 bg-white px-6 py-4">
            <div class="min-w-0 pr-8">
              <h2 class="truncate text-base font-semibold text-neutral-950">{{ title }}</h2>
              <p v-if="subtitle" class="mt-0.5 truncate font-mono-code text-xs text-neutral-500">{{ subtitle }}</p>
            </div>
            <button
              type="button"
              class="absolute top-1/2 right-4 -translate-y-1/2 shrink-0 rounded-lg p-1.5 text-neutral-400 transition-colors duration-150 hover:bg-neutral-100 hover:text-neutral-700 cursor-pointer"
              aria-label="关闭抽屉"
              @click="emit('close')"
            >
              <X class="h-4 w-4" />
            </button>
          </div>
          <div class="flex-1 overflow-y-auto bg-neutral-50 p-6">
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
