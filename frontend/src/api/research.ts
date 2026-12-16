import type { SSEEvent } from '../types'

export interface ResearchRequest {
  query: string
  model?: string
  provider?: string
  search_provider?: string
}

export interface WebSource {
  title: string
  url: string
  snippet: string
}

export const streamResearch = (
  request: ResearchRequest,
  callbacks: {
    onStream: (content: string) => void
    onWebSources: (sources: WebSource[]) => void
    onThinking: (content: string) => void
    onComplete: () => void
    onError: (error: string) => void
  }
): AbortController => {
  const controller = new AbortController()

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
        const error = await response.json()
        callbacks.onError(error.error || 'Research request failed')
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
