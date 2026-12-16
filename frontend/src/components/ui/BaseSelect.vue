<script setup lang="ts">
export interface SelectOption {
  value: string
  label: string
  disabled?: boolean
}

defineProps<{
  modelValue: string
  label?: string
  hint?: string
  options: SelectOption[]
}>()

defineEmits<{ 'update:modelValue': [value: string] }>()
</script>

<template>
  <label class="block">
    <span v-if="label" class="block text-sm font-medium text-gray-700 mb-1.5">{{ label }}</span>
    <select
      :value="modelValue"
      class="block w-full rounded-lg border border-border bg-surface-secondary px-3 py-2 text-sm outline-none focus:bg-white focus:border-primary-500 focus:ring-2 focus:ring-primary-500/20 transition-all"
      @change="$emit('update:modelValue', ($event.target as HTMLSelectElement).value)"
    >
      <option
        v-for="opt in options"
        :key="opt.value"
        :value="opt.value"
        :disabled="opt.disabled"
      >
        {{ opt.label }}
      </option>
    </select>
    <span v-if="hint" class="block text-xs text-gray-400 mt-1">{{ hint }}</span>
  </label>
</template>
