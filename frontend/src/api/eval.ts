import api from './client'

export interface EvalQueryResult {
  query: string
  retrieved: number
  first_relevant_rank: number
  reranked_first_relevant_rank?: number
  relevant: boolean
  preview?: string[]
  error?: string
}

export interface EvalMetrics {
  evaluated: number
  hit_at_1: number
  hit_at_3: number
  hit_at_5: number
  mrr: number
  precision_at_5: number
  ndcg_at_5: number
  map: number
}

export interface EvalReport {
  total_queries: number
  skipped: number
  retrieval: EvalMetrics
  reranked?: EvalMetrics
  results: EvalQueryResult[]
}

export const getEvalReport = (kbIds: string[] = []) =>
  api.get<EvalReport>('/eval', {
    params: kbIds.length ? { kb_ids: kbIds.join(',') } : undefined,
    timeout: 300000,
  })

export interface EvalDataset {
  default_kb_ids?: string[]
  queries: { query: string; knowledge_base_ids?: string[]; evidence: string[] }[]
}

export const runUploadedEval = (dataset: EvalDataset, kbIds: string[] = []) =>
  api.post<EvalReport>('/eval', dataset, {
    params: kbIds.length ? { kb_ids: kbIds.join(',') } : undefined,
    timeout: 300000,
  })

export interface EvalKB {
  id: string
  name: string
}

export interface EvalJob {
  id: string
  kb_ids: string
  // Saved when the run was created; empty on runs from before that.
  dataset_name?: string
  query_count?: number
  knowledge_bases?: EvalKB[]
  status: 'pending' | 'processing' | 'completed' | 'failed'
  report?: EvalReport
  error?: string
  created_at: string
  updated_at: string
}

export const createEvalJob = (kbIds: string[] = [], dataset?: EvalDataset, datasetName?: string) =>
  api.post<EvalJob>('/eval/jobs', { kb_ids: kbIds, dataset, dataset_name: datasetName })

export const listEvalJobs = () => api.get<{ jobs: EvalJob[] }>('/eval/jobs')

export const getEvalJob = (id: string) => api.get<EvalJob>(`/eval/jobs/${id}`)

// Only finished (completed or failed) evaluations can be deleted.
export const deleteEvalJob = (id: string) => api.delete(`/eval/jobs/${id}`)

// An answer rated thumbs down in chat, with a copy of its question.
export interface AnswerFeedback {
  message_id: string
  reason: string
  question: string
  answer: string
  knowledge_base_ids: string[]
  updated_at: string
}

// One of the user's own evaluation questions.
export interface GoldenQuestion {
  id: string
  query: string
  knowledge_base_ids: string[]
  evidence: string[]
  created_at: string
}

export const listFeedback = () => api.get<{ feedback: AnswerFeedback[] }>('/eval/feedback')

export const listGolden = () => api.get<{ queries: GoldenQuestion[] }>('/eval/golden')

export const addGolden = (messageId: string, query: string, evidence: string[]) =>
  api.post<GoldenQuestion>('/eval/golden', { message_id: messageId, query, evidence })

export const deleteGolden = (id: string) => api.delete(`/eval/golden/${id}`)
