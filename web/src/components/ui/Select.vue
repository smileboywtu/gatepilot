<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { Check, ChevronDown } from 'lucide-vue-next'
import { cn } from '@/lib/utils'

export interface SelectOption {
  value: string | number
  label: string
  disabled?: boolean
}

const props = withDefaults(
  defineProps<{
    modelValue?: string | number
    options: SelectOption[]
    disabled?: boolean
    placeholder?: string
    size?: 'sm' | 'md'
    title?: string
    class?: string
  }>(),
  {
    modelValue: '',
    disabled: false,
    placeholder: '请选择...',
    size: 'md',
    title: undefined,
    class: '',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: any]
  change: [value: any]
}>()

const open = ref(false)
const triggerRef = ref<HTMLButtonElement | null>(null)
const menuRef = ref<HTMLElement | null>(null)
const activeIndex = ref(-1)
const menuStyle = ref<Record<string, string>>({})

const selectedOption = computed(
  () => props.options.find((opt) => String(opt.value) === String(props.modelValue)) ?? null,
)

function updatePosition() {
  const el = triggerRef.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  const viewportH = window.innerHeight
  const viewportW = window.innerWidth
  const estimatedH = Math.min(260, props.options.length * 36 + 12)
  const spaceBelow = viewportH - rect.bottom
  const openUpward = spaceBelow < estimatedH && rect.top > spaceBelow

  const minWidth = Math.max(rect.width, 128)
  const left = Math.max(8, Math.min(rect.left, viewportW - minWidth - 8))

  menuStyle.value = {
    position: 'fixed',
    left: `${left}px`,
    minWidth: `${minWidth}px`,
    maxWidth: `${Math.max(minWidth, Math.min(360, viewportW - 16))}px`,
    ...(openUpward
      ? { bottom: `${viewportH - rect.top + 6}px` }
      : { top: `${rect.bottom + 6}px` }),
  }
}

function toggleOpen() {
  if (props.disabled) return
  open.value = !open.value
}

function closeMenu() {
  open.value = false
}

function selectOption(opt: SelectOption) {
  if (opt.disabled) return
  emit('update:modelValue', opt.value)
  emit('change', opt.value)
  closeMenu()
  triggerRef.value?.focus()
}

function onDocumentClick(e: MouseEvent) {
  const target = e.target as Node | null
  if (!target) return
  if (triggerRef.value?.contains(target) || menuRef.value?.contains(target)) return
  closeMenu()
}

function onWindowReposition() {
  if (open.value) updatePosition()
}

function onKeydown(e: KeyboardEvent) {
  if (props.disabled) return
  if (!open.value) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      open.value = true
    }
    return
  }

  if (e.key === 'Escape') {
    e.preventDefault()
    closeMenu()
    triggerRef.value?.focus()
    return
  }
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    if (!props.options.length) return
    activeIndex.value = (activeIndex.value + 1) % props.options.length
    return
  }
  if (e.key === 'ArrowUp') {
    e.preventDefault()
    if (!props.options.length) return
    activeIndex.value = (activeIndex.value - 1 + props.options.length) % props.options.length
    return
  }
  if (e.key === 'Enter') {
    e.preventDefault()
    const opt = props.options[activeIndex.value]
    if (opt && !opt.disabled) {
      selectOption(opt)
    }
  }
}

watch(open, async (isOpen) => {
  if (isOpen) {
    activeIndex.value = props.options.findIndex((o) => String(o.value) === String(props.modelValue))
    await nextTick()
    updatePosition()
    document.addEventListener('mousedown', onDocumentClick)
    window.addEventListener('resize', onWindowReposition)
    window.addEventListener('scroll', onWindowReposition, true)
  } else {
    document.removeEventListener('mousedown', onDocumentClick)
    window.removeEventListener('resize', onWindowReposition)
    window.removeEventListener('scroll', onWindowReposition, true)
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', onDocumentClick)
  window.removeEventListener('resize', onWindowReposition)
  window.removeEventListener('scroll', onWindowReposition, true)
})
</script>

<template>
  <button
    ref="triggerRef"
    type="button"
    role="combobox"
    :aria-expanded="open"
    :disabled="disabled"
    :title="title || selectedOption?.label"
    :class="
      cn(
        'inline-flex w-full items-center justify-between gap-2 rounded-lg border border-neutral-300 bg-white text-left text-neutral-950 transition-colors hover:border-neutral-400 focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15 disabled:cursor-not-allowed disabled:bg-neutral-100 disabled:text-neutral-400 cursor-pointer',
        size === 'sm' ? 'h-8 px-2.5 text-xs font-medium' : 'h-9 px-3 text-sm',
        open && 'border-neutral-900 ring-2 ring-neutral-900/15',
        props.class,
      )
    "
    @click="toggleOpen"
    @keydown="onKeydown"
  >
    <span class="min-w-0 truncate" :class="!selectedOption && 'text-neutral-400'">
      {{ selectedOption ? selectedOption.label : placeholder }}
    </span>
    <ChevronDown
      class="h-3.5 w-3.5 shrink-0 text-neutral-500 transition-transform duration-150"
      :class="open && 'rotate-180 text-neutral-900'"
    />
  </button>

  <Teleport to="body">
    <Transition name="gp-select-pop">
      <div
        v-if="open"
        ref="menuRef"
        role="listbox"
        :style="menuStyle"
        class="z-[90] max-h-64 overflow-y-auto rounded-xl border border-neutral-200 bg-white p-1 shadow-[0_12px_32px_rgba(9,9,11,0.16)]"
      >
        <div
          v-if="!options.length"
          class="px-3 py-2 text-center text-xs text-neutral-400"
        >
          暂无可选项
        </div>
        <button
          v-for="(opt, idx) in options"
          :key="String(opt.value)"
          type="button"
          role="option"
          :aria-selected="String(opt.value) === String(modelValue)"
          :disabled="opt.disabled"
          class="flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs transition-colors cursor-pointer disabled:cursor-not-allowed disabled:opacity-45"
          :class="
            String(opt.value) === String(modelValue)
              ? 'bg-neutral-100 font-semibold text-neutral-950'
              : idx === activeIndex
                ? 'bg-neutral-100/80 text-neutral-950'
                : 'text-neutral-700 hover:bg-neutral-100 hover:text-neutral-950'
          "
          @mouseenter="activeIndex = idx"
          @click="selectOption(opt)"
        >
          <span class="min-w-0 truncate">{{ opt.label }}</span>
          <Check
            v-if="String(opt.value) === String(modelValue)"
            class="h-3.5 w-3.5 shrink-0 text-neutral-950"
          />
        </button>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.gp-select-pop-enter-active,
.gp-select-pop-leave-active {
  transition: opacity 120ms ease, transform 120ms ease;
}

.gp-select-pop-enter-from,
.gp-select-pop-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}
</style>
