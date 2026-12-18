import api from './client'
import type { Document, KnowledgeBase, Chunk, ResumeProfile } from '../types'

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

export const getDocumentChunks = (id: string) =>
  api.get<{ chunks: Chunk[] }>(`/documents/${id}/chunks`)

export const processDocument = (id: string) =>
  api.post<Document>(`/documents/${id}/process`)

export const processPending = (kbId?: string) =>
  api.post<{ started: number }>('/documents/process-pending', kbId ? { knowledge_base_id: kbId } : {})

export const deleteDocument = (id: string) =>
  api.delete(`/documents/${id}`)

// Resume Profiles
export const listProfiles = (kbId: string) =>
  api.get<ResumeProfile[]>(`/knowledge-bases/${kbId}/profiles`)

export const getDocumentProfile = (docId: string) =>
  api.get<ResumeProfile>(`/documents/${docId}/profile`)
