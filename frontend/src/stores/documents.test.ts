import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const api = vi.hoisted(() => ({
  listKnowledgeBases: vi.fn(),
  listDocuments: vi.fn(),
  processDocument: vi.fn(),
  pauseDocument: vi.fn(),
  startOverDocument: vi.fn(),
  resummarizeDocument: vi.fn(),
  processPending: vi.fn(),
  listProfiles: vi.fn(),
}))
vi.mock('../api/documents', () => api)
vi.mock('../api/settings', () => ({ getSettings: vi.fn(), updateSettings: vi.fn() }))
vi.mock('../api/auth', () => ({ login: vi.fn(), register: vi.fn(), getMe: vi.fn() }))

import { uploadProblem, useDocumentStore } from './documents'
import { useToastStore } from './toast'
import { useAuthStore } from './auth'

const kb = { id: 'kb1', name: 'KB', description: '', type: 'general', doc_count: 1 } as any
const doc = (status: string, id = 'd1') => ({ id, status, title: id, file_name: id }) as any

function setup(docs: any[] = [doc('awaiting_key')]) {
  const store = useDocumentStore()
  store.selectedKB = kb
  store.documents = docs
  api.listDocuments.mockResolvedValue({ data: { documents: docs, total: docs.length } })
  api.listKnowledgeBases.mockResolvedValue({ data: [kb] })
  return store
}

describe('uploadProblem', () => {
  it('accepts supported files and says what is wrong with others', () => {
    expect(uploadProblem('Report.DOCX', 10)).toBeNull()
    expect(uploadProblem('setup.exe', 10)).toBe('unsupported file type')
    expect(uploadProblem('noextension', 10)).toBe('unsupported file type')
    expect(uploadProblem('a.pdf', 0)).toBe('file is empty')
    expect(uploadProblem('a.pdf', 51 * 1024 * 1024)).toBe('larger than 50 MB')
  })

  it('says how to upload an old Word file', () => {
    expect(uploadProblem('Contract.doc', 10)).toContain('save it as .docx')
  })
})

describe('documents store', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: vi.fn(), removeItem: vi.fn() })
    setActivePinia(createPinia())
    Object.values(api).forEach((f) => f.mockReset())
  })
  afterEach(() => vi.useRealTimers())

  it('awaiting_key does not count as active', () => {
    const store = setup([doc('awaiting_key')])
    expect(store.hasActiveDocs).toBe(false)
    store.documents = [doc('pending')]
    expect(store.hasActiveDocs).toBe(true)
  })

  it('process replaces the row with the returned doc and starts polling', async () => {
    const store = setup()
    api.processDocument.mockResolvedValue({ data: doc('pending') })
    api.listDocuments.mockResolvedValue({ data: { documents: [doc('pending')], total: 1 } })
    await store.process('d1')
    expect(api.processDocument).toHaveBeenCalledWith('d1')
    expect(store.documents[0].status).toBe('pending')
    await vi.advanceTimersByTimeAsync(2600)
    expect(api.listDocuments).toHaveBeenCalled()
    store.stopPolling()
  })

  it('process 409 surfaces as a toast and does not throw', async () => {
    const store = setup()
    api.processDocument.mockRejectedValue({ response: { status: 409, data: { error: 'This document is already being processed' } } })
    await expect(store.process('d1')).resolves.toBeNull()
    expect(useToastStore().toasts.map((t) => t.body)).toContain('This document is already being processed')
    expect(store.processingIds).toEqual([])
  })

  it('pause and start over put the returned document in the list', async () => {
    const store = setup([doc('processing')])
    api.pauseDocument.mockResolvedValue({ data: doc('paused') })
    expect((await store.pause('d1'))?.status).toBe('paused')
    expect(store.documents[0].status).toBe('paused')
    api.startOverDocument.mockResolvedValue({ data: doc('pending') })
    await store.startOver('d1')
    expect(store.documents[0].status).toBe('pending')
    store.documents = [doc('ready')]
    api.resummarizeDocument.mockResolvedValue({ data: doc('pending') })
    await store.resummarize('d1')
    expect(store.documents[0].status).toBe('pending')
  })

  it('process 400 surfaces as a toast', async () => {
    const store = setup()
    api.processDocument.mockRejectedValue({ response: { status: 400, data: { error: 'Add your embedding key in Settings' } } })
    await store.process('d1')
    expect(useToastStore().toasts.map((t) => t.body)).toContain('Add your embedding key in Settings')
  })

  it('process 404 refreshes the list', async () => {
    const store = setup()
    api.processDocument.mockRejectedValue({ response: { status: 404, data: { error: 'not found' } } })
    await store.process('d1')
    expect(api.listDocuments).toHaveBeenCalled()
  })

  it('process ignores a second call while in flight', async () => {
    const store = setup()
    let resolve!: (v: any) => void
    api.processDocument.mockReturnValue(new Promise((r) => (resolve = r)))
    const p1 = store.process('d1')
    expect(store.processingIds).toEqual(['d1'])
    await store.process('d1')
    expect(api.processDocument).toHaveBeenCalledTimes(1)
    resolve({ data: doc('pending') })
    await p1
    expect(store.processingIds).toEqual([])
    store.stopPolling()
  })

  it('processPending returns the count, refetches and toasts', async () => {
    const store = setup()
    api.processPending.mockResolvedValue({ data: { started: 3 } })
    const n = await store.processPending('kb1')
    expect(n).toBe(3)
    expect(api.processPending).toHaveBeenCalledWith('kb1')
    expect(api.listDocuments).toHaveBeenCalled()
    expect(useToastStore().toasts.map((t) => t.title)).toContain('Started processing 3 documents')
    store.stopPolling()
  })

  it('processPending singular and error toast', async () => {
    const store = setup()
    api.processPending.mockResolvedValueOnce({ data: { started: 1 } })
    await store.processPending('kb1')
    expect(useToastStore().toasts.map((t) => t.title)).toContain('Started processing 1 document')
    api.processPending.mockRejectedValueOnce({ response: { status: 400, data: { error: 'Add your embedding key in Settings' } } })
    expect(await store.processPending('kb1')).toBe(0)
    expect(useToastStore().toasts.map((t) => t.body)).toContain('Add your embedding key in Settings')
    store.stopPolling()
  })

  it('reset clears state and logout calls it', () => {
    const store = setup()
    store.uploads.push({ id: 1, name: 'a', size: 1, progress: 0, status: 'uploading' })
    store.reset()
    expect(store.knowledgeBases).toEqual([])
    expect(store.selectedKB).toBeNull()
    expect(store.documents).toEqual([])
    expect(store.uploads).toEqual([])
    store.selectedKB = kb
    store.documents = [doc('ready')]
    useAuthStore().logout()
    expect(store.selectedKB).toBeNull()
    expect(store.documents).toEqual([])
  })

  it('keeps one refresh loop while documents process, never multiplying requests', async () => {
    const store = setup([doc('processing')])
    store.startPolling()
    store.startPolling() // a second start (upload, process, refetch) must not add a loop
    for (let i = 0; i < 12; i++) await vi.advanceTimersByTimeAsync(3000)
    // About one request per tick; the old loop doubled every tick (4000+ here).
    expect(api.listDocuments.mock.calls.length).toBeLessThanOrEqual(12)
    expect(api.listDocuments.mock.calls.length).toBeGreaterThan(0)
    store.stopPolling()
    const after = api.listDocuments.mock.calls.length
    await vi.advanceTimersByTimeAsync(60000)
    expect(api.listDocuments.mock.calls.length).toBe(after)
  })

  it('slows down while a long processing job runs', async () => {
    const store = setup([doc('processing')])
    store.startPolling()
    await vi.advanceTimersByTimeAsync(120000)
    // 2.5s steady polling would be 48 requests in two minutes.
    expect(api.listDocuments.mock.calls.length).toBeLessThan(25)
    store.stopPolling()
  })

  it('follows the newly selected knowledge base with a single loop', async () => {
    const store = setup([doc('processing')])
    store.startPolling()
    store.selectedKB = { ...kb, id: 'kb2' }
    for (let i = 0; i < 10; i++) await vi.advanceTimersByTimeAsync(3000)
    const kb2 = api.listDocuments.mock.calls.filter((c: any[]) => c[0] === 'kb2').length
    expect(kb2).toBeGreaterThan(0)
    expect(api.listDocuments.mock.calls.length).toBeLessThanOrEqual(10)
    store.stopPolling()
  })
})
