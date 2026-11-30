<script setup lang="ts">
import { computed } from 'vue'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const badgeVariants = cva(
  'inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[12px] font-medium leading-4 whitespace-nowrap',
  {
    variants: {
      variant: {
        default: 'border-neutral-300 bg-neutral-100 text-neutral-800',
        cyan: 'border-neutral-900 bg-neutral-900 text-white',
        blue: 'border-blue-300 bg-blue-50 text-blue-700',
        emerald: 'border-emerald-300 bg-emerald-50 text-emerald-800',
        amber: 'border-amber-300 bg-amber-50 text-amber-900',
        coral: 'border-red-300 bg-red-50 text-red-700',
        purple: 'border-neutral-400 bg-neutral-200/80 text-neutral-900',
        slate: 'border-neutral-200 bg-neutral-100 text-neutral-700',
        outline: 'border-neutral-300 bg-white text-neutral-800',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
)

type BadgeVariants = VariantProps<typeof badgeVariants>

const props = withDefaults(
  defineProps<{
    variant?: BadgeVariants['variant']
    class?: string
  }>(),
  {
    variant: 'default',
    class: '',
  },
)

const classes = computed(() => cn(badgeVariants({ variant: props.variant }), props.class))
</script>

<template>
  <span :class="classes">
    <slot />
  </span>
</template>
