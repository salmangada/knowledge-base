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
