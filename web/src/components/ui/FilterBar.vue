<script setup lang="ts">
import { cn } from '@/lib/utils'

const props = withDefaults(
  defineProps<{
    class?: string
  }>(),
  {
    class: '',
  },
)
</script>

<template>
  <div
    :class="
      cn(
        'flex items-start justify-between gap-3 rounded-xl border border-neutral-200/90 bg-white px-4 py-3 shadow-[0_1px_2px_rgba(9,9,11,0.04)]',
        props.class,
      )
    "
  >
    <div class="flex min-w-0 flex-1 flex-wrap items-center gap-2">
      <slot />
    </div>
    <div v-if="$slots.actions" class="flex shrink-0 items-center gap-2">
      <slot name="actions" />
    </div>
  </div>
</template>
