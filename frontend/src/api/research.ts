import type { SSEEvent } from '../types'
import api from './client'

export interface ResearchRequest {
  query: string
  model?: string
  provider?: string
  search_provider?: string
  /** Earlier turns of this research thread, so follow-up questions have context. */
  history?: { role: 'user' | 'assistant'; content: string }[]
}

export interface WebSource {
  title: string
  url: string
  snippet: string
}

export const streamResearch = (
  request: ResearchRequest,
  cb: {
    onStream: (content: string) => void
    onWebSources: (sources: WebSource[]) => void
    onThinking: (content: string) => void
    onComplete: () => void
    onError: (error: string) => void
  }
): AbortController => {
  const controller = new AbortController()
  // complete/error must fire exactly once, however the stream ends.
  let finished = false
  const callbacks = {
    ...cb,
    onComplete: () => {
      if (finished) return
      finished = true
      cb.onComplete()
    },
    onError: (error: string) => {
      if (finished) return
      finished = true
      cb.onError(error)
    },
  }

  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }
  const token = localStorage.getItem('token')
  if (token) {
    headers['Authorization'] = `Bearer ${token}`
  }

  fetch('/api/v1/research/chat', {
    method: 'POST',
    headers,
    body: JSON.stringify(request),
    signal: controller.signal,
  })
    .then(async (response) => {
      if (!response.ok) {
        const error = await response.json().catch(() => ({}))
        callbacks.onError(
          error.error ||
            (response.status === 404
              ? 'Add a search key in Settings'
              : `Research request failed (${response.status})`)
        )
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
                case 'web_sources':
                  callbacks.onWebSources(event.data.sources || [])
                  break
                case 'thinking':
                  callbacks.onThinking(event.data.content || '')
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

export interface Availability {
  id: string
  name: string
  available: boolean
  reason?: 'no_key' | 'not_configured'
}

export const listSearchProviders = async (): Promise<Availability[]> => {
  const { data } = await api.get<Availability[]>('/research/providers')
  return Array.isArray(data) ? data : []
}
