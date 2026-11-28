<script setup lang="ts">
import { computed } from 'vue'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const badgeVariants = cva(
  'inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-medium tracking-tight',
  {
    variants: {
      variant: {
        default: 'border-[#334155] bg-[#1E293B] text-slate-200',
        cyan: 'border-cyan-500/35 bg-cyan-500/12 text-cyan-300',
        emerald: 'border-emerald-500/35 bg-emerald-500/12 text-emerald-300',
        amber: 'border-amber-500/35 bg-amber-500/12 text-amber-300',
        coral: 'border-red-500/40 bg-red-500/14 text-red-300',
        purple: 'border-purple-500/40 bg-purple-500/14 text-purple-300',
        slate: 'border-[#1E293B] bg-[#020617]/80 text-slate-400',
        outline: 'border-[#334155] bg-transparent text-slate-300',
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
