<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { getDocumentChunks } from '../api/documents'
import MarkdownContent from './chat/MarkdownContent.vue'
import BaseSpinner from './ui/BaseSpinner.vue'
import type { Chunk, Document } from '../types'

const props = defineProps<{ document: Document | null }>()
const emit = defineEmits<{ close: [] }>()

const chunks = ref<Chunk[]>([])
const loading = ref(false)
const view = ref<'document' | 'chunks'>('document')
const filter = ref('')
const copiedId = ref<string | null>(null)

interface ChunkMeta {
  page?: number
  section?: string
  questions?: string[]
}

function meta(chunk: Chunk): ChunkMeta {
  try {
    const parsed = JSON.parse(chunk.metadata || '{}')
    return {
      page: parsed.page,
      section: typeof parsed.section === 'string' ? parsed.section : undefined,
      questions: Array.isArray(parsed.questions) ? parsed.questions : undefined,
    }
  } catch {
    return {}
  }
}

watch(
  () => props.document?.id,
  async (id) => {
    chunks.value = []
    filter.value = ''
    view.value = 'document'
    if (!id) return
    loading.value = true
    try {
      const { data } = await getDocumentChunks(id)
      if (props.document?.id !== id) return
      chunks.value = (data.chunks || []).sort((a, b) => a.chunk_index - b.chunk_index)
    } catch (err) {
      console.error('Failed to fetch chunks:', err)
    } finally {
      loading.value = false
    }
  },
  { immediate: true }
)

const fullText = computed(() => chunks.value.map((c) => c.content).join('\n\n'))
const filtered = computed(() => {
  const q = filter.value.trim().toLowerCase()
  if (!q) return chunks.value
  return chunks.value.filter(
    (c) => c.content.toLowerCase().includes(q) || (meta(c).section || '').toLowerCase().includes(q)
  )
})
const totalTokens = computed(() => chunks.value.reduce((n, c) => n + (c.token_count || 0), 0))

async function copyChunk(c: Chunk) {
  try {
    await navigator.clipboard.writeText(c.content)
    copiedId.value = c.id
    setTimeout(() => (copiedId.value = null), 1400)
  } catch {
    // clipboard unavailable
  }
}

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.document) emit('close')
}
document.addEventListener('keydown', onKey)
onBeforeUnmount(() => document.removeEventListener('keydown', onKey))
</script>

<template>
  <Teleport to="body">
    <Transition name="fade">
      <div v-if="document" class="fixed inset-0 z-[55] bg-gray-900/20 backdrop-blur-sm" @click="emit('close')" />
    </Transition>
    <Transition name="drawer">
      <aside
        v-if="document"
        class="fixed inset-y-0 right-0 z-[56] flex w-full flex-col bg-white shadow-elevated sm:w-[560px] lg:w-[640px] border-l border-border"
        role="dialog"
        aria-modal="true"
      >
        <!-- Header -->
        <div class="shrink-0 border-b border-border px-5 pt-4 pb-3">
          <div class="flex items-start gap-3">
            <div class="min-w-0 flex-1">
              <h3 class="truncate text-base font-semibold text-gray-900">{{ document.title }}</h3>
              <div class="mt-1 flex flex-wrap items-center gap-1.5 text-xs text-gray-500">
                <span class="truncate max-w-[16rem]">{{ document.file_name }}</span>
                <span class="text-gray-300">·</span>
                <span>{{ chunks.length || document.chunk_count }} chunk{{ (chunks.length || document.chunk_count) === 1 ? '' : 's' }}</span>
                <template v-if="totalTokens">
                  <span class="text-gray-300">·</span>
                  <span>~{{ totalTokens.toLocaleString() }} tokens</span>
                </template>
              </div>
            </div>
            <button
              type="button"
              @click="emit('close')"
              class="shrink-0 rounded-lg p-1.5 text-gray-400 hover:bg-surface-tertiary hover:text-gray-700"
              aria-label="Close"
            >
              <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
              </svg>
            </button>
          </div>

          <div class="mt-3 flex items-center gap-2">
            <div class="inline-flex rounded-lg bg-surface-tertiary p-0.5">
              <button
                v-for="v in (['document', 'chunks'] as const)"
                :key="v"
                type="button"
                @click="view = v"
                :class="[
                  'rounded-md px-3 py-1 text-xs font-medium capitalize transition-all',
                  view === v ? 'bg-white text-gray-900 shadow-card' : 'text-gray-500 hover:text-gray-800',
                ]"
              >
                {{ v === 'document' ? 'Reader' : 'Chunks' }}
              </button>
            </div>
            <div v-if="view === 'chunks'" class="relative flex-1">
              <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
              </svg>
              <input
                v-model="filter"
                placeholder="Filter chunks"
                class="w-full rounded-lg border border-border bg-surface-secondary py-1.5 pl-8 pr-2.5 text-xs outline-none focus:border-primary-400 focus:bg-white"
              />
            </div>
          </div>
        </div>

        <!-- Body -->
        <div class="flex-1 overflow-y-auto scrollbar-thin">
          <div v-if="loading" class="flex flex-col items-center justify-center gap-3 py-24">
            <BaseSpinner size="lg" />
            <p class="text-sm text-gray-500">Loading content…</p>
          </div>

          <div v-else-if="chunks.length === 0" class="py-24 text-center text-sm text-gray-500">
            No content was extracted from this document.
          </div>

          <div v-else-if="view === 'document'" class="px-6 py-6 sm:px-8">
            <MarkdownContent :content="fullText" />
          </div>

          <div v-else class="space-y-3 p-4">
            <p v-if="filter && filtered.length === 0" class="py-12 text-center text-sm text-gray-500">No chunks match “{{ filter }}”.</p>
            <article
              v-for="(chunk, i) in filtered"
              :key="chunk.id"
              :style="{ animationDelay: `${Math.min(i, 10) * 30}ms` }"
              class="animate-source-in group rounded-xl border border-border bg-white p-4 hover:border-primary-200"
            >
              <header class="mb-2 flex items-center gap-2">
                <span class="rounded-md bg-primary-50 px-1.5 py-0.5 font-mono text-[11px] font-semibold text-primary-700">#{{ chunk.chunk_index }}</span>
                <span v-if="meta(chunk).page" class="rounded-md bg-surface-tertiary px-1.5 py-0.5 text-[11px] text-gray-600">Page {{ meta(chunk).page }}</span>
                <span v-if="meta(chunk).section" class="truncate text-xs text-gray-500">{{ meta(chunk).section }}</span>
                <span class="ml-auto shrink-0 text-[11px] text-gray-400">{{ chunk.token_count }} tokens</span>
                <button
                  type="button"
                  @click="copyChunk(chunk)"
                  class="shrink-0 rounded-md p-1 text-gray-400 opacity-0 hover:bg-surface-tertiary hover:text-gray-700 group-hover:opacity-100"
                  :title="copiedId === chunk.id ? 'Copied' : 'Copy chunk'"
                >
                  <svg v-if="copiedId !== chunk.id" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <rect x="9" y="9" width="11" height="11" rx="2" stroke-width="2" />
                    <path stroke-width="2" d="M5 15V5a2 2 0 012-2h10" />
                  </svg>
                  <svg v-else class="w-3.5 h-3.5 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" />
                  </svg>
                </button>
              </header>
              <p class="whitespace-pre-wrap text-sm leading-relaxed text-gray-700">{{ chunk.content }}</p>
              <details v-if="meta(chunk).questions?.length" class="mt-3 group/q">
                <summary class="cursor-pointer select-none text-xs font-medium text-primary-700 hover:text-primary-800">
                  {{ meta(chunk).questions!.length }} generated questions
                </summary>
                <ul class="mt-2 space-y-1 border-l-2 border-primary-100 pl-3">
                  <li v-for="q in meta(chunk).questions" :key="q" class="text-xs text-gray-600">{{ q }}</li>
                </ul>
              </details>
            </article>
          </div>
        </div>
      </aside>
    </Transition>
  </Teleport>
</template>
