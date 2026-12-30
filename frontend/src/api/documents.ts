import api from './client'
import type { Document, KnowledgeBase, ChunkPage, DocumentOverview, ResumeProfile } from '../types'

// Knowledge Bases
export const createKnowledgeBase = (name: string, description: string, type: string = 'general') =>
  api.post<KnowledgeBase>('/knowledge-bases', { name, description, type })

export const listKnowledgeBases = () =>
  api.get<KnowledgeBase[]>('/knowledge-bases')

export const getKnowledgeBase = (id: string) =>
  api.get<KnowledgeBase>(`/knowledge-bases/${id}`)

export const updateKnowledgeBase = (id: string, data: { name?: string; description?: string; type?: string }) =>
  api.put<KnowledgeBase>(`/knowledge-bases/${id}`, data)

export const deleteKnowledgeBase = (id: string) =>
  api.delete(`/knowledge-bases/${id}`)

// Documents
export const uploadDocument = (kbId: string, file: File, onProgress?: (fraction: number) => void) => {
  const formData = new FormData()
  formData.append('file', file)
  return api.post<Document>(`/knowledge-bases/${kbId}/documents`, formData, {
    headers: { 'Content-Type': 'multipart/form-data' },
    timeout: 120000,
    onUploadProgress: (e) => {
      if (onProgress && e.total) onProgress(e.loaded / e.total)
    },
  })
}

export const listDocuments = (kbId: string, page = 1, pageSize = 20) =>
  api.get<{ documents: Document[]; total: number }>(`/knowledge-bases/${kbId}/documents`, {
    params: { page, page_size: pageSize },
  })

export const getDocument = (id: string) =>
  api.get<Document>(`/documents/${id}`)

// One page of a document's chunks in order; q keeps only chunks containing it.
export const getDocumentChunks = (id: string, params: { offset?: number; limit?: number; q?: string } = {}) =>
  api.get<ChunkPage>(`/documents/${id}/chunks`, { params })

// Summary, section summaries, processing trace and live chunk progress.
export const getDocumentOverview = (id: string) =>
  api.get<DocumentOverview>(`/documents/${id}/overview`)

export const processDocument = (id: string) =>
  api.post<Document>(`/documents/${id}/process`)

// Stops a queued or processing document; processDocument resumes it.
export const pauseDocument = (id: string) =>
  api.post<Document>(`/documents/${id}/pause`)

// Processes a document again from scratch, discarding its chunks and vectors.
export const startOverDocument = (id: string) =>
  api.post<Document>(`/documents/${id}/start-over`)

export const resummarizeDocument = (id: string) =>
  api.post<Document>(`/documents/${id}/resummarize`)

export const processPending = (kbId?: string) =>
  api.post<{ started: number }>('/documents/process-pending', kbId ? { knowledge_base_id: kbId } : {})

export const deleteDocument = (id: string) =>
  api.delete(`/documents/${id}`)

// Resume Profiles
export const listProfiles = (kbId: string) =>
  api.get<ResumeProfile[]>(`/knowledge-bases/${kbId}/profiles`)

export const getDocumentProfile = (docId: string) =>
  api.get<ResumeProfile>(`/documents/${docId}/profile`)
