import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as chatApi from '../api/chat'
import type { Session, ReferenceItem } from '../types'
import { finishSteps, newId, pushStep, type ChatSource, type UIMessage } from '../components/chat/types'

export function referencesToSources(refs: ReferenceItem[] | undefined): ChatSource[] {
  return (refs ?? []).map((r, i) => ({
    n: i + 1,
    kind: 'document',
    title: r.document_title || (r.document_id ? `Document ${r.document_id.slice(0, 8)}` : 'Conversation context'),
    subtitle: [
      typeof r.chunk_index === 'number' ? `Chunk ${r.chunk_index}` : null,
      r.match_type && r.match_type !== 'vector' ? r.match_type : null,
    ]
      .filter(Boolean)
      .join(' · ') || undefined,
    snippet: r.content,
    score: typeof r.score === 'number' ? r.score : undefined,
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
          role: m.role,
          content: m.content,
          sources: refs && refs.length ? referencesToSources(refs) : undefined,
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

    const sessionId = currentSession.value.id
    const isFirstMessage = messages.value.length === 0

    messages.value.push({ id: newId(), role: 'user', content: query })
    messages.value.push({ id: newId(), role: 'assistant', content: '', steps: [] })
    // Keep the reactive proxy: if the user switches chats mid-answer, updates
    // land on this (now detached) message instead of the other chat's thread.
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
      { query, knowledge_base_ids: kbIds, model, provider },
      {
        onThinking: (label) => {
          refreshTitle()
          if (label) pushStep(assistant, label)
        },
        onStream: (content) => {
          assistant.content += content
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
    stopStreaming,
    reset,
  }
})
