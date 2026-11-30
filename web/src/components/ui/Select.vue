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
        'flex h-9 w-full rounded-lg border border-neutral-300 bg-white px-3 py-1.5 text-sm text-neutral-950 transition-colors focus:border-neutral-900 focus:outline-none focus:ring-2 focus:ring-neutral-900/15 disabled:cursor-not-allowed disabled:bg-neutral-100 disabled:text-neutral-400',
        props.class,
      )
    "
    @change="onChange"
  >
    <option v-for="opt in options" :key="opt.value" :value="opt.value" class="bg-white text-neutral-950">
      {{ opt.label }}
    </option>
  </select>
</template>
