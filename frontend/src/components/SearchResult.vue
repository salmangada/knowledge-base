<script setup lang="ts">
import type { SearchResult } from '../types'

defineProps<{
  result: SearchResult
}>()
</script>

<template>
  <div class="bg-white border border-border rounded-xl p-4 hover:shadow-card-hover hover:border-gray-300 transition-all">
    <div class="flex items-center justify-between mb-2.5">
      <span
        :class="[
          'text-xs font-medium px-2 py-0.5 rounded-full inline-flex items-center space-x-1',
          result.match_type === 'vector' ? 'bg-primary-50 text-primary-700' : 'bg-purple-50 text-purple-700',
        ]"
      >
        <svg v-if="result.match_type === 'vector'" class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 10V3L4 14h7v7l9-11h-7z" />
        </svg>
        <span>{{ result.match_type }}</span>
      </span>
      <div class="flex items-center space-x-2">
        <div class="w-16 h-1.5 rounded-full bg-gray-100 overflow-hidden">
          <div
            class="h-full rounded-full bg-primary-500"
            :style="{ width: `${Math.min(result.score * 100, 100)}%` }"
          />
        </div>
        <span class="text-xs font-mono text-gray-500">{{ result.score.toFixed(3) }}</span>
      </div>
    </div>
    <p class="text-sm text-gray-700 leading-relaxed whitespace-pre-wrap">{{ result.content }}</p>
    <div class="mt-2.5 flex items-center space-x-2 text-xs text-gray-400">
      <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
      </svg>
      <span>{{ result.document_id?.slice(0, 8) }}...</span>
      <span class="text-gray-300">&middot;</span>
      <span>Chunk {{ result.chunk_index }}</span>
    </div>
  </div>
</template>
