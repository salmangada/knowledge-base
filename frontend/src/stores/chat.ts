import { defineStore } from 'pinia'
import { ref } from 'vue'
import * as chatApi from '../api/chat'
import type { Session, ReferenceItem } from '../types'

interface ChatMessage {
  role: 'user' | 'assistant'
  content: string
  references?: ReferenceItem[]
}

export const useChatStore = defineStore('chat', () => {
  const sessions = ref<Session[]>([])
  const currentSession = ref<Session | null>(null)
  const messages = ref<ChatMessage[]>([])
  const streaming = ref(false)
  const loadingMessages = ref(false)
  const currentReferences = ref<ReferenceItem[]>([])
  let abortController: AbortController | null = null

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

  async function selectSession(session: Session) {
    currentSession.value = session
    messages.value = []
    currentReferences.value = []

    // Load messages from backend
    loadingMessages.value = true
    try {
      const { data } = await chatApi.getSessionMessages(session.id)
      const msgs = data.messages || []
      messages.value = msgs.map((m: any) => ({
        role: m.role,
        content: m.content,
        references: m.references ? (typeof m.references === 'string' ? JSON.parse(m.references) : m.references) : undefined,
      }))
    } catch (err) {
      console.error('Failed to load messages:', err)
    } finally {
      loadingMessages.value = false
    }
  }

  async function renameSession(id: string, title: string) {
    try {
      const { data } = await chatApi.updateSession(id, title)
      const idx = sessions.value.findIndex((s) => s.id === id)
      if (idx !== -1) {
        sessions.value[idx] = data
      }
      if (currentSession.value?.id === id) {
        currentSession.value = data
      }
    } catch (err) {
      console.error('Failed to rename session:', err)
    }
  }

  async function deleteSessionById(id: string) {
    await chatApi.deleteSession(id)
    sessions.value = sessions.value.filter((s) => s.id !== id)
    if (currentSession.value?.id === id) {
      currentSession.value = null
      messages.value = []
    }
  }

  function sendMessage(query: string, kbIds: string[], model?: string, provider?: string) {
    if (!currentSession.value || streaming.value) return

    const isFirstMessage = messages.value.length === 0

    // Add user message
    messages.value.push({ role: 'user', content: query })

    // Add placeholder for assistant
    messages.value.push({ role: 'assistant', content: '' })
    const assistantIdx = messages.value.length - 1

    streaming.value = true
    currentReferences.value = []

    const sessionId = currentSession.value.id

    abortController = chatApi.streamChat(
      sessionId,
      { query, knowledge_base_ids: kbIds, model, provider },
      {
        onStream: (content: string) => {
          messages.value[assistantIdx].content += content
        },
        onReferences: (data: any) => {
          currentReferences.value = data.references || []
          messages.value[assistantIdx].references = currentReferences.value
        },
        onComplete: () => {
          streaming.value = false
          // Refresh session title after first message (auto-titled by backend)
          if (isFirstMessage) {
            refreshSessionTitle(sessionId)
          }
        },
        onError: (error: string) => {
          messages.value[assistantIdx].content += `\n\n**Error:** ${error}`
          streaming.value = false
        },
      }
    )
  }

  async function refreshSessionTitle(sessionId: string) {
    try {
      await fetchSessions()
      const updated = sessions.value.find((s) => s.id === sessionId)
      if (updated && currentSession.value?.id === sessionId) {
        currentSession.value = updated
      }
    } catch {
      // ignore
    }
  }

  function stopStreaming() {
    if (abortController) {
      abortController.abort()
      abortController = null
      streaming.value = false
    }
  }

  return {
    sessions,
    currentSession,
    messages,
    streaming,
    loadingMessages,
    currentReferences,
    fetchSessions,
    createSession,
    selectSession,
    renameSession,
    deleteSessionById,
    sendMessage,
    stopStreaming,
  }
})
