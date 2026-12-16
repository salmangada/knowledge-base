<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useDocumentStore } from '../stores/documents'
import { searchKnowledge } from '../api/chat'
import SearchResultCard from '../components/SearchResult.vue'
import KBSelector from '../components/KBSelector.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseEmptyState from '../components/ui/BaseEmptyState.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'
import type { SearchResult } from '../types'

const docStore = useDocumentStore()
const query = ref('')
const selectedKBs = ref<string[]>([])
const results = ref<SearchResult[]>([])
const loading = ref(false)
const searched = ref(false)

onMounted(() => {
  docStore.fetchKnowledgeBases()
})

async function doSearch() {
  if (!query.value.trim() || selectedKBs.value.length === 0) return

  loading.value = true
  searched.value = true
  try {
    const { data } = await searchKnowledge(query.value, selectedKBs.value)
    results.value = data.results || []
  } catch {
    results.value = []
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="max-w-3xl mx-auto px-4 sm:px-6 py-8">
    <div class="mb-8">
      <h2 class="text-xl font-semibold text-gray-900">Search your knowledge</h2>
      <p class="text-sm text-gray-500 mt-1">Find specific content across your documents</p>
    </div>

    <BaseCard class="p-5 mb-8">
      <div class="mb-4">
        <label class="block text-xs font-semibold text-gray-500 uppercase tracking-wider mb-2">
          Knowledge Bases
        </label>
        <KBSelector v-model="selectedKBs" :knowledge-bases="docStore.knowledgeBases" />
      </div>

      <div class="flex gap-2">
        <div class="relative flex-1">
          <svg class="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
          </svg>
          <input
            v-model="query"
            @keyup.enter="doSearch"
            placeholder="Search your documents..."
            class="w-full pl-10 pr-4 py-2.5 border border-border rounded-lg text-sm bg-surface-secondary focus:bg-white focus:border-primary-500 focus:ring-2 focus:ring-primary-500/20 outline-none transition-all"
          />
        </div>
        <BaseButton :disabled="loading || !query.trim() || selectedKBs.length === 0" @click="doSearch">
          <span v-if="loading" class="flex items-center gap-1.5">
            <BaseSpinner size="sm" class="text-white" />
            Searching
          </span>
          <span v-else>Search</span>
        </BaseButton>
      </div>
    </BaseCard>

    <div v-if="loading" class="flex justify-center py-16">
      <BaseSpinner size="lg" />
    </div>

    <div v-else-if="results.length > 0">
      <div class="flex items-center justify-between mb-4">
        <h3 class="text-sm font-semibold text-gray-500 uppercase tracking-wider">
          {{ results.length }} result{{ results.length === 1 ? '' : 's' }}
        </h3>
      </div>
      <div class="space-y-3">
        <SearchResultCard v-for="(result, idx) in results" :key="idx" :result="result" />
      </div>
    </div>

    <BaseEmptyState
      v-else-if="searched"
      title="No results found"
      description="Try adjusting your query or selecting different knowledge bases"
    >
      <template #icon>
        <svg class="w-7 h-7" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
        </svg>
      </template>
    </BaseEmptyState>
  </div>
</template>
