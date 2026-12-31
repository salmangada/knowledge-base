<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ToolCall } from '../../types'
import { toolUseLabel } from './types'

/** Says whether an answer used tools and how often; opens to show what for. */
const props = defineProps<{ calls: ToolCall[] }>()

const open = ref(false)
const label = computed(() => toolUseLabel(props.calls))
</script>

<template>
  <div class="mt-2 text-xs">
    <component
      :is="calls.length ? 'button' : 'span'"
      :type="calls.length ? 'button' : undefined"
      :aria-expanded="calls.length ? open : undefined"
      :class="[
        'inline-flex items-center gap-1.5 rounded-full px-2 py-1 -ml-2',
        calls.length ? 'text-gray-600 hover:bg-surface-tertiary hover:text-gray-800' : 'text-gray-400',
      ]"
      @click="calls.length && (open = !open)"
    >
      <svg :class="['w-3.5 h-3.5', calls.length && 'text-primary-600']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-5.2-5.2M17 10.5a6.5 6.5 0 11-13 0 6.5 6.5 0 0113 0z" />
      </svg>
      <span>{{ label }}</span>
      <svg v-if="calls.length" :class="['w-3 h-3 chevron-rotate', open && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
      </svg>
    </component>
    <Transition name="slide-fade">
      <ol v-if="open && calls.length" class="mt-1 ml-1 border-l-2 border-primary-100 pl-3 space-y-1 text-gray-500">
        <li v-for="(c, i) in calls" :key="i">Looked up: {{ c.input }}</li>
      </ol>
    </Transition>
  </div>
</template>
