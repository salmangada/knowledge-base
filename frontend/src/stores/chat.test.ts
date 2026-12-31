import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {}, removeItem: () => {} })

const controllers: AbortController[] = []
const chatApi = vi.hoisted(() => ({
  createSession: vi.fn(),
  listSessions: vi.fn(),
  updateSession: vi.fn(),
  deleteSession: vi.fn(),
  getSessionMessages: vi.fn(),
  streamChat: vi.fn(),
}))
vi.mock('../api/chat', () => chatApi)
vi.mock('../api/documents', () => ({}))
vi.mock('../api/settings', () => ({ getSettings: vi.fn(), updateSettings: vi.fn() }))
vi.mock('../api/auth', () => ({ login: vi.fn(), register: vi.fn(), getMe: vi.fn() }))

import { useChatStore } from './chat'
import { useAuthStore } from './auth'

const session = { id: 's1', title: 'A chat', knowledge_base_id: 'kb1', created_at: '', updated_at: '' } as any

function streamingStore() {
  const store = useChatStore()
  store.sessions = [session]
  store.currentSession = session
  store.sendMessage('hi', ['kb1'])
  return store
}

beforeEach(() => {
  chatApi.listSessions.mockReset().mockResolvedValue({ data: [] })
  setActivePinia(createPinia())
  controllers.length = 0
  chatApi.streamChat.mockImplementation(() => {
    const c = new AbortController()
    controllers.push(c)
    return c
  })
})

describe('chat store', () => {
  it('reset aborts the stream and clears sessions and messages', () => {
    const store = streamingStore()
    expect(store.busy).toBe(true)
    expect(store.messages.length).toBe(2)
    store.reset()
    expect(controllers[0].signal.aborted).toBe(true)
    expect(store.busy).toBe(false)
    expect(store.sessions).toEqual([])
    expect(store.currentSession).toBeNull()
    expect(store.messages).toEqual([])
  })

  it('logout resets the chat store', () => {
    const store = streamingStore()
    useAuthStore().logout()
    expect(controllers[0].signal.aborted).toBe(true)
    expect(store.sessions).toEqual([])
    expect(store.currentSession).toBeNull()
    expect(store.messages).toEqual([])
  })
})

describe('how an answer ended', () => {
  const load = async (...messages: any[]) => {
    chatApi.getSessionMessages.mockResolvedValue({ data: { messages } })
    const store = useChatStore()
    await store.selectSession(session)
    return store.messages
  }

  it('marks a stopped answer after a reload and keeps its sources', async () => {
    const [m] = await load({
      id: 'm1', role: 'assistant', content: 'Seven', status: 'stopped',
      references: '[{"document_id":"d1","chunk_id":"c1","content":"x","score":1}]',
    })
    expect(m.stopped).toBe(true)
    expect(m.error).toBeUndefined()
    expect(m.sources).toHaveLength(1)
  })

  it('shows a failed answer as an error after a reload', async () => {
    const [cut, empty] = await load(
      { id: 'm1', role: 'assistant', content: 'Seven', status: 'failed' },
      { id: 'm2', role: 'assistant', content: '', status: 'failed' }
    )
    expect(cut.error).toBe('An error cut this answer short.')
    expect(empty.error).toBe('This answer failed. Ask again to retry.')
  })

  it('leaves complete answers alone', async () => {
    const [m] = await load({ id: 'm1', role: 'assistant', content: 'Done', status: 'complete' })
    expect(m.stopped).toBeUndefined()
    expect(m.error).toBeUndefined()
  })

  it('marks the answer when the user presses stop', () => {
    const store = streamingStore()
    store.stopStreaming()
    expect(store.messages[1].stopped).toBe(true)
  })

  it('names a new chat as soon as the server has the question, even if it is stopped', async () => {
    chatApi.listSessions.mockResolvedValue({ data: [{ ...session, title: 'hi' }] })
    const store = streamingStore()
    const callbacks = chatApi.streamChat.mock.lastCall![2]
    callbacks.onThinking('Searching your knowledge base')
    callbacks.onThinking('Writing the answer')
    store.stopStreaming()
    await vi.waitFor(() => expect(store.sessions[0].title).toBe('hi'))
    expect(chatApi.listSessions).toHaveBeenCalledTimes(1)
  })

  it('does not mark a finished answer when stop is called later', () => {
    const store = streamingStore()
    chatApi.streamChat.mock.lastCall![2].onComplete()
    store.stopStreaming()
    expect(store.messages[1].stopped).toBeUndefined()
  })
})
