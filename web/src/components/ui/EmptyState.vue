<script setup lang="ts">
import { cn } from '@/lib/utils'

const props = withDefaults(
  defineProps<{
    title: string
    description?: string
    compact?: boolean
    class?: string
  }>(),
  {
    description: '',
    compact: false,
    class: '',
  },
)
</script>

<template>
  <div
    :class="
      cn(
        'flex flex-col items-center justify-center rounded-xl border border-dashed border-neutral-200 bg-white text-center',
        compact ? 'px-4 py-8' : 'px-6 py-12',
        props.class,
      )
    "
  >
    <div
      v-if="$slots.icon"
      class="mb-3 flex h-10 w-10 items-center justify-center rounded-full border border-neutral-200 bg-neutral-50 text-neutral-400"
    >
      <slot name="icon" />
    </div>
    <p class="text-sm font-medium text-neutral-700">{{ title }}</p>
    <p v-if="description" class="mt-1 max-w-md text-xs leading-5 text-neutral-500">{{ description }}</p>
    <div v-if="$slots.action" class="mt-4 flex items-center gap-2">
      <slot name="action" />
    </div>
  </div>
</template>
