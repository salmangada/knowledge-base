// Shared view-model for every chat-like surface (knowledge base chat, web research).
import type { CitedPassage } from '../citation'
import type { ToolCall } from '../../types'

export interface ChatSource {
  /** 1-based number the model cites as [n]. */
  n: number
  title: string
  /** Secondary line: a hostname for web sources, section and page for documents. */
  subtitle?: string
  snippet: string
  url?: string
  score?: number
  kind: 'document' | 'web'
  /** The document to open for this source, and where in it. */
  documentId?: string
  cited?: CitedPassage
}

export interface ChatStep {
  label: string
  status: 'active' | 'done'
}

export type Rating = 'up' | 'down'

export interface UIMessage {
  id: string
  /** The id the server saved it under; unknown until it says so. */
  savedId?: string
  role: 'user' | 'assistant'
  content: string
  sources?: ChatSource[]
  steps?: ChatStep[]
  /** Tools the model used for this answer; unknown for older answers. */
  toolCalls?: ToolCall[]
  error?: string
  /** The user stopped the answer, or left before it finished. */
  stopped?: boolean
  rating?: Rating
}

export interface ChatSessionItem {
  id: string
  title: string
  updated_at?: string
  created_at: string
}

export function newId(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID()
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

/** Marks the current step done and starts a new one. */
export function pushStep(msg: UIMessage, label: string) {
  const steps = msg.steps ?? (msg.steps = [])
  const last = steps[steps.length - 1]
  if (last?.label === label) return
  for (const s of steps) s.status = 'done'
  steps.push({ label, status: 'active' })
}

export function finishSteps(msg: UIMessage) {
  msg.steps?.forEach((s) => (s.status = 'done'))
}

/** Whether an answer used tools, and how often. */
export function toolUseLabel(calls: ToolCall[]): string {
  const name = calls.every((c) => c.tool === 'search_knowledge_base') ? 'Search tool' : 'Tools'
  if (calls.length === 0) return `${name} not used`
  return `${name} used ${calls.length === 1 ? 'once' : `${calls.length} times`}`
}

export function hostname(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, '')
  } catch {
    return url
  }
}
