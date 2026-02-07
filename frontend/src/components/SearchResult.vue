<script setup lang="ts">
import type { SearchResult } from '../types'

defineProps<{
  result: SearchResult
}>()
</script>

<template>
  <div class="bg-white border rounded-lg p-4 hover:shadow-sm transition-shadow">
    <div class="flex justify-between items-start mb-2">
      <span class="text-xs font-medium px-2 py-1 rounded-full"
        :class="result.match_type === 'vector' ? 'bg-blue-100 text-blue-700' : 'bg-purple-100 text-purple-700'"
      >
        {{ result.match_type }}
      </span>
      <span class="text-sm font-semibold text-gray-700">
        Score: {{ result.score.toFixed(3) }}
      </span>
    </div>
    <p class="text-sm text-gray-800 whitespace-pre-wrap">{{ result.content }}</p>
    <div class="mt-2 text-xs text-gray-400">
      Document: {{ result.document_id?.slice(0, 8) }}... &middot;
      Chunk: {{ result.chunk_index }}
    </div>
  </div>
</template>
