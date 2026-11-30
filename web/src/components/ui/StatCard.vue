<script setup lang="ts">
import { computed } from 'vue'
import { cn } from '@/lib/utils'

type Tone = 'default' | 'blue' | 'emerald' | 'amber' | 'red'

const props = withDefaults(
  defineProps<{
    label: string
    value: string | number
    valueTitle?: string
    hint?: string
    tone?: Tone
    active?: boolean
    clickable?: boolean
    class?: string
  }>(),
  {
    valueTitle: '',
    hint: '',
    tone: 'default',
    active: false,
    clickable: false,
    class: '',
  },
)

const emit = defineEmits<{
  click: []
}>()

const valueClass = computed(() => {
  switch (props.tone) {
    case 'blue':
      return 'text-blue-600'
    case 'emerald':
      return 'text-emerald-700'
    case 'amber':
      return 'text-amber-600'
    case 'red':
      return 'text-red-600'
    default:
      return 'text-neutral-950'
  }
})
</script>

<template>
  <component
    :is="clickable ? 'button' : 'div'"
    :type="clickable ? 'button' : undefined"
    :class="
      cn(
        'flex w-full flex-col justify-between rounded-xl border bg-white px-4 py-4 text-left shadow-[0_1px_2px_rgba(9,9,11,0.05)] transition-colors',
        active
          ? 'border-neutral-950 ring-1 ring-neutral-950'
          : 'border-neutral-200/90',
        clickable && !active && 'cursor-pointer hover:border-neutral-400 hover:bg-neutral-50/70',
        clickable && active && 'cursor-pointer',
        props.class,
      )
    "
    @click="clickable && emit('click')"
  >
    <div class="flex items-center justify-between gap-2">
      <span class="truncate text-[13px] font-medium text-neutral-600">{{ label }}</span>
      <span v-if="$slots.icon" class="text-neutral-500">
        <slot name="icon" />
      </span>
    </div>
    <div
      :title="valueTitle || undefined"
      :class="cn('mt-2 font-mono-code text-[28px] leading-tight font-semibold tracking-[-0.02em] tabular-nums', valueClass)"
    >
      {{ value }}
    </div>
    <div v-if="hint || $slots.footer" class="mt-2 text-xs text-neutral-500">
      <slot name="footer">{{ hint }}</slot>
    </div>
  </component>
</template>
