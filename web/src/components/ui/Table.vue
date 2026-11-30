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
  <div :class="cn('w-full overflow-x-auto rounded-xl border border-neutral-200/90 bg-white shadow-[0_1px_2px_rgba(9,9,11,0.05)]', props.class)">
    <table class="w-full border-collapse text-left text-sm">
      <slot />
    </table>
  </div>
</template>
