// Shared view-model for every chat-like surface (knowledge base chat, web research).

export interface ChatSource {
  /** 1-based number the model cites as [n]. */
  n: number
  title: string
  /** Secondary line: a hostname for web sources, chunk info for documents. */
  subtitle?: string
  snippet: string
  url?: string
  score?: number
  kind: 'document' | 'web'
}

export interface ChatStep {
  label: string
  status: 'active' | 'done'
}

export interface UIMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  sources?: ChatSource[]
  steps?: ChatStep[]
  error?: string
  /** The user stopped the answer, or left before it finished. */
  stopped?: boolean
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

export function hostname(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, '')
  } catch {
    return url
  }
}
