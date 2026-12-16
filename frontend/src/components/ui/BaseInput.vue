<script setup lang="ts">
defineProps<{
  modelValue: string
  label?: string
  hint?: string
  error?: string
  type?: string
  placeholder?: string
  disabled?: boolean
}>()

defineEmits<{ 'update:modelValue': [value: string] }>()
</script>

<template>
  <label class="block">
    <span v-if="label" class="block text-sm font-medium text-gray-700 mb-1.5">{{ label }}</span>
    <input
      :type="type || 'text'"
      :value="modelValue"
      :placeholder="placeholder"
      :disabled="disabled"
      :class="[
        'block w-full rounded-lg border px-3 py-2 text-sm placeholder-gray-400 outline-none transition-all',
        error
          ? 'border-red-300 focus:border-red-400 focus:ring-2 focus:ring-red-200'
          : 'border-border bg-surface-secondary focus:bg-white focus:border-primary-500 focus:ring-2 focus:ring-primary-500/20',
        disabled ? 'opacity-60 cursor-not-allowed' : '',
      ]"
      @input="$emit('update:modelValue', ($event.target as HTMLInputElement).value)"
    />
    <span v-if="hint && !error" class="block text-xs text-gray-400 mt-1">{{ hint }}</span>
    <span v-if="error" class="block text-xs text-red-600 mt-1">{{ error }}</span>
  </label>
</template>
