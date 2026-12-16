import api from './client'

export interface EvalQueryResult {
  query: string
  retrieved: number
  first_relevant_rank: number
  relevant: boolean
  preview?: string[]
  error?: string
}

export interface EvalReport {
  total_queries: number
  evaluated: number
  skipped: number
  hit_at_1: number
  hit_at_3: number
  hit_at_5: number
  mrr: number
  precision_at_5: number
  results: EvalQueryResult[]
}

export const getEvalReport = (kbIds: string[] = []) =>
  api.get<EvalReport>('/eval', {
    params: kbIds.length ? { kb_ids: kbIds.join(',') } : undefined,
  })

export interface EvalDataset {
  default_kb_ids?: string[]
  queries: { query: string; knowledge_base_ids?: string[]; evidence: string[] }[]
}

export const runUploadedEval = (dataset: EvalDataset, kbIds: string[] = []) =>
  api.post<EvalReport>('/eval', dataset, {
    params: kbIds.length ? { kb_ids: kbIds.join(',') } : undefined,
  })
