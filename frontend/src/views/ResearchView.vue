<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useResearchStore } from '../stores/research'
import ChatWorkspace from '../components/chat/ChatWorkspace.vue'
import { listSearchProviders } from '../api/research'
import PillDropdown, { type PillOption } from '../components/chat/PillDropdown.vue'

const store = useResearchStore()

const provider = ref('')
const model = ref('')
const searchProvider = ref('')

const engines = ref<{ id: string; name: string }[]>([])
const enginesLoaded = ref(false)

const searchProviders = computed<PillOption[]>(() => [
  { value: '', label: 'Auto', description: 'Server default search engine' },
  ...engines.value.map((e) => ({ value: e.id, label: e.name })),
])

onMounted(async () => {
  try {
    engines.value = await listSearchProviders()
  } catch {
    engines.value = []
  } finally {
    enginesLoaded.value = true
  }
})

const suggestions = [
  { icon: '⚡', text: 'What changed in the latest stable Go release?' },
  { icon: '📊', text: 'Compare Qdrant, Weaviate and pgvector for RAG' },
  { icon: '🧠', text: 'Explain reciprocal rank fusion with an example' },
  { icon: '🔭', text: 'What are the newest techniques for reducing LLM hallucinations?' },
]

function send(text: string) {
  store.send(text, { provider: provider.value, model: model.value, searchProvider: searchProvider.value })
}

const blockedReason = computed(() => {
  if (enginesLoaded.value && engines.value.length === 0) return "Web search isn't configured on this server"
  return store.busy && !store.streaming ? 'Another research thread is still running…' : undefined
})
</script>

<template>
  <ChatWorkspace
    heading="Research"
    :sessions="store.sessions"
    :current-id="store.currentId"
    :title="store.currentSession?.title || 'New research'"
    :messages="store.messages"
    :streaming="store.streaming"
    :blocked-reason="blockedReason"
    placeholder="Ask a research question…"
    v-model:provider="provider"
    v-model:model="model"
    @new="store.startNew()"
    @select="store.select"
    @rename="store.rename"
    @delete="store.remove"
    @send="send"
    @stop="store.stop()"
  >
    <template #header-extra>
      <span class="hidden md:inline-flex items-center gap-1.5 rounded-full bg-sky-50 px-2.5 py-1 text-[11px] font-medium text-sky-700">
        <span class="relative flex w-1.5 h-1.5">
          <span class="absolute inline-flex h-full w-full rounded-full bg-sky-400 opacity-75 animate-ping" />
          <span class="relative inline-flex w-1.5 h-1.5 rounded-full bg-sky-500" />
        </span>
        Live web
      </span>
    </template>

    <template #tools>
      <PillDropdown v-model="searchProvider" :options="searchProviders" heading="Search engine" prefix="Web">
        <template #icon>
          <svg class="w-3.5 h-3.5 text-sky-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 12a9 9 0 01-9 9m9-9a9 9 0 00-9-9m9 9H3m9 9a9 9 0 01-9-9m9 9c1.657 0 3-4.03 3-9s-1.343-9-3-9m0 18c-1.657 0-3-4.03-3-9s1.343-9 3-9" />
          </svg>
        </template>
      </PillDropdown>
    </template>

    <template #empty="{ ask }">
      <div class="pt-8 sm:pt-14 text-center">
        <!-- Animated globe -->
        <div class="relative mx-auto mb-6 w-24 h-24 animate-msg-in">
          <div class="absolute inset-0 rounded-full bg-gradient-to-br from-sky-400/20 to-primary-500/20 blur-xl" />
          <div class="absolute inset-0 rounded-full border border-dashed border-sky-300 animate-orbit" />
          <div class="absolute inset-3 rounded-full border border-primary-200 animate-orbit" style="animation-direction: reverse; animation-duration: 5s" />
          <span class="absolute top-0 left-1/2 -ml-1 w-2 h-2 rounded-full bg-sky-500 shadow" />
          <div class="absolute inset-6 rounded-full bg-gradient-to-br from-sky-500 to-primary-600 text-white flex items-center justify-center shadow-elevated">
            <svg class="w-6 h-6" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M21 12a9 9 0 01-9 9m9-9a9 9 0 00-9-9m9 9H3m9 9a9 9 0 01-9-9m9 9c1.657 0 3-4.03 3-9s-1.343-9-3-9m0 18c-1.657 0-3-4.03-3-9s1.343-9 3-9" />
            </svg>
          </div>
        </div>
        <h2 class="text-xl font-semibold text-gray-900 animate-msg-in" style="animation-delay: 60ms">Research anything on the web</h2>
        <p class="mt-1.5 text-sm text-gray-500 animate-msg-in" style="animation-delay: 120ms">
          Searches live sources, reads them, and writes a cited answer. Each thread keeps its own context for follow-ups.
        </p>
        <div class="mt-8 grid gap-2 sm:grid-cols-2 text-left">
          <button
            v-for="(s, i) in suggestions"
            :key="s.text"
            type="button"
            @click="ask(s.text)"
            :style="{ animationDelay: `${180 + i * 70}ms` }"
            class="animate-source-in group flex items-start gap-3 rounded-xl border border-border bg-white p-3 text-sm text-gray-700 hover:border-sky-300 hover:shadow-card-hover hover-lift"
          >
            <span class="text-base leading-none mt-0.5">{{ s.icon }}</span>
            <span class="flex-1">{{ s.text }}</span>
            <svg class="w-4 h-4 text-gray-300 group-hover:text-sky-500 transition-colors shrink-0 mt-0.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 7l5 5m0 0l-5 5m5-5H6" />
            </svg>
          </button>
        </div>
      </div>
    </template>
  </ChatWorkspace>
</template>
