import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as docsApi from '../api/documents'
import { errorMessage, useToastStore } from './toast'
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
  '.pdf', '.docx', '.xlsx', '.xls', '.txt', '.md', '.markdown', '.csv',
  '.png', '.jpg', '.jpeg', '.gif', '.bmp', '.webp',
]
export const MAX_FILE_MB = 50

/** Why a file can't be uploaded, or null when it can. */
export function uploadProblem(name: string, size: number): string | null {
  const ext = name.slice(name.lastIndexOf('.')).toLowerCase()
  if (ext === '.doc') return "old Word files can't be read; save it as .docx and upload that"
  if (!ACCEPTED_EXTENSIONS.includes(ext)) return 'unsupported file type'
  if (size > MAX_FILE_MB * 1024 * 1024) return `larger than ${MAX_FILE_MB} MB`
  return size === 0 ? 'file is empty' : null
}

let uploadSeq = 0

export const useDocumentStore = defineStore('documents', () => {
  const knowledgeBases = ref<KnowledgeBase[]>([])
  const selectedKB = ref<KnowledgeBase | null>(null)
  const documents = ref<Document[]>([])
  const totalDocs = ref(0)
  const loading = ref(false)
  const profiles = ref<ResumeProfile[]>([])
  const uploads = ref<UploadItem[]>([])
  const processingIds = ref<string[]>([])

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
  // Exactly one loop runs at a time: `polling` stays true while a timer is
  // pending or a fetch is in flight, so the fetchDocuments call inside a tick
  // (which calls startPolling) cannot start a second loop. The delay grows
  // from 2.5s to 15s so a long job costs a request every 15s, not every 2.5s.
  const POLL_MIN_MS = 2500
  const POLL_MAX_MS = 15000
  let polling = false
  let pollDelay = POLL_MIN_MS
  let pollTimer: ReturnType<typeof setTimeout> | null = null
  function startPolling() {
    if (polling) return
    polling = true
    pollDelay = POLL_MIN_MS
    pollTimer = setTimeout(tick, pollDelay)
  }
  async function tick() {
    pollTimer = null
    const kb = selectedKB.value
    if (!polling || !kb) {
      polling = false
      return
    }
    await fetchDocuments(kb.id, 1, true).catch(() => {})
    if (!polling) return // stopped while the request was in flight
    if (selectedKB.value?.id !== kb.id) {
      // Switched knowledge base meanwhile: follow the new one, if it needs it.
      polling = false
      if (hasActiveDocs.value) startPolling()
      return
    }
    if (hasActiveDocs.value) {
      pollDelay = Math.min(Math.round(pollDelay * 1.5), POLL_MAX_MS)
      pollTimer = setTimeout(tick, pollDelay)
      return
    }
    polling = false
    fetchKnowledgeBases()
    if (kb.type === 'resume') fetchProfiles(kb.id)
  }
  function stopPolling() {
    polling = false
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
        if (selectedKB.value?.id === kbId) {
          // Uploading a failed or paused file again resumes that document.
          const idx = documents.value.findIndex((d) => d.id === data.id)
          if (idx !== -1) documents.value[idx] = data
          else documents.value.unshift(data)
        }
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

  /** Runs a document action and puts the returned document in the list. Errors become toasts. */
  async function documentAction(id: string, call: (id: string) => Promise<{ data: Document }>, failTitle: string): Promise<Document | null> {
    if (processingIds.value.includes(id)) return null
    processingIds.value.push(id)
    const toast = useToastStore()
    try {
      const { data } = await call(id)
      const idx = documents.value.findIndex((d) => d.id === id)
      if (idx !== -1) documents.value[idx] = data
      startPolling()
      return data
    } catch (err: any) {
      if (err?.response?.status === 404) {
        await refreshDocuments().catch(() => {})
      } else {
        toast.error(failTitle, errorMessage(err))
      }
      return null
    } finally {
      processingIds.value = processingIds.value.filter((x) => x !== id)
    }
  }

  /** Starts, retries or resumes a document; it continues where it stopped. */
  const process = (id: string) => documentAction(id, docsApi.processDocument, 'Could not start processing')
  /** Pauses a queued or processing document, keeping what it finished. */
  const pause = (id: string) => documentAction(id, docsApi.pauseDocument, 'Could not pause')
  /** Processes a document again from scratch. */
  const startOver = (id: string) => documentAction(id, docsApi.startOverDocument, 'Could not start over')
  // Writes the summary again; chunks, questions and vectors are kept.
  const resummarize = (id: string) => documentAction(id, docsApi.resummarizeDocument, 'Could not summarize again')

  /** Starts every waiting document of a KB. Resolves the started count (0 on error). */
  async function processPending(kbId: string): Promise<number> {
    const toast = useToastStore()
    try {
      const { data } = await docsApi.processPending(kbId)
      toast.success(`Started processing ${data.started} document${data.started === 1 ? '' : 's'}`)
      await fetchDocuments(kbId, 1, true).catch(() => {})
      startPolling()
      return data.started
    } catch (err) {
      toast.error('Could not start processing', errorMessage(err))
      return 0
    }
  }

  function reset() {
    stopPolling()
    knowledgeBases.value = []
    selectedKB.value = null
    documents.value = []
    totalDocs.value = 0
    profiles.value = []
    uploads.value = []
    processingIds.value = []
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
    processingIds,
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
    startPolling,
    stopPolling,
    process,
    pause,
    startOver,
    resummarize,
    processPending,
    reset,
  }
})
