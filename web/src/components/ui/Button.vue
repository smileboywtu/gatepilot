<script setup lang="ts">
import { computed } from 'vue'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const buttonVariants = cva(
  'inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-lg text-sm font-medium transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-neutral-900/30 disabled:pointer-events-none disabled:opacity-45 cursor-pointer',
  {
    variants: {
      variant: {
        default: 'bg-white text-neutral-900 border border-neutral-300 hover:bg-neutral-100 shadow-[0_1px_2px_rgba(0,0,0,0.05)]',
        primary: 'bg-neutral-950 text-white border border-neutral-950 hover:bg-neutral-800 shadow-[0_1px_2px_rgba(0,0,0,0.14)]',
        cyan: 'bg-neutral-900 text-white border border-neutral-900 hover:bg-neutral-800',
        emerald: 'bg-emerald-50 text-emerald-800 border border-emerald-300 hover:bg-emerald-100',
        destructive: 'bg-red-50 text-red-700 border border-red-300 hover:bg-red-100',
        outline: 'bg-white text-neutral-800 border border-neutral-300 hover:bg-neutral-100 hover:text-neutral-950',
        ghost: 'bg-transparent text-neutral-700 hover:bg-neutral-200/70 hover:text-neutral-950',
      },
      size: {
        sm: 'h-8 px-3 text-[13px]',
        md: 'h-9 px-3.5 text-sm',
        lg: 'h-10 px-4 text-sm',
        icon: 'h-8 w-8 p-0',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'md',
    },
  },
)

type ButtonVariants = VariantProps<typeof buttonVariants>

const props = withDefaults(
  defineProps<{
    variant?: ButtonVariants['variant']
    size?: ButtonVariants['size']
    type?: 'button' | 'submit' | 'reset'
    disabled?: boolean
    class?: string
  }>(),
  {
    variant: 'default',
    size: 'md',
    type: 'button',
    disabled: false,
    class: '',
  },
)

const classes = computed(() => cn(buttonVariants({ variant: props.variant, size: props.size }), props.class))
</script>

<template>
  <button :type="type" :disabled="disabled" :class="classes">
    <slot />
  </button>
</template>
