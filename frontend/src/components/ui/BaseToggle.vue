<script setup lang="ts">
defineProps<{ modelValue: boolean; label?: string; description?: string }>()
defineEmits<{ 'update:modelValue': [value: boolean] }>()
</script>

<template>
  <label class="flex items-center justify-between gap-4 cursor-pointer">
    <span v-if="label || description" class="min-w-0">
      <span v-if="label" class="block text-sm font-medium text-gray-800">{{ label }}</span>
      <span v-if="description" class="block text-xs text-gray-400 mt-0.5">{{ description }}</span>
    </span>
    <span class="relative inline-flex shrink-0">
      <input
        type="checkbox"
        class="peer sr-only"
        :checked="modelValue"
        @change="$emit('update:modelValue', ($event.target as HTMLInputElement).checked)"
      />
      <span
        class="h-6 w-11 rounded-full bg-gray-200 peer-checked:bg-primary-600 transition-colors after:content-[''] after:absolute after:top-0.5 after:left-0.5 after:h-5 after:w-5 after:rounded-full after:bg-white after:shadow after:transition-transform peer-checked:after:translate-x-5"
      />
    </span>
  </label>
</template>
