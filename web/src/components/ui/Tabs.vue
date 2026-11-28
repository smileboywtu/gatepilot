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
    class?: string
  }>(),
  {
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
        'inline-flex items-center gap-1 rounded-lg border border-[#1E293B] bg-[#020617] p-1',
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
          'inline-flex items-center gap-2 rounded-md px-3 py-1.5 text-xs font-medium transition-all cursor-pointer',
          modelValue === item.id
            ? 'bg-[#1E293B] text-cyan-300 shadow-sm'
            : 'text-slate-400 hover:text-slate-200',
        )
      "
      @click="emit('update:modelValue', item.id)"
    >
      <span>{{ item.label }}</span>
      <span
        v-if="item.badge !== undefined"
        class="rounded px-1.5 py-0.5 font-mono-code text-[10px]"
        :class="
          item.badgeAlert
            ? 'animate-pulse bg-red-500/25 font-semibold text-red-200 ring-1 ring-red-500/50'
            : 'bg-[#0F172A] text-slate-300'
        "
      >
        {{ item.badge }}
      </span>
    </button>
  </div>
</template>
