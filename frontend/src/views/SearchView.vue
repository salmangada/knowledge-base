<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useDocumentStore } from '../stores/documents'
import { searchKnowledge } from '../api/chat'
import SearchResultCard from '../components/SearchResult.vue'
import KBSelector from '../components/KBSelector.vue'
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
  } catch (err: any) {
    console.error('Search failed:', err)
    results.value = []
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="max-w-3xl mx-auto px-4 sm:px-6 py-8">
    <div class="mb-8">
      <h2 class="text-xl font-semibold text-gray-900">Search Knowledge Base</h2>
      <p class="text-sm text-gray-500 mt-1">Find specific content across your documents</p>
    </div>

    <!-- Search form -->
    <div class="bg-white rounded-xl shadow-card border border-border p-5 mb-8">
      <div class="mb-4">
        <label class="block text-xs font-semibold text-gray-500 uppercase tracking-wider mb-2">Knowledge Bases</label>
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
        <button
          @click="doSearch"
          :disabled="loading || !query.trim() || selectedKBs.length === 0"
          class="bg-primary-600 text-white px-5 py-2.5 rounded-lg text-sm font-medium hover:bg-primary-700 disabled:opacity-40 disabled:cursor-not-allowed transition-colors shrink-0"
        >
          <span v-if="loading" class="flex items-center space-x-1.5">
            <svg class="animate-spin h-4 w-4" fill="none" viewBox="0 0 24 24">
              <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
              <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
            </svg>
            <span>Searching</span>
          </span>
          <span v-else>Search</span>
        </button>
      </div>
    </div>

    <!-- Results -->
    <div v-if="results.length > 0">
      <div class="flex items-center justify-between mb-4">
        <h3 class="text-sm font-semibold text-gray-500 uppercase tracking-wider">
          {{ results.length }} results
        </h3>
      </div>
      <div class="space-y-3">
        <SearchResultCard v-for="(result, idx) in results" :key="idx" :result="result" />
      </div>
    </div>

    <!-- No results -->
    <div v-else-if="searched && !loading" class="text-center py-16">
      <div class="w-12 h-12 mx-auto mb-4 rounded-full bg-gray-100 flex items-center justify-center">
        <svg class="w-6 h-6 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
        </svg>
      </div>
      <p class="text-sm font-medium text-gray-900">No results found</p>
      <p class="text-sm text-gray-500 mt-1">Try adjusting your search query</p>
    </div>
  </div>
</template>
