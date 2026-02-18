import api from './client'
import type { Session, Message, ChatRequest, SSEEvent } from '../types'

// Sessions
export const createSession = (title: string, knowledgeBaseId?: string) =>
  api.post<Session>('/sessions', { title, knowledge_base_id: knowledgeBaseId })

export const listSessions = () =>
  api.get<Session[]>('/sessions')

export const updateSession = (id: string, title: string) =>
  api.put<Session>(`/sessions/${id}`, { title })

export const deleteSession = (id: string) =>
  api.delete(`/sessions/${id}`)

export const getSessionMessages = (id: string, limit = 100) =>
  api.get<{ messages: Message[] }>(`/sessions/${id}/messages`, { params: { limit } })

// Chat with SSE streaming
export const streamChat = (
  sessionId: string,
  request: ChatRequest,
  callbacks: {
    onStream: (content: string) => void
    onReferences: (refs: any) => void
    onComplete: () => void
    onError: (error: string) => void
  }
): AbortController => {
  const controller = new AbortController()
  const token = localStorage.getItem('token')

  fetch(`/api/v1/chat/${sessionId}`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(request),
    signal: controller.signal,
  })
    .then(async (response) => {
      if (!response.ok) {
        const error = await response.json()
        callbacks.onError(error.error || 'Chat request failed')
        return
      }

      const reader = response.body?.getReader()
      if (!reader) {
        callbacks.onError('No response body')
        return
      }

      const decoder = new TextDecoder()
      let buffer = ''

      while (true) {
        const { done, value } = await reader.read()
        if (done) break

        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split('\n')
        buffer = lines.pop() || ''

        for (const line of lines) {
          if (line.startsWith('data: ')) {
            try {
              const event: SSEEvent = JSON.parse(line.slice(6))
              switch (event.type) {
                case 'stream':
                  callbacks.onStream(event.data.content || '')
                  break
                case 'references':
                  callbacks.onReferences(event.data)
                  break
                case 'complete':
                  callbacks.onComplete()
                  break
                case 'error':
                  callbacks.onError(event.data.message || 'Unknown error')
                  break
              }
            } catch {
              // Skip malformed events
            }
          }
        }
      }

      callbacks.onComplete()
    })
    .catch((err) => {
      if (err.name !== 'AbortError') {
        callbacks.onError(err.message)
      }
    })

  return controller
}

// Search
export const searchKnowledge = (query: string, knowledgeBaseIds: string[], topK?: number) =>
  api.post('/search', { query, knowledge_base_ids: knowledgeBaseIds, top_k: topK })
