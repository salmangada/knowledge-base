<script setup lang="ts">
import type { GraphSchema } from '../../types/graph'

const props = defineProps<{ modelValue: string[]; schema: GraphSchema; label: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string[]] }>()

function toggle(id: string) {
  emit('update:modelValue', props.modelValue.includes(id) ? props.modelValue.filter((t) => t !== id) : [...props.modelValue, id])
}
</script>

<template>
  <div>
    <span class="mb-1.5 block text-sm font-medium text-gray-700">{{ label }}</span>
    <div class="flex flex-wrap gap-1.5">
      <button
        v-for="(t, id) in schema.entity_types"
        :key="id"
        type="button"
        :aria-pressed="modelValue.includes(String(id))"
        :class="[
          'rounded-full border px-2.5 py-1 text-xs font-medium',
          modelValue.includes(String(id)) ? 'border-primary-200 bg-primary-50 text-primary-700' : 'border-border bg-white text-gray-500 hover:bg-surface-secondary',
        ]"
        @click="toggle(String(id))"
      >{{ t.label || 'Unnamed' }}</button>
    </div>
  </div>
</template>
