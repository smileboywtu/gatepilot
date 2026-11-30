<script setup lang="ts">
import { cn } from '@/lib/utils'

const props = withDefaults(
  defineProps<{
    class?: string
    padded?: boolean
  }>(),
  {
    class: '',
    padded: true,
  },
)
</script>

<template>
  <div
    :class="
      cn(
        'rounded-xl border border-neutral-200/90 bg-white shadow-[0_1px_2px_rgba(9,9,11,0.05)]',
        padded && 'p-5',
        props.class,
      )
    "
  >
    <slot />
  </div>
</template>
