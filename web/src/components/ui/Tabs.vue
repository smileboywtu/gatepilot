<script setup lang="ts">
import { cn } from '@/lib/utils'

export interface TabItem {
  id: string
  label: string
  badge?: string | number
  badgeAlert?: boolean
}

const props = withDefaults(
  defineProps<{
    modelValue: string
    items: TabItem[]
    nowrap?: boolean
    class?: string
  }>(),
  {
    nowrap: false,
    class: '',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()
</script>

<template>
  <div
    :class="
      cn(
        'inline-flex items-center gap-1 rounded-lg border border-neutral-200 bg-neutral-200/70 p-1',
        props.nowrap ? 'flex-nowrap whitespace-nowrap' : 'flex-wrap',
        props.class,
      )
    "
  >
    <button
      v-for="item in items"
      :key="item.id"
      type="button"
      :class="
        cn(
          'inline-flex items-center gap-1.5 rounded-md px-3.5 py-1.5 text-[13px] font-medium transition-all cursor-pointer',
          props.nowrap && 'shrink-0 whitespace-nowrap',
          modelValue === item.id
            ? 'bg-neutral-950 text-white shadow-xs'
            : 'text-neutral-700 hover:bg-white/70 hover:text-neutral-950',
        )
      "
      @click="emit('update:modelValue', item.id)"
    >
      <span>{{ item.label }}</span>
      <span
        v-if="item.badge !== undefined"
        class="rounded px-1.5 py-0.5 font-mono-code text-[11px] leading-none tabular-nums"
        :class="
          item.badgeAlert
            ? 'bg-red-600 font-semibold text-white'
            : modelValue === item.id
              ? 'bg-white/20 text-white'
              : 'bg-white text-neutral-700'
        "
      >
        {{ item.badge }}
      </span>
    </button>
  </div>
</template>
