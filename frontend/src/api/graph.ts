import api from './client'
import type { Document } from '../types'
import type {
  EntityPage, EntitySummary, GraphDatabase, GraphReview, GraphSchema, GraphSection, GraphTemplate, SearchAnswer, SearchForm, SectionFile,
} from '../types/graph'

export const listTemplates = () =>
  api.get<{ templates: GraphTemplate[]; kinds: string[] }>('/graph/templates')

// Sections
export const listSections = () =>
  api.get<{ sections: GraphSection[]; database: GraphDatabase }>('/graph/sections')

export const getSection = (id: string) =>
  api.get<GraphSection>(`/graph/sections/${id}`)

export const createSection = (data: { name: string; description: string; template: string; link_across: boolean }) =>
  api.post<GraphSection>('/graph/sections', data)

export const updateSection = (id: string, data: { name: string; description: string; link_across?: boolean }) =>
  api.put<GraphSection>(`/graph/sections/${id}`, data)

export const updateSchema = (id: string, schema: GraphSchema) =>
  api.put<GraphSection>(`/graph/sections/${id}/schema`, { schema })

export const deleteSection = (id: string) =>
  api.delete(`/graph/sections/${id}`)

// Files
export const listFiles = (sectionId: string, page = 1, pageSize = 50) =>
  api.get<{ documents: SectionFile[]; total: number }>(`/graph/sections/${sectionId}/documents`, {
    params: { page, page_size: pageSize },
  })

export const uploadFile = (sectionId: string, file: File, onProgress?: (fraction: number) => void) => {
  const form = new FormData()
  form.append('file', file)
  return api.post<Document>(`/graph/sections/${sectionId}/documents`, form, {
    headers: { 'Content-Type': 'multipart/form-data' },
    timeout: 120000,
    onUploadProgress: (e) => {
      if (onProgress && e.total) onProgress(e.loaded / e.total)
    },
  })
}

export const addText = (sectionId: string, title: string, text: string) =>
  api.post<Document>(`/graph/sections/${sectionId}/text`, { title, text })

// Reads the files again that were read before the types were changed.
export const extractAgain = (sectionId: string) =>
  api.post<{ started: number }>(`/graph/sections/${sectionId}/extract-again`)

// People & things
export const listEntities = (params: { section?: string; type?: string; q?: string; across?: boolean; merge_with?: string; page?: number }) =>
  api.get<{ entities: EntitySummary[]; total: number; page: number; page_size: number }>('/graph/entities', { params })

// A question in words, or its form after an edit, which asks no model.
export const searchGraph = (data: { query: string; sections?: string[]; form?: SearchForm }) =>
  api.post<SearchAnswer>('/graph/search', data)

export const getEntity = (id: string) =>
  api.get<EntityPage>(`/graph/entities/${id}`)

// They are one: the first keeps its page, and shows the chosen name.
export const mergeEntities = (ids: string[], name: string) =>
  api.post('/graph/entities/merge', { ids, name })

// The file is about someone else with the same name; returns their new page.
export const separateFile = (entityId: string, documentId: string) =>
  api.post<{ entity_id: string }>(`/graph/entities/${entityId}/separate`, { document_id: documentId })

// Corrections
export const listReviews = (sectionId?: string) =>
  api.get<{ reviews: GraphReview[] }>('/graph/reviews', { params: sectionId ? { section: sectionId } : {} })

export const answerReview = (id: string, answer: 'same' | 'different') =>
  api.post(`/graph/reviews/${id}`, { answer })

export const undoReview = (id: string) =>
  api.post(`/graph/reviews/${id}/undo`)

export const correctFact = (id: string, action: 'hide' | 'confirm' | 'clear') =>
  api.put(`/graph/facts/${id}`, { action })
