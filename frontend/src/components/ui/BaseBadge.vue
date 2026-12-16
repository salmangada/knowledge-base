<script setup lang="ts">
defineProps<{
  tone?: 'neutral' | 'primary' | 'success' | 'warning' | 'danger'
}>()
</script>

<template>
  <span
    :class="[
      'inline-flex items-center gap-1 text-xs font-medium px-2 py-0.5 rounded-full',
      tone === 'primary'
        ? 'bg-primary-100 text-primary-700'
        : tone === 'success'
          ? 'bg-emerald-100 text-emerald-700'
          : tone === 'warning'
            ? 'bg-amber-100 text-amber-700'
            : tone === 'danger'
              ? 'bg-red-100 text-red-700'
              : 'bg-gray-100 text-gray-600',
    ]"
  >
    <slot />
  </span>
</template>
