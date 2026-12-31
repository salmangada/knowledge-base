import api from './client'

/** The chat's answer to one question, graded against the reference answer. */
export interface AnswerGrade {
  answer: string
  verdict?: 'correct' | 'missing' | 'incorrect'
  reason?: string
  faithfulness?: number
  unsupported?: string[]
  context_recall?: number
  not_retrieved?: string[]
  failed_at?: 'search' | 'answer'
  /** What the chat looked up in a second search before answering. */
  second_search?: string
  error?: string
}

export interface EvalQueryResult {
  query: string
  type?: string
  /** No evidence to look for, so it is left out of the search metrics. */
  unscored?: boolean
  retrieved: number
  first_relevant_rank: number
  reranked_first_relevant_rank?: number
  relevant: boolean
  missing?: string[]
  context_hit?: boolean
  preview?: string[]
  answer?: AnswerGrade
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
  recall_at_5?: number
}

/** Whether the facts reach the text the chat model reads. */
export interface ContextMetrics {
  evaluated: number
  hits: number
  recall: number
  avg_chars: number
}

export interface AnswerMetrics {
  graded: number
  failed?: number
  correct: number
  missing: number
  incorrect: number
  score: number
  faithfulness: number
  context_recall: number
  search_failures: number
  answer_failures: number
  second_searches?: number
  unanswerable?: number
  unanswerable_correct?: number
  error?: string
}

export interface TypeScore {
  type: string
  questions: number
  scored: number
  hit_at_5: number
  mrr: number
  context_hits?: number
  graded?: number
  correct?: number
  not_found?: number
  incorrect?: number
}

export interface EvalReport {
  total_queries: number
  skipped: number
  unscored?: number
  retrieval: EvalMetrics
  reranked?: EvalMetrics
  context?: ContextMetrics
  answers?: AnswerMetrics
  by_type?: TypeScore[]
  results: EvalQueryResult[]
}

export const getEvalReport = (kbIds: string[] = []) =>
  api.get<EvalReport>('/eval', {
    params: kbIds.length ? { kb_ids: kbIds.join(',') } : undefined,
    timeout: 300000,
  })

export interface EvalDataset {
  default_kb_ids?: string[]
  queries: {
    query: string
    knowledge_base_ids?: string[]
    /** Wordings of the one fact a passage must have; any of them counts. */
    evidence?: string[]
    /** Every fact the answer needs, each as one wording or several. */
    facts?: (string | string[])[]
    expected_answer?: string
    question_type?: string
    unanswerable?: boolean
  }[]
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

export const createEvalJob = (kbIds: string[] = [], dataset?: EvalDataset, datasetName?: string, gradeAnswers = false) =>
  api.post<EvalJob>('/eval/jobs', { kb_ids: kbIds, dataset, dataset_name: datasetName, grade_answers: gradeAnswers })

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
