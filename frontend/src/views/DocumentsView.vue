<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useDocumentStore } from '../stores/documents'
import FileUpload from '../components/FileUpload.vue'
import DocumentCard from '../components/DocumentCard.vue'

const store = useDocumentStore()
const showCreateKB = ref(false)
const kbName = ref('')
const kbDescription = ref('')

onMounted(() => {
  store.fetchKnowledgeBases()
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
  startPolling()
}
</script>

<template>
  <div class="max-w-7xl mx-auto px-4 py-8">
    <div class="grid grid-cols-12 gap-6">
      <!-- Left sidebar: Knowledge Bases -->
      <div class="col-span-3">
        <div class="flex justify-between items-center mb-4">
          <h2 class="text-lg font-semibold">Knowledge Bases</h2>
          <button
            @click="showCreateKB = true"
            class="text-sm bg-blue-600 text-white px-3 py-1 rounded hover:bg-blue-700"
          >
            + New
          </button>
        </div>

        <!-- Create KB modal -->
        <div v-if="showCreateKB" class="mb-4 p-4 bg-white rounded-lg shadow border">
          <input
            v-model="kbName"
            placeholder="Name"
            class="w-full mb-2 px-3 py-2 border rounded text-sm"
          />
          <textarea
            v-model="kbDescription"
            placeholder="Description (optional)"
            class="w-full mb-2 px-3 py-2 border rounded text-sm"
            rows="2"
          />
          <div class="flex space-x-2">
            <button @click="createKB" class="text-sm bg-blue-600 text-white px-3 py-1 rounded">Create</button>
            <button @click="showCreateKB = false" class="text-sm text-gray-600 px-3 py-1">Cancel</button>
          </div>
        </div>

        <!-- KB list -->
        <div class="space-y-2">
          <div
            v-for="kb in store.knowledgeBases"
            :key="kb.id"
            @click="onKBSelected(kb)"
            :class="[
              'p-3 rounded-lg cursor-pointer border transition-colors',
              store.selectedKB?.id === kb.id
                ? 'bg-blue-50 border-blue-300'
                : 'bg-white border-gray-200 hover:bg-gray-50',
            ]"
          >
            <div class="font-medium text-sm">{{ kb.name }}</div>
            <div class="text-xs text-gray-500 mt-1">
              {{ kb.doc_count }} documents
            </div>
          </div>
          <div v-if="store.knowledgeBases.length === 0" class="text-sm text-gray-500 text-center py-4">
            No knowledge bases yet
          </div>
        </div>
      </div>

      <!-- Main content -->
      <div class="col-span-9">
        <div v-if="store.selectedKB">
          <div class="mb-6">
            <h2 class="text-xl font-semibold">{{ store.selectedKB.name }}</h2>
            <p v-if="store.selectedKB.description" class="text-sm text-gray-600 mt-1">
              {{ store.selectedKB.description }}
            </p>
          </div>

          <!-- File upload -->
          <FileUpload @upload="handleUpload" class="mb-6" />

          <!-- Documents list -->
          <div class="space-y-3">
            <DocumentCard
              v-for="doc in store.documents"
              :key="doc.id"
              :document="doc"
              @delete="store.removeDocument(doc.id)"
            />
            <div v-if="store.documents.length === 0 && !store.loading" class="text-center py-8 text-gray-500">
              No documents uploaded yet. Drag and drop files above.
            </div>
          </div>
        </div>

        <div v-else class="text-center py-20 text-gray-500">
          <p class="text-lg">Select a knowledge base or create a new one</p>
        </div>
      </div>
    </div>
  </div>
</template>
