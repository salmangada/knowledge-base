<script setup lang="ts">
import { ref } from 'vue'
import type { KnowledgeBase } from '../types'

const props = defineProps<{
  modelValue: string[]
  knowledgeBases: KnowledgeBase[]
}>()

const emit = defineEmits<{
  'update:modelValue': [value: string[]]
}>()

const open = ref(false)

function toggle(kbId: string) {
  const current = [...props.modelValue]
  const idx = current.indexOf(kbId)
  if (idx > -1) {
    current.splice(idx, 1)
  } else {
    current.push(kbId)
  }
  emit('update:modelValue', current)
}

function remove(kbId: string) {
  emit('update:modelValue', props.modelValue.filter(id => id !== kbId))
}

function getName(kbId: string): string {
  return props.knowledgeBases.find(kb => kb.id === kbId)?.name || kbId
}
</script>

<template>
  <div class="flex flex-wrap items-center gap-2">
    <!-- Dropdown trigger -->
    <div class="relative">
      <button
        @click="open = !open"
        class="flex items-center space-x-1.5 px-2.5 py-1.5 rounded-lg border border-border hover:border-gray-300 bg-surface-secondary text-sm transition-colors"
      >
        <svg class="w-3.5 h-3.5 text-gray-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 11H5m14 0a2 2 0 012 2v6a2 2 0 01-2 2H5a2 2 0 01-2-2v-6a2 2 0 012-2m14 0V9a2 2 0 00-2-2M5 11V9a2 2 0 012-2m0 0V5a2 2 0 012-2h6a2 2 0 012 2v2M7 7h10" />
        </svg>
        <span class="text-gray-700">Knowledge Base</span>
        <span
          v-if="modelValue.length > 0"
          class="bg-primary-100 text-primary-700 text-xs font-medium px-1.5 py-0.5 rounded-full"
        >
          {{ modelValue.length }}
        </span>
        <svg :class="['w-3.5 h-3.5 text-gray-400 chevron-rotate', open && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
        </svg>
      </button>

      <!-- Dropdown panel -->
      <Transition name="slide-fade">
      <div
        v-if="open"
        class="absolute top-full left-0 mt-1 w-64 bg-white rounded-lg shadow-elevated border border-border z-50 py-1 max-h-64 overflow-y-auto"
      >
        <div
          v-for="kb in knowledgeBases"
          :key="kb.id"
          @click="toggle(kb.id)"
          class="flex items-center px-3 py-2 hover:bg-gray-50 cursor-pointer"
        >
          <div
            :class="[
              'w-4 h-4 rounded border mr-2.5 flex items-center justify-center transition-colors shrink-0',
              modelValue.includes(kb.id)
                ? 'bg-primary-600 border-primary-600'
                : 'border-gray-300',
            ]"
          >
            <svg v-if="modelValue.includes(kb.id)" class="w-3 h-3 text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
            </svg>
          </div>
          <span class="text-sm text-gray-700 truncate">{{ kb.name }}</span>
          <span class="ml-auto text-xs text-gray-400 shrink-0">{{ kb.doc_count }} docs</span>
        </div>
        <div v-if="knowledgeBases.length === 0" class="px-3 py-4 text-sm text-gray-500 text-center">
          No knowledge bases available
        </div>
      </div>
      </Transition>

      <!-- Click-away backdrop -->
      <div v-if="open" @click="open = false" class="fixed inset-0 z-40" />
    </div>

    <!-- Selected KB pills -->
    <span
      v-for="kbId in modelValue"
      :key="kbId"
      class="inline-flex items-center bg-primary-50 text-primary-700 text-xs font-medium px-2 py-0.5 rounded-full"
    >
      {{ getName(kbId) }}
      <button @click.stop="remove(kbId)" class="ml-1 hover:text-primary-900">
        <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
        </svg>
      </button>
    </span>
  </div>
</template>
