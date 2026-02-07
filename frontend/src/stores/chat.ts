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

    // Add user message
    messages.value.push({ role: 'user', content: query })

    // Add placeholder for assistant
    messages.value.push({ role: 'assistant', content: '' })
    const assistantIdx = messages.value.length - 1

    streaming.value = true
    currentReferences.value = []

    abortController = chatApi.streamChat(
      currentSession.value.id,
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
        },
        onError: (error: string) => {
          messages.value[assistantIdx].content += `\n\n**Error:** ${error}`
          streaming.value = false
        },
      }
    )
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
    currentReferences,
    fetchSessions,
    createSession,
    selectSession,
    deleteSessionById,
    sendMessage,
    stopStreaming,
  }
})
