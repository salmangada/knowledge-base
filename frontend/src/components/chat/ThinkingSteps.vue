<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ChatStep } from './types'

const props = defineProps<{
  steps: ChatStep[]
  /** True once answer text has started arriving. */
  answering: boolean
}>()

const expanded = ref(false)
const working = computed(() => props.steps.some((s) => s.status === 'active') && !props.answering)
const current = computed(() => props.steps.find((s) => s.status === 'active'))
</script>

<template>
  <div class="mb-3">
    <!-- Live timeline while the pipeline runs -->
    <TransitionGroup v-if="working" tag="ol" name="list-stagger" class="space-y-2">
      <li v-for="(step, i) in steps" :key="step.label + i" class="flex items-center gap-2.5 text-sm">
        <span
          v-if="step.status === 'done'"
          class="w-5 h-5 rounded-full bg-primary-100 text-primary-700 flex items-center justify-center shrink-0"
        >
          <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
          </svg>
        </span>
        <span v-else class="relative w-5 h-5 flex items-center justify-center shrink-0">
          <span class="absolute inset-0 rounded-full border-2 border-primary-200 border-t-primary-600 animate-spin" />
          <span class="w-1.5 h-1.5 rounded-full bg-primary-600 animate-pulse-ring" />
        </span>
        <span :class="step.status === 'done' ? 'text-gray-500' : 'shimmer-text font-medium'">{{ step.label }}</span>
      </li>
    </TransitionGroup>

    <!-- Compact summary once the answer is streaming / finished -->
    <div v-else-if="steps.length > 0">
      <button
        type="button"
        @click="expanded = !expanded"
        class="inline-flex items-center gap-1.5 text-xs text-gray-500 hover:text-gray-700 rounded-full px-2 py-1 -ml-2 hover:bg-surface-tertiary"
      >
        <svg class="w-3.5 h-3.5 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />
        </svg>
        <span>{{ current && !answering ? current.label : `Completed ${steps.length} step${steps.length === 1 ? '' : 's'}` }}</span>
        <svg :class="['w-3 h-3 chevron-rotate', expanded && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
        </svg>
      </button>
      <Transition name="slide-fade">
        <ol v-if="expanded" class="mt-1.5 ml-1 border-l-2 border-primary-100 pl-3 space-y-1">
          <li v-for="(step, i) in steps" :key="i" class="text-xs text-gray-500">{{ step.label }}</li>
        </ol>
      </Transition>
    </div>
  </div>
</template>
