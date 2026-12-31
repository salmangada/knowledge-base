import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as chatApi from '../api/chat'
import type { Session, ReferenceItem } from '../types'
import { finishSteps, newId, pushStep, type ChatSource, type Rating, type UIMessage } from '../components/chat/types'

/** What a source is when it has no section or page. */
const SOURCE_KINDS: Record<string, string> = {
  document: 'Whole document',
  summary: 'Summary',
  excerpts: 'Excerpts',
  graph: 'Knowledge graph',
}

function sourcePlace(r: ReferenceItem): string | undefined {
  const place = [r.section, r.page ? `p. ${r.page}` : null].filter(Boolean).join(' · ')
  if (place) return place
  if (r.match_type && SOURCE_KINDS[r.match_type]) return SOURCE_KINDS[r.match_type]
  return typeof r.chunk_index === 'number' ? `Passage ${r.chunk_index + 1}` : undefined
}

/** A passage without Markdown marks, for a preview. */
function plainText(markdown: string): string {
  return markdown
    .replace(/<!--[\s\S]*?-->/g, ' ')
    .replace(/\[([^\]]*)\]\([^)\s]*\)/g, '$1')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/\*\*|`|(?<![\p{L}\p{N}])_+(?=\S)|(?<=\S)_+(?![\p{L}\p{N}])/gu, '')
    .replace(/\s+/g, ' ')
    .trim()
}

export function referencesToSources(refs: ReferenceItem[] | undefined): ChatSource[] {
  return (refs ?? []).map((r, i) => ({
    n: i + 1,
    kind: 'document',
    title: r.document_title || (r.document_id ? `Document ${r.document_id.slice(0, 8)}` : 'Conversation context'),
    subtitle: sourcePlace(r),
    snippet: plainText(r.content),
    score: typeof r.score === 'number' ? r.score : undefined,
    documentId: r.document_id || undefined,
    cited: r.document_id
      ? { chunkId: r.chunk_id, chunkIndex: r.chunk_index ?? 0, page: r.page, text: r.content, summary: r.match_type === 'summary' }
      : undefined,
  }))
}

function parseReferences(raw: unknown): ReferenceItem[] | undefined {
  if (!raw) return undefined
  if (Array.isArray(raw)) return raw as ReferenceItem[]
  if (typeof raw === 'string') {
    try {
      const parsed = JSON.parse(raw)
      return Array.isArray(parsed) ? parsed : undefined
    } catch {
      return undefined
    }
  }
  return undefined
}

function failedText(content: string): string {
  return content ? 'An error cut this answer short.' : 'This answer failed. Ask again to retry.'
}

export const useChatStore = defineStore('chat', () => {
  const sessions = ref<Session[]>([])
  const currentSession = ref<Session | null>(null)
  const messages = ref<UIMessage[]>([])
  const loadingMessages = ref(false)
  /** Session whose answer is currently streaming (if any). */
  const streamingSessionId = ref<string | null>(null)
  let abortController: AbortController | null = null

  /** True while the current session's answer streams in. */
  const streaming = computed(
    () => !!streamingSessionId.value && streamingSessionId.value === currentSession.value?.id
  )
  /** True while any session is streaming; only one answer runs at a time. */
  const busy = computed(() => !!streamingSessionId.value)

  async function fetchSessions() {
    try {
      const { data } = await chatApi.listSessions()
      sessions.value = data || []
    } catch (err) {
      console.error('Failed to fetch sessions:', err)
      sessions.value = []
    }
  }

  async function createSession(title: string, kbId?: string) {
    const { data } = await chatApi.createSession(title, kbId)
    sessions.value.unshift(data)
    currentSession.value = data
    messages.value = []
    return data
  }

  /** Clears the thread; a session is created lazily on the first message. */
  function startNewChat() {
    currentSession.value = null
    messages.value = []
  }

  async function selectSession(session: Session) {
    if (currentSession.value?.id === session.id && messages.value.length > 0) return
    currentSession.value = session
    messages.value = []

    loadingMessages.value = true
    try {
      const { data } = await chatApi.getSessionMessages(session.id)
      if (currentSession.value?.id !== session.id) return // switched again meanwhile
      messages.value = (data.messages || []).map((m: any) => {
        const refs = parseReferences(m.references)
        return {
          id: m.id || newId(),
          savedId: m.id,
          role: m.role,
          content: m.content,
          rating: m.rating || undefined,
          sources: refs && refs.length ? referencesToSources(refs) : undefined,
          toolCalls: m.tool_calls ?? undefined,
          stopped: m.status === 'stopped' || undefined,
          error: m.status === 'failed' ? failedText(m.content) : undefined,
        }
      })
    } catch (err) {
      console.error('Failed to load messages:', err)
    } finally {
      if (currentSession.value?.id === session.id) loadingMessages.value = false
    }
  }

  async function renameSession(id: string, title: string) {
    try {
      const { data } = await chatApi.updateSession(id, title)
      const idx = sessions.value.findIndex((s) => s.id === id)
      if (idx !== -1) sessions.value[idx] = data
      if (currentSession.value?.id === id) currentSession.value = data
    } catch (err) {
      console.error('Failed to rename session:', err)
    }
  }

  async function deleteSessionById(id: string) {
    if (streamingSessionId.value === id) stopStreaming()
    await chatApi.deleteSession(id)
    sessions.value = sessions.value.filter((s) => s.id !== id)
    if (currentSession.value?.id === id) {
      currentSession.value = null
      messages.value = []
    }
  }

  function touchSession(id: string) {
    const idx = sessions.value.findIndex((s) => s.id === id)
    if (idx === -1) return
    const [s] = sessions.value.splice(idx, 1)
    s.updated_at = new Date().toISOString()
    sessions.value.unshift(s)
  }

  function sendMessage(query: string, kbIds: string[], model?: string, provider?: string) {
    if (!currentSession.value || busy.value) return
    ask(query, kbIds, model, provider)
  }

  /** Asks query in place of the last question, dropping that question's answer. */
  function askAgain(query: string, kbIds: string[], model?: string, provider?: string) {
    if (!currentSession.value || busy.value) return
    const last = messages.value.map((m) => m.role).lastIndexOf('user')
    if (last === -1) return
    const [question] = messages.value.splice(last)
    ask(query, kbIds, model, provider, question.savedId)
  }

  function ask(query: string, kbIds: string[], model?: string, provider?: string, replace?: string) {
    const sessionId = currentSession.value!.id
    const isFirstMessage = messages.value.length === 0

    // Until the server confirms, the question to replace is still the old one.
    messages.value.push({ id: newId(), savedId: replace, role: 'user', content: query })
    messages.value.push({ id: newId(), role: 'assistant', content: '', steps: [], toolCalls: [] })
    // Keep the reactive proxies: if the user switches chats mid-answer, updates
    // land on these (now detached) messages instead of the other chat's thread.
    const question = messages.value[messages.value.length - 2]
    const assistant = messages.value[messages.value.length - 1]

    streamingSessionId.value = sessionId
    touchSession(sessionId)

    // The server names a new chat when it saves the question, before its first event.
    let titleKnown = !isFirstMessage
    const refreshTitle = () => {
      if (titleKnown) return
      titleKnown = true
      refreshSessionTitle(sessionId)
    }

    const done = () => {
      refreshTitle()
      finishSteps(assistant)
      if (streamingSessionId.value === sessionId) streamingSessionId.value = null
      abortController = null
    }

    abortController = chatApi.streamChat(
      sessionId,
      { query, knowledge_base_ids: kbIds, model, provider, replace },
      {
        onTurn: (saved) => {
          question.savedId = saved.question_id
          assistant.savedId = saved.answer_id
        },
        onThinking: (label) => {
          refreshTitle()
          if (label) pushStep(assistant, label)
        },
        onStream: (content, reset) => {
          assistant.content = (reset ? '' : assistant.content) + content
        },
        onToolCall: (call) => {
          assistant.toolCalls?.push(call)
        },
        onReferences: (data) => {
          assistant.sources = referencesToSources(data.references)
        },
        onComplete: done,
        onError: (error) => {
          assistant.error = error
          done()
        },
      }
    )
  }

  /** Rates an answer; no rating takes the earlier one back. */
  async function rate(message: UIMessage, rating: Rating | undefined, reason = '') {
    if (!message.savedId) return
    const before = message.rating
    message.rating = rating
    try {
      if (rating) await chatApi.rateAnswer(message.savedId, rating, reason)
      else await chatApi.clearRating(message.savedId)
    } catch (err) {
      message.rating = before
      throw err
    }
  }

  async function refreshSessionTitle(sessionId: string) {
    try {
      const { data } = await chatApi.listSessions()
      const updated = (data || []).find((s) => s.id === sessionId)
      if (!updated) return
      const idx = sessions.value.findIndex((s) => s.id === sessionId)
      if (idx !== -1) sessions.value[idx] = { ...sessions.value[idx], title: updated.title }
      if (currentSession.value?.id === sessionId) {
        currentSession.value = { ...currentSession.value, title: updated.title }
      }
    } catch {
      // ignore
    }
  }

  function stopStreaming() {
    if (abortController) {
      abortController.abort()
      abortController = null
    }
    const last = messages.value[messages.value.length - 1]
    if (last && streaming.value) {
      finishSteps(last)
      last.stopped = true
    }
    streamingSessionId.value = null
  }

  /** Forgets everything of the signed-out user: any live answer, sessions and the thread. */
  function reset() {
    stopStreaming()
    sessions.value = []
    currentSession.value = null
    messages.value = []
    loadingMessages.value = false
  }

  return {
    sessions,
    currentSession,
    messages,
    streaming,
    busy,
    loadingMessages,
    fetchSessions,
    createSession,
    startNewChat,
    selectSession,
    renameSession,
    deleteSessionById,
    sendMessage,
    askAgain,
    rate,
    stopStreaming,
    reset,
  }
})
