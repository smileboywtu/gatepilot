<script setup lang="ts">
import { cn } from '@/lib/utils'

const props = withDefaults(
  defineProps<{
    title: string
    subtitle?: string
    class?: string
  }>(),
  {
    subtitle: '',
    class: '',
  },
)
</script>

<template>
  <header :class="cn('flex flex-wrap items-start justify-between gap-4', props.class)">
    <div class="min-w-0">
      <div class="flex flex-wrap items-center gap-2.5">
        <h1 class="text-[22px] leading-tight font-semibold tracking-[-0.015em] text-neutral-950">{{ title }}</h1>
        <slot name="badge" />
      </div>
      <p v-if="subtitle" class="mt-1.5 text-[13px] leading-5 font-normal text-neutral-600">
        {{ subtitle }}
      </p>
      <slot name="meta" />
    </div>
    <div v-if="$slots.actions" class="flex shrink-0 flex-wrap items-center gap-2">
      <slot name="actions" />
    </div>
  </header>
</template>
