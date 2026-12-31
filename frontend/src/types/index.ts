export interface User {
  id: string
  email: string
  name: string
  created_at: string
}

export interface KnowledgeBase {
  id: string
  user_id: string
  name: string
  description: string
  type: string
  doc_count: number
  created_at: string
  updated_at: string
}

export interface ResumeProfile {
  id: string
  document_id: string
  knowledge_base_id: string
  candidate_name: string
  email: string
  phone: string
  summary: string
  skills: string[]
  experience: { company: string; role: string; duration: string; description: string }[]
  education: { institution: string; degree: string; year: string }[]
  certifications: string[]
  created_at: string
}

export interface Document {
  id: string
  knowledge_base_id: string
  title: string
  file_name: string
  file_type: string
  file_size: number
  // paused: waits until resumed; error_message gives the reason.
  status: 'awaiting_key' | 'pending' | 'processing' | 'ready' | 'failed' | 'paused'
  // Last finished processing stage: '' (none yet), 'parsed', 'enriched', 'embedded', 'summarized'.
  stage?: '' | 'parsed' | 'enriched' | 'embedded' | 'summarized'
  error_message?: string
  chunk_count: number
  // Model calls of the latest processing (questions, summary, profile), retries included.
  llm_calls?: number
  created_at: string
}

// One run of one processing stage, as recorded in the document's trace.
export interface IngestStep {
  stage: 'parse' | 'copy' | 'questions' | 'embed' | 'summarize' | 'finalize' | string
  attempt: number
  started_at: string
  duration_ms: number
  status: 'ok' | 'failed' | 'stopped' | 'skipped' | 'paused'
  error?: string
  model_calls?: number
  // Stage-specific facts: parser, pages, chunks, calls, why it was skipped.
  detail?: Record<string, string | number>
}

export interface DocumentSection {
  seq: number
  title: string
  first_chunk: number
  last_chunk: number
  summary: string
}

// How far a document's chunks have been processed.
export interface ChunkProgress {
  chunks: number
  embedded: number
  with_questions: number
}

export interface DocumentOverview {
  document: Document
  summary: string
  sections: DocumentSection[]
  trace: IngestStep[]
  progress: ChunkProgress
}

export interface ChunkPage {
  chunks: Chunk[]
  total: number
  offset: number
  limit: number
}

export interface Session {
  id: string
  title: string
  knowledge_base_id?: string
  created_at: string
  updated_at: string
}

export interface Message {
  id: string
  session_id: string
  role: 'user' | 'assistant'
  content: string
  references?: string
  /** How an answer ended; stopped and failed ones keep the text written so far. */
  status?: 'complete' | 'stopped' | 'failed'
  /** What the user thought of the answer. */
  rating?: 'up' | 'down'
  /** Tools the model used for the answer; null when not known. */
  tool_calls?: ToolCall[] | null
  created_at: string
}

export interface ToolCall {
  tool: string
  /** What the tool was asked. */
  input: string
}

export interface ChatRequest {
  query: string
  knowledge_base_ids: string[]
  model?: string
  provider?: string
  /** Id of the chat's last question, to ask this one in its place. */
  replace?: string
}

export interface Chunk {
  id: string
  document_id: string
  knowledge_base_id: string
  content: string
  chunk_index: number
  token_count: number
  metadata: string
  created_at: string
}

export interface SSEEvent {
  type: 'turn' | 'stream' | 'references' | 'thinking' | 'complete' | 'error' | 'web_sources' | 'tool_call'
  data: any
}

export interface ReferenceItem {
  content: string
  document_id: string
  document_title?: string
  knowledge_base_id?: string
  chunk_id: string
  chunk_index?: number
  page?: number
  section?: string
  match_type?: string
  score: number
}
