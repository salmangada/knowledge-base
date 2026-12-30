<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useDocumentStore } from '../stores/documents'
import { useSettingsStore } from '../stores/settings'
import { useAuthStore } from '../stores/auth'
import { errorMessage, useToastStore } from '../stores/toast'
import FileUpload from '../components/FileUpload.vue'
import DocumentRow from '../components/DocumentRow.vue'
import DocumentDrawer from '../components/DocumentDrawer.vue'
import CandidateProfiles from '../components/CandidateProfiles.vue'
import KnowledgeBaseFormModal, { type KBFormPayload } from '../components/KnowledgeBaseFormModal.vue'
import ConfirmDialog from '../components/ui/ConfirmDialog.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'
import type { Document, KnowledgeBase } from '../types'

const store = useDocumentStore()
const toast = useToastStore()
const settings = useSettingsStore()
const auth = useAuthStore()
const router = useRouter()

const sidebarOpen = ref(false)
const kbFilter = ref('')
const docFilter = ref('')
const statusFilter = ref<'all' | 'ready' | 'active' | 'failed'>('all')
const sortBy = ref<'newest' | 'name' | 'size'>('newest')
const viewing = ref<Document | null>(null)

// Modals
const kbForm = ref<{ open: boolean; kb: KnowledgeBase | null }>({ open: false, kb: null })
const confirmDoc = ref<Document | null>(null)
const confirmKB = ref<KnowledgeBase | null>(null)
const deleting = ref(false)

onMounted(async () => {
  if (auth.isAuthenticated) settings.fetch()
  await store.fetchKnowledgeBases()
  if (!store.selectedKB && store.knowledgeBases.length > 0) {
    store.selectKB(store.knowledgeBases[0])
  } else if (store.selectedKB) {
    store.refreshDocuments()
  }
})
onUnmounted(() => store.stopPolling())

// ---- Knowledge bases ---------------------------------------------------
const visibleKBs = computed(() => {
  const q = kbFilter.value.trim().toLowerCase()
  return q ? store.knowledgeBases.filter((kb) => kb.name.toLowerCase().includes(q)) : store.knowledgeBases
})

function selectKB(kb: KnowledgeBase) {
  if (store.selectedKB?.id !== kb.id) {
    docFilter.value = ''
    statusFilter.value = 'all'
    store.selectKB(kb)
  }
  sidebarOpen.value = false
}

async function submitKB(payload: KBFormPayload) {
  if (kbForm.value.kb) {
    await store.updateKnowledgeBase(kbForm.value.kb.id, { name: payload.name, description: payload.description })
    toast.success('Knowledge base updated')
  } else {
    const kb = await store.createKnowledgeBase(payload.name, payload.description, payload.type)
    store.selectKB(kb)
    toast.success('Knowledge base created', 'Add some documents to get started.')
  }
}

async function confirmDeleteKB() {
  const kb = confirmKB.value
  if (!kb) return
  deleting.value = true
  try {
    await store.deleteKnowledgeBase(kb.id)
    toast.success(`Deleted “${kb.name}”`)
    confirmKB.value = null
  } catch (err) {
    toast.error('Could not delete knowledge base', errorMessage(err))
  } finally {
    deleting.value = false
  }
}

function kbColor(kb: KnowledgeBase) {
  if (kb.type === 'resume') return 'from-amber-300 to-amber-500'
  const palette = ['from-primary-400 to-primary-600', 'from-sky-400 to-sky-600', 'from-violet-400 to-violet-600', 'from-rose-400 to-rose-500', 'from-teal-400 to-teal-600']
  let h = 0
  for (const c of kb.id) h = (h * 31 + c.charCodeAt(0)) >>> 0
  return palette[h % palette.length]
}

// ---- Documents ---------------------------------------------------------
const counts = computed(() => {
  const docs = store.documents
  return {
    all: docs.length,
    ready: docs.filter((d) => d.status === 'ready').length,
    active: docs.filter((d) => d.status === 'pending' || d.status === 'processing').length,
    failed: docs.filter((d) => d.status === 'failed').length,
    chunks: docs.reduce((n, d) => n + (d.chunk_count || 0), 0),
    bytes: docs.reduce((n, d) => n + (d.file_size || 0), 0),
  }
})

const embeddingReady = computed(() => !!settings.readiness?.embedding)
const waitingCount = computed(() => store.documents.filter((d) => d.status === 'awaiting_key').length)
const startingAll = ref(false)
async function startAll() {
  if (!store.selectedKB || startingAll.value) return
  startingAll.value = true
  try {
    await store.processPending(store.selectedKB.id)
  } finally {
    startingAll.value = false
  }
}

const visibleDocs = computed(() => {
  const q = docFilter.value.trim().toLowerCase()
  let docs = store.documents.filter((d) => {
    if (statusFilter.value === 'ready' && d.status !== 'ready') return false
    if (statusFilter.value === 'failed' && d.status !== 'failed') return false
    if (statusFilter.value === 'active' && d.status !== 'pending' && d.status !== 'processing') return false
    return !q || d.title.toLowerCase().includes(q) || d.file_name.toLowerCase().includes(q)
  })
  docs = [...docs]
  if (sortBy.value === 'name') docs.sort((a, b) => a.title.localeCompare(b.title))
  else if (sortBy.value === 'size') docs.sort((a, b) => b.file_size - a.file_size)
  else docs.sort((a, b) => +new Date(b.created_at) - +new Date(a.created_at))
  return docs
})

const statusTabs = computed(() => [
  { value: 'all' as const, label: 'All', count: counts.value.all },
  { value: 'ready' as const, label: 'Ready', count: counts.value.ready },
  { value: 'active' as const, label: 'Indexing', count: counts.value.active },
  { value: 'failed' as const, label: 'Failed', count: counts.value.failed },
])

function onUpload(files: File[]) {
  if (store.selectedKB) store.uploadFiles(store.selectedKB.id, files)
}

function onRejected(reasons: string[]) {
  toast.error(`${reasons.length} file${reasons.length === 1 ? '' : 's'} skipped`, reasons.slice(0, 3).join('\n'))
}

async function confirmDeleteDoc() {
  const doc = confirmDoc.value
  if (!doc) return
  deleting.value = true
  try {
    await store.removeDocument(doc.id)
    toast.success(`Deleted “${doc.title}”`)
    confirmDoc.value = null
  } catch (err) {
    toast.error('Could not delete document', errorMessage(err))
  } finally {
    deleting.value = false
  }
}

function formatBytes(bytes: number) {
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function startChat() {
  if (store.selectedKB) router.push({ path: '/chat', query: { kb: store.selectedKB.id } })
}
</script>

<template>
  <div class="flex h-[calc(100dvh-3.5rem)] bg-white">
    <!-- Mobile backdrop -->
    <Transition name="fade">
      <div v-if="sidebarOpen" @click="sidebarOpen = false" class="lg:hidden fixed inset-0 bg-black/20 backdrop-blur-sm z-40" />
    </Transition>

    <!-- Knowledge base sidebar -->
    <aside
      :class="[
        'w-72 bg-white border-r border-border flex flex-col shrink-0',
        'fixed inset-y-0 left-0 z-50 pt-14 lg:pt-0 lg:static lg:z-auto',
        'transition-transform duration-300 ease-out',
        sidebarOpen ? 'translate-x-0' : '-translate-x-full lg:translate-x-0',
      ]"
    >
      <div class="p-3 space-y-2.5">
        <div class="flex items-center justify-between px-1">
          <h2 class="text-sm font-semibold text-gray-900">Knowledge bases</h2>
          <span class="text-[11px] text-gray-400">{{ store.knowledgeBases.length }}</span>
        </div>
        <button
          type="button"
          @click="kbForm = { open: true, kb: null }"
          class="w-full flex items-center justify-center gap-2 rounded-xl bg-primary-600 px-4 py-2 text-sm font-medium text-white shadow-card hover:bg-primary-700"
        >
          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
          </svg>
          New knowledge base
        </button>
        <div v-if="store.knowledgeBases.length > 5" class="relative">
          <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
          </svg>
          <input
            v-model="kbFilter"
            placeholder="Find a knowledge base"
            class="w-full rounded-lg border border-border bg-surface-secondary pl-8 pr-2.5 py-1.5 text-xs outline-none focus:bg-white focus:border-primary-400"
          />
        </div>
      </div>

      <nav class="flex-1 overflow-y-auto scrollbar-thin px-2 pb-3">
        <TransitionGroup name="list-stagger" tag="div" class="space-y-0.5">
          <div
            v-for="kb in visibleKBs"
            :key="kb.id"
            role="button"
            tabindex="0"
            @click="selectKB(kb)"
            @keydown.enter="selectKB(kb)"
            :class="[
              'group relative flex items-center gap-3 rounded-xl px-2.5 py-2 cursor-pointer transition-colors',
              store.selectedKB?.id === kb.id ? 'bg-primary-50' : 'hover:bg-surface-secondary',
            ]"
          >
            <span :class="['w-8 h-8 shrink-0 rounded-lg bg-gradient-to-br text-white flex items-center justify-center text-xs font-semibold shadow-card', kbColor(kb)]">
              {{ kb.name.charAt(0).toUpperCase() }}
            </span>
            <span class="min-w-0 flex-1">
              <span class="flex items-center gap-1.5">
                <span :class="['truncate text-sm font-medium', store.selectedKB?.id === kb.id ? 'text-primary-800' : 'text-gray-800']">{{ kb.name }}</span>
                <span v-if="kb.type === 'resume'" class="shrink-0 rounded-full bg-amber-100 px-1.5 py-px text-[9px] font-semibold uppercase tracking-wide text-amber-700">Resume</span>
              </span>
              <span class="block text-[11px] text-gray-400">{{ kb.doc_count }} document{{ kb.doc_count === 1 ? '' : 's' }}</span>
            </span>
          </div>
        </TransitionGroup>

        <div v-if="store.knowledgeBases.length === 0" class="px-4 py-10 text-center">
          <p class="text-sm text-gray-500">No knowledge bases yet</p>
          <p class="mt-1 text-xs text-gray-400">Create one to start adding documents.</p>
        </div>
        <p v-else-if="visibleKBs.length === 0" class="px-3 py-8 text-center text-xs text-gray-400">No matches</p>
      </nav>
    </aside>

    <!-- Main -->
    <div class="flex-1 min-w-0 overflow-y-auto scrollbar-thin bg-gradient-to-b from-surface-secondary/60 to-white">
      <!-- Mobile bar -->
      <div class="lg:hidden sticky top-0 z-10 flex items-center gap-2 border-b border-border bg-white/90 px-3 py-2 backdrop-blur">
        <button
          type="button"
          @click="sidebarOpen = true"
          class="flex items-center gap-2 rounded-lg px-2 py-1.5 text-sm font-medium text-gray-700 hover:bg-surface-tertiary"
        >
          <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h10M4 18h16" />
          </svg>
          <span class="truncate max-w-[14rem]">{{ store.selectedKB?.name || 'Knowledge bases' }}</span>
        </button>
      </div>

      <div v-if="store.selectedKB" :key="store.selectedKB.id" class="mx-auto max-w-5xl px-4 sm:px-8 py-8 space-y-6 animate-msg-in">
        <!-- Header -->
        <header class="flex flex-col gap-4 sm:flex-row sm:items-start">
          <span :class="['hidden sm:flex w-14 h-14 shrink-0 rounded-2xl bg-gradient-to-br text-white items-center justify-center text-xl font-semibold shadow-elevated', kbColor(store.selectedKB)]">
            {{ store.selectedKB.name.charAt(0).toUpperCase() }}
          </span>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <h1 class="truncate text-2xl font-semibold tracking-tight text-gray-900">{{ store.selectedKB.name }}</h1>
              <span v-if="store.selectedKB.type === 'resume'" class="shrink-0 rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-700">Resume</span>
            </div>
            <p v-if="store.selectedKB.description" class="mt-1 text-sm text-gray-500">{{ store.selectedKB.description }}</p>
            <button
              v-else
              type="button"
              @click="kbForm = { open: true, kb: store.selectedKB }"
              class="mt-1 text-sm text-gray-400 hover:text-primary-700"
            >
              + Add a description
            </button>
          </div>
          <div class="flex shrink-0 items-center gap-2">
            <button
              type="button"
              @click="kbForm = { open: true, kb: store.selectedKB }"
              class="rounded-lg border border-border bg-white p-2 text-gray-500 hover:text-gray-900 hover:bg-surface-secondary"
              title="Edit knowledge base"
            >
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M16.862 4.487l1.687-1.688a1.875 1.875 0 112.652 2.652L10.582 16.07a4.5 4.5 0 01-1.897 1.13L6 18l.8-2.685a4.5 4.5 0 011.13-1.897l8.932-8.931z" />
              </svg>
            </button>
            <button
              type="button"
              @click="confirmKB = store.selectedKB"
              class="rounded-lg border border-border bg-white p-2 text-gray-500 hover:text-red-600 hover:border-red-200 hover:bg-red-50"
              title="Delete knowledge base"
            >
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
              </svg>
            </button>
            <BaseButton :disabled="counts.ready === 0" @click="startChat">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 12h.01M12 12h.01M16 12h.01M21 12c0 4.418-4.03 8-9 8a9.863 9.863 0 01-4.255-.949L3 20l1.395-3.72C3.512 15.042 3 13.574 3 12c0-4.418 4.03-8 9-8s9 3.582 9 8z" />
              </svg>
              Chat with it
            </BaseButton>
          </div>
        </header>

        <!-- Stats -->
        <div class="grid grid-cols-2 gap-3 md:grid-cols-4">
          <div v-for="(stat, i) in [
              { label: 'Documents', value: counts.all, sub: formatBytes(counts.bytes) },
              { label: 'Chunks indexed', value: counts.chunks.toLocaleString(), sub: 'searchable passages' },
              { label: 'Indexing', value: counts.active, sub: counts.active ? 'in progress…' : 'all caught up', live: counts.active > 0 },
              { label: 'Failed', value: counts.failed, sub: counts.failed ? 'need attention' : 'no errors', bad: counts.failed > 0 },
            ]"
            :key="stat.label"
            :style="{ animationDelay: `${i * 50}ms` }"
            class="animate-source-in rounded-xl border border-border bg-white p-4"
          >
            <p class="text-xs font-medium text-gray-500">{{ stat.label }}</p>
            <p :class="['mt-1 text-2xl font-semibold tabular-nums', stat.bad ? 'text-red-600' : 'text-gray-900']">
              {{ stat.value }}
            </p>
            <p class="mt-0.5 flex items-center gap-1.5 text-[11px] text-gray-400">
              <span v-if="stat.live" class="w-1.5 h-1.5 rounded-full bg-amber-500 animate-pulse" />
              {{ stat.sub }}
            </p>
          </div>
        </div>

        <!-- Documents waiting for an embedding key -->
        <div
          v-if="waitingCount > 0"
          class="flex items-center justify-between gap-3 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800"
        >
          <span v-if="!embeddingReady">
            {{ waitingCount }} document{{ waitingCount === 1 ? '' : 's' }} waiting for an embedding key
          </span>
          <span v-else>{{ waitingCount }} document{{ waitingCount === 1 ? '' : 's' }} waiting</span>
          <router-link
            v-if="!embeddingReady"
            to="/settings#embeddings"
            class="shrink-0 font-medium text-amber-900 underline hover:no-underline"
          >
            Add key
          </router-link>
          <BaseButton v-else :disabled="startingAll" @click="startAll">Start processing</BaseButton>
        </div>

        <CandidateProfiles v-if="store.selectedKB.type === 'resume' && store.profiles.length" :profiles="store.profiles" />

        <!-- Upload -->
        <div class="space-y-2">
          <FileUpload :compact="store.documents.length > 0" @upload="onUpload" @rejected="onRejected" />
          <TransitionGroup name="list-stagger" tag="div" class="space-y-2">
            <div
              v-for="u in store.uploads"
              :key="u.id"
              :class="['flex items-center gap-3 rounded-xl border bg-white px-4 py-2.5', u.status === 'error' ? 'border-red-200' : 'border-border']"
            >
              <span
                :class="[
                  'w-7 h-7 shrink-0 rounded-lg flex items-center justify-center',
                  u.status === 'error' ? 'bg-red-50 text-red-600' : u.status === 'done' ? 'bg-primary-100 text-primary-700' : 'bg-sky-50 text-sky-600',
                ]"
              >
                <svg v-if="u.status === 'done'" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
                </svg>
                <svg v-else-if="u.status === 'error'" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M12 8v4m0 4h.01" />
                </svg>
                <BaseSpinner v-else size="sm" />
              </span>
              <div class="min-w-0 flex-1">
                <div class="flex items-center justify-between gap-2 text-sm">
                  <span class="truncate text-gray-800">{{ u.name }}</span>
                  <span class="shrink-0 text-xs text-gray-400 tabular-nums">
                    {{ u.status === 'error' ? 'Failed' : u.status === 'done' ? 'Uploaded' : `${Math.round(u.progress * 100)}%` }}
                  </span>
                </div>
                <p v-if="u.error" class="text-xs text-red-600">{{ u.error }}</p>
                <div v-else class="mt-1.5 h-1 overflow-hidden rounded-full bg-surface-tertiary">
                  <div class="h-full rounded-full bg-primary-500 transition-all duration-300" :style="{ width: `${u.progress * 100}%` }" />
                </div>
              </div>
              <button
                v-if="u.status === 'error'"
                type="button"
                @click="store.removeUpload(u.id)"
                class="shrink-0 rounded p-1 text-gray-400 hover:text-gray-700"
                aria-label="Dismiss"
              >
                <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
                </svg>
              </button>
            </div>
          </TransitionGroup>
        </div>

        <!-- Documents -->
        <section v-if="store.documents.length > 0 || store.loading">
          <div class="mb-3 flex flex-col gap-2 sm:flex-row sm:items-center">
            <div class="inline-flex rounded-lg bg-surface-tertiary p-0.5 self-start">
              <button
                v-for="tab in statusTabs"
                :key="tab.value"
                type="button"
                @click="statusFilter = tab.value"
                :class="[
                  'flex items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-medium transition-all',
                  statusFilter === tab.value ? 'bg-white text-gray-900 shadow-card' : 'text-gray-500 hover:text-gray-800',
                ]"
              >
                {{ tab.label }}
                <span :class="['tabular-nums', statusFilter === tab.value ? 'text-primary-700' : 'text-gray-400']">{{ tab.count }}</span>
              </button>
            </div>
            <div class="flex flex-1 items-center gap-2 sm:justify-end">
              <div class="relative flex-1 sm:max-w-xs">
                <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
                </svg>
                <input
                  v-model="docFilter"
                  placeholder="Search documents"
                  class="w-full rounded-lg border border-border bg-white py-1.5 pl-8 pr-2.5 text-sm outline-none focus:border-primary-400 focus:ring-2 focus:ring-primary-500/10"
                />
              </div>
              <select
                v-model="sortBy"
                class="rounded-lg border border-border bg-white px-2 py-1.5 text-xs text-gray-600 outline-none focus:border-primary-400"
                aria-label="Sort documents"
              >
                <option value="newest">Newest</option>
                <option value="name">Name</option>
                <option value="size">Largest</option>
              </select>
            </div>
          </div>

          <div v-if="store.loading && store.documents.length === 0" class="space-y-2">
            <div v-for="i in 3" :key="i" class="flex items-center gap-3 rounded-xl border border-border bg-white px-4 py-3">
              <div class="skeleton-line w-10 h-10 !rounded-xl" />
              <div class="flex-1 space-y-2">
                <div class="skeleton-line h-3 w-1/3" />
                <div class="skeleton-line h-2.5 w-1/2" />
              </div>
            </div>
          </div>

          <TransitionGroup v-else name="list-stagger" tag="div" class="space-y-2">
            <DocumentRow
              v-for="doc in visibleDocs"
              :key="doc.id"
              :document="doc"
              :embedding-ready="embeddingReady"
              :busy="store.processingIds.includes(doc.id)"
              @process="store.process(doc.id)"
              @pause="store.pause(doc.id)"
              @open="viewing = doc"
              @delete="confirmDoc = doc"
            />
          </TransitionGroup>

          <p v-if="!store.loading && visibleDocs.length === 0" class="py-10 text-center text-sm text-gray-500">
            No documents match your filters.
            <button type="button" class="text-primary-700 hover:underline" @click="docFilter = ''; statusFilter = 'all'">Clear filters</button>
          </p>
          <p v-if="store.totalDocs > store.documents.length" class="mt-3 text-center text-xs text-gray-400">
            Showing {{ store.documents.length }} of {{ store.totalDocs }} documents
          </p>
        </section>
      </div>

      <!-- No knowledge base at all -->
      <div v-else class="mx-auto max-w-md px-6 pt-24 text-center animate-msg-in">
        <div class="mx-auto mb-5 w-16 h-16 rounded-2xl bg-gradient-to-br from-primary-500 to-primary-700 text-white flex items-center justify-center shadow-elevated">
          <svg class="w-8 h-8" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.6" d="M20.25 6.375c0 2.278-3.694 4.125-8.25 4.125S3.75 8.653 3.75 6.375m16.5 0c0-2.278-3.694-4.125-8.25-4.125S3.75 4.097 3.75 6.375m16.5 0v11.25c0 2.278-3.694 4.125-8.25 4.125s-8.25-1.847-8.25-4.125V6.375m16.5 5.625c0 2.278-3.694 4.125-8.25 4.125s-8.25-1.847-8.25-4.125" />
          </svg>
        </div>
        <h1 class="text-xl font-semibold text-gray-900">Build your first knowledge base</h1>
        <p class="mt-2 text-sm text-gray-500">Group related documents together, then chat with them and get cited answers.</p>
        <div class="mt-6">
          <BaseButton @click="kbForm = { open: true, kb: null }">Create a knowledge base</BaseButton>
        </div>
      </div>
    </div>

    <DocumentDrawer :document="viewing" @close="viewing = null" />

    <KnowledgeBaseFormModal
      :open="kbForm.open"
      :kb="kbForm.kb"
      :submit="submitKB"
      @close="kbForm.open = false"
    />

    <ConfirmDialog
      :open="!!confirmDoc"
      title="Delete document?"
      :description="confirmDoc ? `“${confirmDoc.title}” and its indexed chunks will be removed.` : ''"
      :loading="deleting"
      @close="confirmDoc = null"
      @confirm="confirmDeleteDoc"
    />

    <ConfirmDialog
      :open="!!confirmKB"
      title="Delete knowledge base?"
      :description="confirmKB ? `“${confirmKB.name}” and all its documents will be deleted, with their files, chunks and vectors. This can't be undone.` : ''"
      confirm-label="Delete knowledge base"
      :loading="deleting"
      @close="confirmKB = null"
      @confirm="confirmDeleteKB"
    />
  </div>
</template>
