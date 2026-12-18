import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { streamResearch, type WebSource } from '../api/research'
import { useAuthStore } from './auth'
import { finishSteps, hostname, newId, pushStep, type ChatSource, type UIMessage } from '../components/chat/types'
import { splitFollowups } from '../components/chat/markdown'

export interface ResearchSession {
  id: string
  title: string
  created_at: string
  updated_at: string
  messages: UIMessage[]
}

export interface ResearchOptions {
  provider?: string
  model?: string
  searchProvider?: string
}

/** Research threads live in the browser (the endpoint also serves signed-out users). */
const STORAGE_PREFIX = 'kb.research.v1:'
const MAX_SESSIONS = 50

function webToSources(sources: WebSource[]): ChatSource[] {
  return sources.map((s, i) => ({
    n: i + 1,
    kind: 'web',
    title: s.title || hostname(s.url),
    subtitle: hostname(s.url),
    snippet: s.snippet,
    url: s.url,
  }))
}

function titleFrom(query: string) {
  const t = query.trim().replace(/\s+/g, ' ')
  return t.length > 60 ? `${t.slice(0, 57)}…` : t
}

export const useResearchStore = defineStore('research', () => {
  const auth = useAuthStore()
  const sessions = ref<ResearchSession[]>([])
  const currentId = ref<string | null>(null)
  const streamingSessionId = ref<string | null>(null)
  let abortController: AbortController | null = null

  // Scope threads per signed-in user; wait until the user is known.
  const storageKey = computed(() => {
    if (!auth.isAuthenticated) return `${STORAGE_PREFIX}guest`
    return auth.user?.id ? `${STORAGE_PREFIX}${auth.user.id}` : null
  })

  const currentSession = computed(() => sessions.value.find((s) => s.id === currentId.value) ?? null)
  const messages = computed(() => currentSession.value?.messages ?? [])
  const streaming = computed(
    () => !!streamingSessionId.value && streamingSessionId.value === currentId.value
  )
  const busy = computed(() => !!streamingSessionId.value)

  function load(key: string) {
    try {
      const parsed = JSON.parse(localStorage.getItem(key) || '[]') as ResearchSession[]
      for (const s of parsed) s.messages.forEach(finishSteps)
      sessions.value = parsed
    } catch {
      sessions.value = []
    }
    currentId.value = null
  }

  // Debounced: a streaming answer changes the list on every token.
  let saveTimer: ReturnType<typeof setTimeout> | undefined
  function persist(key = storageKey.value) {
    if (!key) return
    try {
      localStorage.setItem(key, JSON.stringify(sessions.value.slice(0, MAX_SESSIONS)))
    } catch {
      // storage full or unavailable: keep working in memory
    }
  }
  watch(
    sessions,
    () => {
      clearTimeout(saveTimer)
      saveTimer = setTimeout(() => persist(), 400)
    },
    { deep: true }
  )

  watch(
    storageKey,
    (key, oldKey) => {
      // Flush pending changes to the previous user's slot before switching.
      if (oldKey) {
        clearTimeout(saveTimer)
        persist(oldKey)
      }
      if (key) load(key)
    },
    { immediate: true }
  )

  function startNew() {
    currentId.value = null
  }

  function select(id: string) {
    currentId.value = id
  }

  function rename(id: string, title: string) {
    const s = sessions.value.find((x) => x.id === id)
    if (s) s.title = title
  }

  function remove(id: string) {
    if (streamingSessionId.value === id) stop()
    sessions.value = sessions.value.filter((s) => s.id !== id)
    if (currentId.value === id) currentId.value = null
  }

  function send(query: string, opts: ResearchOptions) {
    if (busy.value) return

    let session = currentSession.value
    if (!session) {
      const now = new Date().toISOString()
      sessions.value.unshift({ id: newId(), title: titleFrom(query), created_at: now, updated_at: now, messages: [] })
      session = sessions.value[0] // reactive proxy
      currentId.value = session.id
    } else {
      // Most recently used thread first
      const idx = sessions.value.indexOf(session)
      sessions.value.splice(idx, 1)
      sessions.value.unshift(session)
      session = sessions.value[0]
    }
    session.updated_at = new Date().toISOString()

    const history = session.messages
      .filter((m) => !m.error && m.content)
      .map((m) => ({ role: m.role, content: splitFollowups(m.content).body }))

    session.messages.push({ id: newId(), role: 'user', content: query })
    session.messages.push({ id: newId(), role: 'assistant', content: '', steps: [] })
    const assistant = session.messages[session.messages.length - 1]
    const sessionId = session.id
    streamingSessionId.value = sessionId

    const done = () => {
      finishSteps(assistant)
      if (streamingSessionId.value === sessionId) streamingSessionId.value = null
      abortController = null
    }

    abortController = streamResearch(
      {
        query,
        model: opts.model || undefined,
        provider: opts.provider || undefined,
        search_provider: opts.searchProvider || undefined,
        history,
      },
      {
        onThinking: (label) => label && pushStep(assistant, label),
        onWebSources: (sources) => {
          assistant.sources = webToSources(sources)
        },
        onStream: (content) => {
          assistant.content += content
        },
        onComplete: done,
        onError: (error) => {
          assistant.error = error
          done()
        },
      }
    )
  }

  function stop() {
    if (abortController) {
      abortController.abort()
      abortController = null
    }
    const s = sessions.value.find((x) => x.id === streamingSessionId.value)
    const last = s?.messages[s.messages.length - 1]
    if (last) finishSteps(last)
    streamingSessionId.value = null
  }

  return {
    sessions,
    currentId,
    currentSession,
    messages,
    streaming,
    busy,
    startNew,
    select,
    rename,
    remove,
    send,
    stop,
  }
})
