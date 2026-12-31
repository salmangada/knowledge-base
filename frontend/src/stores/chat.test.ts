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
  rateAnswer: vi.fn(),
  clearRating: vi.fn(),
}))
vi.mock('../api/chat', () => chatApi)
vi.mock('../api/documents', () => ({}))
vi.mock('../api/settings', () => ({ getSettings: vi.fn(), updateSettings: vi.fn() }))
vi.mock('../api/auth', () => ({ login: vi.fn(), register: vi.fn(), getMe: vi.fn() }))

import { referencesToSources, useChatStore } from './chat'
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

describe('an answer as it arrives', () => {
  it('forgets a draft the model took back', () => {
    const store = streamingStore()
    const { onStream } = chatApi.streamChat.mock.lastCall![2]
    onStream('The owner is ')
    onStream('not stated.')
    expect(store.messages[1].content).toBe('The owner is not stated.')
    onStream('', true)
    expect(store.messages[1].content).toBe('')
    onStream('Team Heron [2].')
    expect(store.messages[1].content).toBe('Team Heron [2].')
  })
})

describe('the tools an answer used', () => {
  const call = { tool: 'search_knowledge_base', input: 'Which team owns slot-sync?' }

  it('counts the calls as they are made', () => {
    const store = streamingStore()
    expect(store.messages[1].toolCalls).toEqual([])
    const { onToolCall } = chatApi.streamChat.mock.lastCall![2]
    onToolCall(call)
    onToolCall({ ...call, input: 'Team Heron' })
    expect(store.messages[1].toolCalls).toEqual([call, { ...call, input: 'Team Heron' }])
  })

  it('knows them after a reload, and says nothing about older answers', async () => {
    chatApi.getSessionMessages.mockResolvedValue({
      data: {
        messages: [
          { id: 'q', role: 'user', content: 'q', tool_calls: null },
          { id: 'old', role: 'assistant', content: 'a', tool_calls: null },
          { id: 'none', role: 'assistant', content: 'a', tool_calls: [] },
          { id: 'one', role: 'assistant', content: 'a', tool_calls: [call] },
        ],
      },
    })
    const store = useChatStore()
    await store.selectSession(session)
    expect(store.messages.map((m) => m.toolCalls)).toEqual([undefined, undefined, [], [call]])
  })
})

describe('document sources', () => {
  const ref = { content: 'x', document_id: 'd1', document_title: 'Kafka.pdf', chunk_id: 'c1', chunk_index: 7, score: 0.03 }
  const label = (extra: object) => referencesToSources([{ ...ref, ...extra }])[0].subtitle

  it('are labelled with their section and page', () => {
    expect(label({ section: 'Retention', page: 12, match_type: 'keyword' })).toBe('Retention · p. 12')
    expect(label({ page: 12 })).toBe('p. 12')
    expect(label({ section: 'Retention' })).toBe('Retention')
  })

  it('say what they are when they have no place', () => {
    expect(label({ match_type: 'document' })).toBe('Whole document')
    expect(label({ match_type: 'summary' })).toBe('Summary')
    expect(label({ match_type: 'excerpts' })).toBe('Excerpts')
    expect(label({ match_type: 'graph', chunk_id: '' })).toBe('Knowledge graph')
    expect(label({ match_type: 'keyword' })).toBe('Passage 8')
  })

  it('preview plain text', () => {
    const content = '<!-- PAGE 1 -->\n\n# **Orion** Manual\n\n- Use `kb_name` in [Setup](https://x.test)'
    const [s] = referencesToSources([{ ...ref, content }])
    expect(s.snippet).toBe('Orion Manual - Use kb_name in Setup')
    expect(s.cited?.text).toBe(content)
  })

  it('say where to open them', () => {
    const [s, summary, graph] = referencesToSources([
      { ...ref, page: 12 },
      { ...ref, match_type: 'summary' },
      { ...ref, document_id: '', chunk_id: '', match_type: 'graph' },
    ])
    expect(s.documentId).toBe('d1')
    expect(s.cited).toEqual({ chunkId: 'c1', chunkIndex: 7, page: 12, text: 'x', summary: false })
    expect(summary.cited?.summary).toBe(true)
    expect(graph.documentId).toBeUndefined()
  })
})

describe('asking the last question again', () => {
  const saved = [
    { id: 'q1', role: 'user', content: 'first', status: 'complete' },
    { id: 'a1', role: 'assistant', content: 'one', status: 'complete' },
    { id: 'q2', role: 'user', content: 'second', status: 'complete' },
    { id: 'a2', role: 'assistant', content: 'bad', status: 'complete', rating: 'down' },
  ]
  const loaded = async (messages: any[] = saved) => {
    chatApi.getSessionMessages.mockResolvedValue({ data: { messages } })
    const store = useChatStore()
    store.sessions = [session]
    await store.selectSession(session)
    return store
  }
  const request = () => chatApi.streamChat.mock.lastCall![1]
  const callbacks = () => chatApi.streamChat.mock.lastCall![2]

  it('replaces the last turn', async () => {
    const store = await loaded()
    store.askAgain('second, better', ['kb1'], 'm', 'p')
    expect(store.messages.map((m) => m.content)).toEqual(['first', 'one', 'second, better', ''])
    expect(request()).toEqual({ query: 'second, better', knowledge_base_ids: ['kb1'], model: 'm', provider: 'p', replace: 'q2' })
  })

  it('does not replace anything for a new question', async () => {
    const store = await loaded()
    store.sendMessage('third', ['kb1'])
    expect(store.messages).toHaveLength(6)
    expect(request().replace).toBeUndefined()
  })

  it('works on an answer that was just stopped', () => {
    const store = streamingStore()
    callbacks().onTurn({ question_id: 'q9', answer_id: 'a9' })
    store.stopStreaming()
    expect(store.messages[1].savedId).toBe('a9')
    store.askAgain('hi', ['kb1'])
    expect(store.messages).toHaveLength(2)
    expect(request().replace).toBe('q9')
  })

  it('still replaces the old turn when the first try never reached the server', async () => {
    const store = await loaded()
    store.askAgain('second', ['kb1'])
    callbacks().onError('Failed to fetch')
    store.askAgain('second', ['kb1'])
    expect(store.messages).toHaveLength(4)
    expect(request().replace).toBe('q2')
  })

  it('names the chat again when its only question changes', async () => {
    chatApi.listSessions.mockResolvedValue({ data: [{ ...session, title: 'first, better' }] })
    const store = await loaded(saved.slice(0, 2))
    store.askAgain('first, better', ['kb1'])
    callbacks().onThinking('Searching your knowledge base')
    await vi.waitFor(() => expect(store.sessions[0].title).toBe('first, better'))
  })

  it('does nothing while an answer is streaming', () => {
    const store = streamingStore()
    chatApi.streamChat.mockClear()
    store.askAgain('hi', ['kb1'])
    expect(chatApi.streamChat).not.toHaveBeenCalled()
    expect(store.messages).toHaveLength(2)
  })
})

describe('rating an answer', () => {
  const answered = async (rating?: string) => {
    chatApi.getSessionMessages.mockResolvedValue({
      data: { messages: [{ id: 'a1', role: 'assistant', content: 'one', status: 'complete', rating }] },
    })
    const store = useChatStore()
    await store.selectSession(session)
    return store
  }
  beforeEach(() => {
    chatApi.rateAnswer.mockReset().mockResolvedValue({})
    chatApi.clearRating.mockReset().mockResolvedValue({})
  })

  it('shows the saved rating and changes it', async () => {
    const store = await answered('up')
    expect(store.messages[0].rating).toBe('up')
    await store.rate(store.messages[0], 'down', 'Not correct')
    expect(chatApi.rateAnswer).toHaveBeenCalledWith('a1', 'down', 'Not correct')
    expect(store.messages[0].rating).toBe('down')
  })

  it('takes a rating back', async () => {
    const store = await answered('up')
    await store.rate(store.messages[0], undefined)
    expect(chatApi.clearRating).toHaveBeenCalledWith('a1')
    expect(store.messages[0].rating).toBeUndefined()
  })

  it('puts the old rating back when saving fails', async () => {
    chatApi.rateAnswer.mockRejectedValue(new Error('offline'))
    const store = await answered('up')
    await expect(store.rate(store.messages[0], 'down')).rejects.toThrow('offline')
    expect(store.messages[0].rating).toBe('up')
  })
})
