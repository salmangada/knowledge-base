<script setup lang="ts">
import { onMounted, ref } from 'vue'

const props = defineProps<{
  modelValue: string
  label?: string
  hint?: string
  error?: string
  type?: string
  placeholder?: string
  disabled?: boolean
  autofocus?: boolean
  maxlength?: number
  mono?: boolean
}>()

const emit = defineEmits<{ 'update:modelValue': [value: string]; enter: [] }>()

const input = ref<HTMLInputElement | null>(null)
onMounted(() => {
  if (props.autofocus) setTimeout(() => input.value?.focus(), 50)
})

defineExpose({ focus: () => input.value?.focus() })
</script>

<template>
  <label class="block">
    <span v-if="label" class="flex items-center justify-between text-sm font-medium text-gray-700 mb-1.5">
      <span>{{ label }}</span>
      <slot name="label-extra" />
    </span>
    <span class="relative block">
      <input
        ref="input"
        :type="type || 'text'"
        :value="modelValue"
        :placeholder="placeholder"
        :disabled="disabled"
        :maxlength="maxlength"
        autocomplete="off"
        :class="[
          'block w-full rounded-lg border px-3 py-2 text-sm placeholder-gray-400 outline-none transition-all',
          mono ? 'font-mono text-[0.8rem]' : '',
          $slots.suffix ? 'pr-10' : '',
          error
            ? 'border-red-300 focus:border-red-400 focus:ring-2 focus:ring-red-200'
            : 'border-border bg-surface-secondary focus:bg-white focus:border-primary-500 focus:ring-2 focus:ring-primary-500/20',
          disabled ? 'opacity-60 cursor-not-allowed' : '',
        ]"
        @input="emit('update:modelValue', ($event.target as HTMLInputElement).value)"
        @keydown.enter="emit('enter')"
      />
      <span v-if="$slots.suffix" class="absolute inset-y-0 right-0 flex items-center pr-2">
        <slot name="suffix" />
      </span>
    </span>
    <span v-if="hint && !error" class="block text-xs text-gray-400 mt-1">{{ hint }}</span>
    <span v-if="error" class="block text-xs text-red-600 mt-1">{{ error }}</span>
  </label>
</template>
