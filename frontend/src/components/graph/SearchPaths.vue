<script setup lang="ts">
import type { Evidence, PathStep } from '../../types/graph'
import { place } from './words'

defineProps<{ paths: PathStep[][] }>()
const emit = defineEmits<{ open: [source: Evidence] }>()
</script>

<template>
  <ol class="space-y-3">
    <li v-for="(steps, i) in paths" :key="i" class="rounded-2xl border border-border bg-white p-4">
      <ol class="space-y-2.5">
        <li v-for="s in steps" :key="s.source.fact_id" class="border-l-2 border-primary-200 pl-3">
          <p class="text-sm text-gray-600">
            <router-link :to="`/graph/things/${s.from.id}`" class="font-semibold text-gray-900 hover:text-primary-700">{{ s.from.name }}</router-link>
            {{ s.label }}
            <router-link :to="`/graph/things/${s.to.id}`" class="font-semibold text-gray-900 hover:text-primary-700">{{ s.to.name }}</router-link>
            <span v-if="s.source.dates" class="text-xs text-gray-400"> · {{ s.source.dates }}</span>
          </p>
          <button type="button" class="mt-0.5 flex w-full min-w-0 items-baseline gap-2 text-left text-xs text-gray-500 hover:text-gray-900" title="Open the file at this sentence" @click="emit('open', s.source)">
            <span class="truncate">“{{ s.source.quote }}”</span>
            <span class="ml-auto max-w-[40%] shrink-0 truncate text-[11px] text-primary-700">{{ place(s.source) }}</span>
          </button>
        </li>
      </ol>
    </li>
  </ol>
</template>
