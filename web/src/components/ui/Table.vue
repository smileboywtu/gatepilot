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
  <div :class="cn('w-full overflow-x-auto rounded-xl border border-[#1E293B]', props.class)">
    <table class="w-full border-collapse text-left text-sm">
      <slot />
    </table>
  </div>
</template>
