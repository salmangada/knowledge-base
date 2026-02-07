<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useDocumentStore } from '../stores/documents'
import { searchKnowledge } from '../api/chat'
import SearchResultCard from '../components/SearchResult.vue'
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
  <div class="max-w-4xl mx-auto px-4 py-8">
    <h2 class="text-2xl font-bold mb-6">Search Knowledge Base</h2>

    <!-- Search form -->
    <div class="bg-white rounded-lg shadow p-6 mb-6">
      <div class="mb-4">
        <label class="block text-sm font-medium text-gray-700 mb-2">Knowledge Bases</label>
        <select
          v-model="selectedKBs"
          multiple
          class="w-full border rounded-md px-3 py-2"
        >
          <option v-for="kb in docStore.knowledgeBases" :key="kb.id" :value="kb.id">
            {{ kb.name }} ({{ kb.doc_count }} docs)
          </option>
        </select>
      </div>

      <div class="flex space-x-3">
        <input
          v-model="query"
          @keyup.enter="doSearch"
          placeholder="Enter your search query..."
          class="flex-1 border rounded-md px-4 py-2 focus:outline-none focus:ring-2 focus:ring-blue-500"
        />
        <button
          @click="doSearch"
          :disabled="loading || !query.trim() || selectedKBs.length === 0"
          class="bg-blue-600 text-white px-6 py-2 rounded-md hover:bg-blue-700 disabled:opacity-50"
        >
          {{ loading ? 'Searching...' : 'Search' }}
        </button>
      </div>
    </div>

    <!-- Results -->
    <div v-if="results.length > 0" class="space-y-4">
      <h3 class="text-lg font-semibold">{{ results.length }} results found</h3>
      <SearchResultCard v-for="(result, idx) in results" :key="idx" :result="result" />
    </div>

    <div v-else-if="searched && !loading" class="text-center text-gray-500 py-8">
      No results found. Try a different query.
    </div>
  </div>
</template>
