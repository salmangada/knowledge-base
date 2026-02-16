<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useDocumentStore } from '../stores/documents'
import { getDocumentChunks } from '../api/documents'
import { marked } from 'marked'
import FileUpload from '../components/FileUpload.vue'
import DocumentCard from '../components/DocumentCard.vue'
import type { Document, Chunk } from '../types'

const store = useDocumentStore()
const showCreateKB = ref(false)
const kbName = ref('')
const kbDescription = ref('')
const sidebarOpen = ref(false)

// Content drawer state
const drawerOpen = ref(false)
const drawerDoc = ref<Document | null>(null)
const drawerChunks = ref<Chunk[]>([])
const drawerLoading = ref(false)

onMounted(() => {
  store.fetchKnowledgeBases()
})

onUnmounted(() => {
  if (pollInterval) {
    clearInterval(pollInterval)
    pollInterval = null
  }
})

async function createKB() {
  if (!kbName.value.trim()) return
  await store.createKnowledgeBase(kbName.value, kbDescription.value)
  kbName.value = ''
  kbDescription.value = ''
  showCreateKB.value = false
}

async function handleUpload(files: File[]) {
  if (!store.selectedKB) return
  for (const file of files) {
    try {
      await store.uploadDocument(store.selectedKB.id, file)
    } catch (err: any) {
      console.error('Upload failed:', err)
    }
  }
}

// Poll for document status updates
let pollInterval: ReturnType<typeof setInterval> | null = null

function startPolling() {
  if (pollInterval) return
  pollInterval = setInterval(() => {
    const hasPending = store.documents.some(
      (d) => d.status === 'pending' || d.status === 'processing'
    )
    if (hasPending) {
      store.refreshDocuments()
    } else if (pollInterval) {
      clearInterval(pollInterval)
      pollInterval = null
    }
  }, 3000)
}

function onKBSelected(kb: any) {
  store.selectKB(kb)
  sidebarOpen.value = false
  closeDrawer()
  startPolling()
}

async function openDrawer(doc: Document) {
  drawerDoc.value = doc
  drawerOpen.value = true
  drawerLoading.value = true
  drawerChunks.value = []
  try {
    const { data } = await getDocumentChunks(doc.id)
    const chunks = data.chunks || []
    // Ensure chunks are in correct order
    chunks.sort((a: Chunk, b: Chunk) => a.chunk_index - b.chunk_index)
    drawerChunks.value = chunks
  } catch (err: any) {
    console.error('Failed to fetch chunks:', err)
  } finally {
    drawerLoading.value = false
  }
}

function closeDrawer() {
  drawerOpen.value = false
  drawerDoc.value = null
  drawerChunks.value = []
}

const renderedDocument = computed(() => {
  if (drawerChunks.value.length === 0) return ''
  const fullText = drawerChunks.value.map(c => c.content).join('\n\n')
  try {
    return marked(fullText, { breaks: true }) as string
  } catch {
    return fullText
  }
})
</script>

<template>
  <div class="px-4 sm:px-6 lg:px-8 py-6">
    <!-- Mobile sidebar toggle -->
    <div class="lg:hidden mb-4 flex items-center justify-between">
      <button
        @click="sidebarOpen = true"
        class="flex items-center space-x-2 text-sm font-medium text-gray-700 bg-white px-3 py-2 rounded-lg border border-border shadow-card hover:shadow-card-hover transition-shadow"
      >
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h8m-8 6h16" />
        </svg>
        <span>{{ store.selectedKB?.name || 'Knowledge Bases' }}</span>
      </button>
      <button
        @click="showCreateKB = true"
        class="text-sm bg-primary-600 text-white px-3 py-1.5 rounded-lg hover:bg-primary-700 transition-colors"
      >
        + New KB
      </button>
    </div>

    <div class="flex gap-6">
      <!-- Mobile overlay backdrop -->
      <Transition name="fade">
        <div
          v-if="sidebarOpen"
          @click="sidebarOpen = false"
          class="lg:hidden fixed inset-0 bg-black/20 backdrop-blur-sm z-40"
        />
      </Transition>

      <!-- Sidebar -->
      <aside
        :class="[
          'shrink-0 w-64 lg:w-56 xl:w-64',
          'fixed inset-y-0 left-0 z-50 lg:relative lg:z-auto',
          sidebarOpen ? 'translate-x-0' : '-translate-x-full lg:translate-x-0',
          'transition-transform duration-300 ease-in-out',
          'bg-white lg:bg-transparent',
          'border-r border-border lg:border-none',
          'pt-14 lg:pt-0',
        ]"
      >
        <div class="p-4 lg:p-0 h-full overflow-y-auto scrollbar-thin">
          <!-- Mobile close -->
          <div class="lg:hidden flex justify-between items-center mb-4">
            <h2 class="text-xs font-semibold text-gray-500 uppercase tracking-wider">Knowledge Bases</h2>
            <button @click="sidebarOpen = false" class="p-1 text-gray-400 hover:text-gray-600">
              <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
              </svg>
            </button>
          </div>

          <!-- Desktop header -->
          <div class="hidden lg:flex justify-between items-center mb-3">
            <h2 class="text-xs font-semibold text-gray-500 uppercase tracking-wider">Knowledge Bases</h2>
            <button
              @click="showCreateKB = true"
              class="text-xs bg-primary-600 text-white px-2.5 py-1 rounded-md hover:bg-primary-700 transition-colors font-medium"
            >
              + New
            </button>
          </div>

          <!-- Create KB form -->
          <Transition name="pop">
          <div v-if="showCreateKB" class="mb-3 p-3 bg-white rounded-lg shadow-card border border-border space-y-2">
            <input
              v-model="kbName"
              placeholder="Name"
              class="w-full px-2.5 py-1.5 border border-border rounded-md text-sm bg-surface-secondary focus:bg-white focus:border-primary-500 outline-none transition-all"
            />
            <textarea
              v-model="kbDescription"
              placeholder="Description (optional)"
              class="w-full px-2.5 py-1.5 border border-border rounded-md text-sm bg-surface-secondary focus:bg-white focus:border-primary-500 outline-none transition-all"
              rows="2"
            />
            <div class="flex space-x-2">
              <button
                @click="createKB"
                class="text-xs font-medium bg-primary-600 text-white px-3 py-1.5 rounded-md hover:bg-primary-700 transition-colors"
              >
                Create
              </button>
              <button @click="showCreateKB = false" class="text-xs text-gray-500 hover:text-gray-700 px-3 py-1.5">
                Cancel
              </button>
            </div>
          </div>
          </Transition>

          <!-- KB list -->
          <div class="space-y-1">
            <div
              v-for="kb in store.knowledgeBases"
              :key="kb.id"
              @click="onKBSelected(kb)"
              :class="[
                'px-3 py-2.5 rounded-lg cursor-pointer transition-all text-sm',
                store.selectedKB?.id === kb.id
                  ? 'bg-primary-50 text-primary-700 shadow-sm'
                  : 'text-gray-700 hover:bg-gray-50',
              ]"
            >
              <div class="font-medium">{{ kb.name }}</div>
              <div class="text-xs mt-0.5" :class="store.selectedKB?.id === kb.id ? 'text-primary-500' : 'text-gray-400'">
                {{ kb.doc_count }} documents
              </div>
            </div>
            <!-- Empty state -->
            <div v-if="store.knowledgeBases.length === 0" class="text-center py-8 px-4">
              <div class="w-10 h-10 mx-auto mb-3 rounded-full bg-gray-100 flex items-center justify-center">
                <svg class="w-5 h-5 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M19 11H5m14 0a2 2 0 012 2v6a2 2 0 01-2 2H5a2 2 0 01-2-2v-6a2 2 0 012-2m14 0V9a2 2 0 00-2-2M5 11V9a2 2 0 012-2m0 0V5a2 2 0 012-2h6a2 2 0 012 2v2M7 7h10" />
                </svg>
              </div>
              <p class="text-sm text-gray-500">No knowledge bases yet</p>
              <button @click="showCreateKB = true" class="mt-2 text-xs text-primary-600 hover:text-primary-700 font-medium">
                Create your first one
              </button>
            </div>
          </div>
        </div>
      </aside>

      <!-- Main content -->
      <div class="flex-1 min-w-0">
        <div v-if="store.selectedKB">
          <div class="mb-6">
            <h2 class="text-lg font-semibold text-gray-900">{{ store.selectedKB.name }}</h2>
            <p v-if="store.selectedKB.description" class="text-sm text-gray-500 mt-0.5">
              {{ store.selectedKB.description }}
            </p>
          </div>

          <FileUpload @upload="handleUpload" class="mb-6" />

          <div class="space-y-2">
            <DocumentCard
              v-for="doc in store.documents"
              :key="doc.id"
              :document="doc"
              @delete="store.removeDocument(doc.id)"
              @select="openDrawer(doc)"
            />
            <!-- Empty state -->
            <div v-if="store.documents.length === 0 && !store.loading" class="text-center py-16">
              <div class="w-12 h-12 mx-auto mb-4 rounded-full bg-gray-100 flex items-center justify-center">
                <svg class="w-6 h-6 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M9 13h6m-3-3v6m5 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
                </svg>
              </div>
              <p class="text-sm font-medium text-gray-900">No documents yet</p>
              <p class="text-sm text-gray-500 mt-1">Upload files using the drag & drop area above</p>
            </div>
          </div>
        </div>

        <!-- No KB selected -->
        <div v-else class="flex flex-col items-center justify-center py-24 text-center">
          <div class="w-16 h-16 rounded-2xl bg-gradient-to-br from-primary-100 to-primary-200 flex items-center justify-center mb-4">
            <svg class="w-8 h-8 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253" />
            </svg>
          </div>
          <p class="text-base font-medium text-gray-900">Select a knowledge base</p>
          <p class="text-sm text-gray-500 mt-1">Choose one from the sidebar or create a new one</p>
        </div>
      </div>
    </div>

    <!-- Content Drawer Backdrop -->
    <Transition name="fade">
      <div
        v-if="drawerOpen"
        @click="closeDrawer"
        class="fixed inset-0 bg-black/20 backdrop-blur-sm z-50"
      />
    </Transition>

    <!-- Content Drawer -->
    <aside
      :class="[
        'fixed inset-y-0 right-0 z-50 w-full sm:w-[480px] lg:w-[540px]',
        'bg-white shadow-elevated border-l border-border',
        'transition-transform duration-300 ease-in-out',
        drawerOpen ? 'translate-x-0' : 'translate-x-full',
      ]"
    >
      <div class="flex flex-col h-full">
        <!-- Drawer header -->
        <div class="flex items-center justify-between px-5 py-4 border-b border-border shrink-0">
          <div class="min-w-0 mr-3">
            <h3 class="text-sm font-semibold text-gray-900 truncate">
              {{ drawerDoc?.title }}
            </h3>
            <p class="text-xs text-gray-400 mt-0.5 truncate">
              {{ drawerDoc?.file_name }}
              <span v-if="drawerDoc?.chunk_count"> &middot; {{ drawerDoc.chunk_count }} chunks</span>
            </p>
          </div>
          <button
            @click="closeDrawer"
            class="shrink-0 p-1.5 text-gray-400 hover:text-gray-600 hover:bg-gray-100 rounded-lg transition-colors"
          >
            <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>

        <!-- Drawer body -->
        <div class="flex-1 overflow-y-auto scrollbar-thin">
          <!-- Loading state -->
          <div v-if="drawerLoading" class="flex flex-col items-center justify-center py-20">
            <svg class="animate-spin h-6 w-6 text-primary-600 mb-3" fill="none" viewBox="0 0 24 24">
              <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
              <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
            </svg>
            <p class="text-sm text-gray-500">Loading content...</p>
          </div>

          <!-- Empty state -->
          <div v-else-if="drawerChunks.length === 0" class="flex flex-col items-center justify-center py-20">
            <div class="w-12 h-12 rounded-full bg-gray-100 flex items-center justify-center mb-3">
              <svg class="w-6 h-6 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
              </svg>
            </div>
            <p class="text-sm text-gray-500">No content extracted</p>
          </div>

          <!-- Document content (rendered as continuous page) -->
          <div v-else class="p-6">
            <div class="prose prose-sm max-w-none text-gray-800" v-html="renderedDocument" />
          </div>
        </div>
      </div>
    </aside>
  </div>
</template>
