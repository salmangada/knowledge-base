<script setup lang="ts">
defineProps<{
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger'
  size?: 'sm' | 'md'
  type?: 'button' | 'submit'
  loading?: boolean
  disabled?: boolean
  block?: boolean
}>()

defineEmits<{ click: [] }>()
</script>

<template>
  <button
    :type="type || 'button'"
    :disabled="disabled || loading"
    :class="[
      'inline-flex items-center justify-center gap-2 font-medium rounded-lg transition-all focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/40 disabled:opacity-50 disabled:cursor-not-allowed disabled:pointer-events-none',
      size === 'sm' ? 'px-3 py-1.5 text-xs' : 'px-4 py-2.5 text-sm',
      block ? 'w-full' : '',
      variant === 'danger'
        ? 'bg-red-600 text-white hover:bg-red-700'
        : variant === 'secondary'
          ? 'bg-white text-gray-700 border border-border hover:bg-surface-secondary'
          : variant === 'ghost'
            ? 'text-gray-600 hover:bg-surface-tertiary hover:text-gray-900'
            : 'bg-primary-600 text-white hover:bg-primary-700 shadow-sm',
    ]"
    @click="$emit('click')"
  >
    <svg v-if="loading" class="animate-spin h-4 w-4" fill="none" viewBox="0 0 24 24">
      <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
      <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
    </svg>
    <slot />
  </button>
</template>
