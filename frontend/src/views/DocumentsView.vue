<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useDocumentStore } from '../stores/documents'
import { getDocumentChunks } from '../api/documents'
import { marked } from 'marked'
import FileUpload from '../components/FileUpload.vue'
import DocumentCard from '../components/DocumentCard.vue'
import NewKnowledgeBaseModal from '../components/NewKnowledgeBaseModal.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseEmptyState from '../components/ui/BaseEmptyState.vue'
import type { Document, Chunk, ResumeProfile } from '../types'

const store = useDocumentStore()
const router = useRouter()
const showCreateKB = ref(false)
const sidebarOpen = ref(false)
const expandedProfile = ref<string | null>(null)

// Content drawer state
const drawerOpen = ref(false)
const drawerDoc = ref<Document | null>(null)
const drawerChunks = ref<Chunk[]>([])
const drawerLoading = ref(false)
const drawerView = ref<'document' | 'chunks'>('document')
const refreshing = ref(false)

onMounted(async () => {
  await store.fetchKnowledgeBases()
  if (!store.selectedKB && store.knowledgeBases.length > 0) {
    store.selectKB(store.knowledgeBases[0])
  }
})

onUnmounted(() => {
  if (pollInterval) {
    clearInterval(pollInterval)
    pollInterval = null
  }
})

async function handleCreated(payload: { name: string; description: string; type: string }) {
  await store.createKnowledgeBase(payload.name, payload.description, payload.type)
  showCreateKB.value = false
}

function toggleProfile(profileId: string) {
  expandedProfile.value = expandedProfile.value === profileId ? null : profileId
}

function parseJSON(val: any): any[] {
  if (Array.isArray(val)) return val
  if (typeof val === 'string') {
    try { return JSON.parse(val) } catch { return [] }
  }
  return []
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
  drawerView.value = 'document'
}

function chunkMeta(chunk: Chunk) {
  try {
    return JSON.parse(chunk.metadata || '{}')
  } catch {
    return {}
  }
}

function startChat() {
  if (store.selectedKB) {
    router.push({ path: '/chat', query: { kb: store.selectedKB.id } })
  }
}

async function refreshDocs() {
  refreshing.value = true
  try {
    await store.refreshDocuments()
    if (store.selectedKB?.type === 'resume') {
      await store.fetchProfiles(store.selectedKB.id)
    }
  } finally {
    refreshing.value = false
  }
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
              <div class="flex items-center gap-1.5">
                <span class="font-medium">{{ kb.name }}</span>
                <span v-if="kb.type === 'resume'" class="text-[10px] bg-amber-100 text-amber-700 px-1.5 py-0.5 rounded-full font-medium leading-none">Resume</span>
              </div>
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
            <div class="flex items-start justify-between gap-4">
              <div class="min-w-0">
                <div class="flex items-center gap-2">
                  <h2 class="text-lg font-semibold text-gray-900 truncate">{{ store.selectedKB.name }}</h2>
                  <span v-if="store.selectedKB.type === 'resume'" class="text-xs bg-amber-100 text-amber-700 px-2 py-0.5 rounded-full font-medium">Resume</span>
                </div>
                <p v-if="store.selectedKB.description" class="text-sm text-gray-500 mt-0.5">
                  {{ store.selectedKB.description }}
                </p>
              </div>
              <div class="flex items-center gap-2 shrink-0">
                <BaseButton size="sm" variant="secondary" :loading="refreshing" @click="refreshDocs">
                  <svg
                    v-if="!refreshing"
                    class="w-4 h-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
                  </svg>
                  Refresh
                </BaseButton>
                <BaseButton size="sm" @click="startChat">
                  <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 12h.01M12 12h.01M16 12h.01M21 12c0 4.418-4.03 8-9 8a9.863 9.863 0 01-4.255-.949L3 20l1.395-3.72C3.512 15.042 3 13.574 3 12c0-4.418 4.03-8 9-8s9 3.582 9 8z" />
                  </svg>
                  Chat
                </BaseButton>
                <BaseButton size="sm" variant="secondary" @click="showCreateKB = true">New KB</BaseButton>
              </div>
            </div>
          </div>

          <!-- Candidate Profiles Panel (resume KBs only) -->
          <div v-if="store.selectedKB.type === 'resume' && store.profiles.length > 0" class="mb-6">
            <h3 class="text-xs font-semibold text-gray-500 uppercase tracking-wider mb-2">Candidates ({{ store.profiles.length }})</h3>
            <div class="space-y-2">
              <div
                v-for="profile in store.profiles"
                :key="profile.id"
                class="bg-white border border-border rounded-lg overflow-hidden"
              >
                <!-- Candidate summary row -->
                <div
                  @click="toggleProfile(profile.id)"
                  class="flex items-center justify-between px-4 py-3 cursor-pointer hover:bg-gray-50 transition-colors"
                >
                  <div class="min-w-0">
                    <div class="font-medium text-sm text-gray-900">{{ profile.candidate_name || 'Unknown' }}</div>
                    <div class="text-xs text-gray-400 mt-0.5">
                      <span v-if="profile.email">{{ profile.email }}</span>
                      <span v-if="profile.email && parseJSON(profile.skills).length"> · </span>
                      <span v-if="parseJSON(profile.skills).length">{{ parseJSON(profile.skills).length }} skills</span>
                      <span v-if="parseJSON(profile.experience).length"> · {{ parseJSON(profile.experience).length }} roles</span>
                    </div>
                  </div>
                  <svg
                    :class="['w-4 h-4 text-gray-400 transition-transform', expandedProfile === profile.id && 'rotate-180']"
                    fill="none" viewBox="0 0 24 24" stroke="currentColor"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
                  </svg>
                </div>

                <!-- Expanded profile detail -->
                <div v-if="expandedProfile === profile.id" class="px-4 pb-4 border-t border-border bg-gray-50/50">
                  <p v-if="profile.summary" class="text-sm text-gray-600 mt-3 mb-3">{{ profile.summary }}</p>

                  <!-- Skills -->
                  <div v-if="parseJSON(profile.skills).length" class="mb-3">
                    <div class="text-xs font-semibold text-gray-500 uppercase mb-1">Skills</div>
                    <div class="flex flex-wrap gap-1">
                      <span
                        v-for="skill in parseJSON(profile.skills)"
                        :key="skill"
                        class="text-xs bg-primary-50 text-primary-700 px-2 py-0.5 rounded-full"
                      >{{ skill }}</span>
                    </div>
                  </div>

                  <!-- Experience -->
                  <div v-if="parseJSON(profile.experience).length" class="mb-3">
                    <div class="text-xs font-semibold text-gray-500 uppercase mb-1">Experience</div>
                    <div class="space-y-1.5">
                      <div v-for="(exp, i) in parseJSON(profile.experience)" :key="i" class="text-sm">
                        <span class="font-medium text-gray-900">{{ exp.role }}</span>
                        <span class="text-gray-500"> at {{ exp.company }}</span>
                        <span v-if="exp.duration" class="text-gray-400 text-xs ml-1">({{ exp.duration }})</span>
                      </div>
                    </div>
                  </div>

                  <!-- Education -->
                  <div v-if="parseJSON(profile.education).length" class="mb-3">
                    <div class="text-xs font-semibold text-gray-500 uppercase mb-1">Education</div>
                    <div class="space-y-1.5">
                      <div v-for="(edu, i) in parseJSON(profile.education)" :key="i" class="text-sm">
                        <span class="font-medium text-gray-900">{{ edu.degree }}</span>
                        <span class="text-gray-500"> — {{ edu.institution }}</span>
                        <span v-if="edu.year" class="text-gray-400 text-xs ml-1">({{ edu.year }})</span>
                      </div>
                    </div>
                  </div>

                  <!-- Certifications -->
                  <div v-if="parseJSON(profile.certifications).length">
                    <div class="text-xs font-semibold text-gray-500 uppercase mb-1">Certifications</div>
                    <div class="flex flex-wrap gap-1">
                      <span
                        v-for="cert in parseJSON(profile.certifications)"
                        :key="cert"
                        class="text-xs bg-emerald-50 text-emerald-700 px-2 py-0.5 rounded-full"
                      >{{ cert }}</span>
                    </div>
                  </div>
                </div>
              </div>
            </div>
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
            <BaseEmptyState
              v-if="store.documents.length === 0 && !store.loading"
              title="No documents yet"
              description="Upload files using the drag & drop area above"
            >
              <template #icon>
                <svg class="w-7 h-7" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M9 13h6m-3-3v6m5 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
                </svg>
              </template>
            </BaseEmptyState>
          </div>
        </div>

        <!-- No KB selected -->
        <BaseEmptyState
          v-else
          title="Select a knowledge base"
          description="Choose one from the sidebar, or create a new one to get started"
        >
          <template #icon>
            <svg class="w-7 h-7" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253" />
            </svg>
          </template>
          <BaseButton @click="showCreateKB = true">Create a knowledge base</BaseButton>
        </BaseEmptyState>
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
          <div class="flex rounded-lg border border-border overflow-hidden shrink-0 mr-2">
            <button
              @click="drawerView = 'document'"
              :class="[
                'px-2.5 py-1 text-xs font-medium transition-colors',
                drawerView === 'document' ? 'bg-primary-600 text-white' : 'text-gray-500 hover:bg-surface-secondary',
              ]"
            >
              Document
            </button>
            <button
              @click="drawerView = 'chunks'"
              :class="[
                'px-2.5 py-1 text-xs font-medium transition-colors border-l border-border',
                drawerView === 'chunks' ? 'bg-primary-600 text-white' : 'text-gray-500 hover:bg-surface-secondary',
              ]"
            >
              Chunks
            </button>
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

          <!-- Chunk view with metadata -->
          <div v-else-if="drawerView === 'chunks'" class="p-4 space-y-3">
            <div
              v-for="chunk in drawerChunks"
              :key="chunk.id"
              class="bg-surface-secondary border border-border rounded-lg p-3"
            >
              <div class="flex items-center gap-2 mb-2">
                <span class="text-xs font-semibold text-gray-500">#{{ chunk.chunk_index }}</span>
                <span v-if="chunkMeta(chunk).page" class="text-xs bg-white border border-border text-gray-500 px-1.5 py-0.5 rounded">
                  Page {{ chunkMeta(chunk).page }}
                </span>
                <span v-if="chunkMeta(chunk).section" class="text-xs text-primary-700 truncate">
                  {{ chunkMeta(chunk).section }}
                </span>
              </div>
              <p class="text-sm text-gray-700 leading-relaxed whitespace-pre-wrap">{{ chunk.content }}</p>
            </div>
          </div>

          <!-- Document content (rendered as continuous page) -->
          <div v-else class="p-6">
            <div class="prose prose-sm max-w-none text-gray-800" v-html="renderedDocument" />
          </div>
        </div>
      </div>
    </aside>

    <NewKnowledgeBaseModal
      :open="showCreateKB"
      @close="showCreateKB = false"
      @created="handleCreated"
    />
  </div>
</template>
