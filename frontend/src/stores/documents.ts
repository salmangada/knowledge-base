import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as docsApi from '../api/documents'
import type { KnowledgeBase, Document, ResumeProfile } from '../types'

export interface UploadItem {
  id: number
  name: string
  size: number
  progress: number
  status: 'uploading' | 'done' | 'error'
  error?: string
}

/** Must match detectFileType in internal/service/document.go. */
export const ACCEPTED_EXTENSIONS = [
  '.pdf', '.docx', '.doc', '.xlsx', '.xls', '.txt', '.md', '.markdown', '.csv',
  '.png', '.jpg', '.jpeg', '.gif', '.bmp', '.webp',
]
export const MAX_FILE_MB = 50

let uploadSeq = 0

export const useDocumentStore = defineStore('documents', () => {
  const knowledgeBases = ref<KnowledgeBase[]>([])
  const selectedKB = ref<KnowledgeBase | null>(null)
  const documents = ref<Document[]>([])
  const totalDocs = ref(0)
  const loading = ref(false)
  const profiles = ref<ResumeProfile[]>([])
  const uploads = ref<UploadItem[]>([])

  const hasActiveDocs = computed(() =>
    documents.value.some((d) => d.status === 'pending' || d.status === 'processing')
  )

  /** Resolves true when the list was loaded (false on error, when it is emptied). */
  async function fetchKnowledgeBases(): Promise<boolean> {
    try {
      const { data } = await docsApi.listKnowledgeBases()
      knowledgeBases.value = data || []
      // Keep the selected KB object in sync (e.g. doc_count after uploads).
      if (selectedKB.value) {
        const fresh = knowledgeBases.value.find((kb) => kb.id === selectedKB.value!.id)
        if (fresh) selectedKB.value = fresh
      }
      return true
    } catch (err) {
      console.error('Failed to fetch knowledge bases:', err)
      knowledgeBases.value = []
      return false
    }
  }

  async function createKnowledgeBase(name: string, description: string, type: string = 'general') {
    const { data } = await docsApi.createKnowledgeBase(name, description, type)
    knowledgeBases.value.unshift(data)
    return data
  }

  async function updateKnowledgeBase(id: string, patch: { name: string; description: string }) {
    const { data } = await docsApi.updateKnowledgeBase(id, patch)
    const idx = knowledgeBases.value.findIndex((kb) => kb.id === id)
    if (idx !== -1) knowledgeBases.value[idx] = { ...knowledgeBases.value[idx], ...data }
    if (selectedKB.value?.id === id) selectedKB.value = { ...selectedKB.value, ...data }
    return data
  }

  async function deleteKnowledgeBase(id: string) {
    await docsApi.deleteKnowledgeBase(id)
    knowledgeBases.value = knowledgeBases.value.filter((kb) => kb.id !== id)
    if (selectedKB.value?.id === id) {
      selectedKB.value = null
      documents.value = []
      profiles.value = []
      const next = knowledgeBases.value[0]
      if (next) selectKB(next)
    }
  }

  function selectKB(kb: KnowledgeBase) {
    selectedKB.value = kb
    documents.value = []
    fetchDocuments(kb.id)
    if (kb.type === 'resume') {
      fetchProfiles(kb.id)
    } else {
      profiles.value = []
    }
  }

  async function fetchProfiles(kbId: string) {
    try {
      const { data } = await docsApi.listProfiles(kbId)
      profiles.value = data || []
    } catch (err) {
      console.error('Failed to fetch profiles:', err)
      profiles.value = []
    }
  }

  async function fetchDocuments(kbId: string, page = 1, quiet = false) {
    if (!quiet) loading.value = true
    try {
      const { data } = await docsApi.listDocuments(kbId, page, 100)
      if (selectedKB.value?.id !== kbId) return // switched meanwhile
      documents.value = data.documents || []
      totalDocs.value = data.total
      if (hasActiveDocs.value) startPolling()
    } finally {
      if (!quiet) loading.value = false
    }
  }

  // Poll while any document is still being processed, then refresh counts.
  let pollTimer: ReturnType<typeof setTimeout> | null = null
  function startPolling() {
    if (pollTimer) return
    const tick = async () => {
      pollTimer = null
      const kb = selectedKB.value
      if (!kb) return
      await fetchDocuments(kb.id, 1, true).catch(() => {})
      if (hasActiveDocs.value) {
        pollTimer = setTimeout(tick, 2500)
      } else {
        fetchKnowledgeBases()
        if (kb.type === 'resume') fetchProfiles(kb.id)
      }
    }
    pollTimer = setTimeout(tick, 2500)
  }
  function stopPolling() {
    if (pollTimer) clearTimeout(pollTimer)
    pollTimer = null
  }

  /** Uploads files one after another, tracking progress for the UI. */
  async function uploadFiles(kbId: string, files: File[]) {
    const items = files.map((f) =>
      reactiveItem({ id: ++uploadSeq, name: f.name, size: f.size, progress: 0, status: 'uploading' })
    )
    for (const [i, file] of files.entries()) {
      const item = items[i]
      try {
        const { data } = await docsApi.uploadDocument(kbId, file, (p) => (item.progress = p))
        item.progress = 1
        item.status = 'done'
        if (selectedKB.value?.id === kbId) documents.value.unshift(data)
        setTimeout(() => removeUpload(item.id), 1800)
      } catch (err: any) {
        item.status = 'error'
        item.error = err?.response?.data?.error || err?.message || 'Upload failed'
      }
    }
    startPolling()
    fetchKnowledgeBases()
  }

  function reactiveItem(item: UploadItem): UploadItem {
    uploads.value.push(item)
    return uploads.value[uploads.value.length - 1] // reactive proxy
  }

  function removeUpload(id: number) {
    uploads.value = uploads.value.filter((u) => u.id !== id)
  }

  async function removeDocument(id: string) {
    await docsApi.deleteDocument(id)
    documents.value = documents.value.filter((d) => d.id !== id)
    fetchKnowledgeBases()
    if (selectedKB.value?.type === 'resume') fetchProfiles(selectedKB.value.id)
  }

  async function refreshDocuments() {
    if (selectedKB.value) {
      await fetchDocuments(selectedKB.value.id)
    }
  }

  return {
    knowledgeBases,
    selectedKB,
    documents,
    totalDocs,
    loading,
    profiles,
    uploads,
    hasActiveDocs,
    fetchKnowledgeBases,
    createKnowledgeBase,
    updateKnowledgeBase,
    deleteKnowledgeBase,
    selectKB,
    fetchDocuments,
    uploadFiles,
    removeUpload,
    removeDocument,
    refreshDocuments,
    fetchProfiles,
    stopPolling,
  }
})
