<script setup lang="ts">
import { cn } from '@/lib/utils'

export interface SelectOption {
  value: string
  label: string
}

const props = withDefaults(
  defineProps<{
    modelValue?: string
    options: SelectOption[]
    disabled?: boolean
    class?: string
  }>(),
  {
    modelValue: '',
    disabled: false,
    class: '',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

function onChange(event: Event) {
  const target = event.target as HTMLSelectElement
  emit('update:modelValue', target.value)
}
</script>

<template>
  <select
    :value="modelValue"
    :disabled="disabled"
    :class="
      cn(
        'flex h-9 w-full rounded-lg border border-[#1E293B] bg-[#020617] px-3 py-1.5 text-sm text-slate-100 transition-colors focus:border-cyan-500/70 focus:outline-none focus:ring-2 focus:ring-cyan-500/20 disabled:cursor-not-allowed disabled:opacity-50',
        props.class,
      )
    "
    @change="onChange"
  >
    <option v-for="opt in options" :key="opt.value" :value="opt.value" class="bg-[#0F172A] text-slate-100">
      {{ opt.label }}
    </option>
  </select>
</template>
