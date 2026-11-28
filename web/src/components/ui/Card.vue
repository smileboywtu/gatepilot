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
        'rounded-xl border border-[#1E293B] bg-[#0F172A]/90 shadow-[0_1px_0_0_rgba(255,255,255,0.03)_inset,0_12px_32px_-16px_rgba(2,6,23,0.9)]',
        padded && 'p-5',
        props.class,
      )
    "
  >
    <slot />
  </div>
</template>
