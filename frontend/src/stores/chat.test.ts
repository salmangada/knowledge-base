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
