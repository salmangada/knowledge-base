import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const api = vi.hoisted(() => ({
  listSections: vi.fn(), getSection: vi.fn(), listFiles: vi.fn(), uploadFile: vi.fn(), deleteSection: vi.fn(),
}))
vi.mock('../api/graph', () => api)
const deleteDocument = vi.hoisted(() => vi.fn())
vi.mock('../api/documents', () => ({ deleteDocument }))

import { useGraphStore } from './graph'

const section = (id: string, over = {}) => ({ id, name: id, files: 0, counts: {}, reviews: 0, ...over }) as any
const file = (status: string, id = 'f1') => ({ id, status }) as any
const answer = (...files: any[]) => api.listFiles.mockResolvedValue({ data: { documents: files, total: files.length } })

describe('graph store', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    setActivePinia(createPinia())
    for (const f of [...Object.values(api), deleteDocument]) f.mockReset()
    api.getSection.mockImplementation(async (id: string) => ({ data: section(id) }))
  })
  afterEach(() => vi.useRealTimers())

  it('refreshes files and counts while a file is being read, then stops', async () => {
    answer(file('processing'))
    const store = useGraphStore()
    await store.open('s1')
    expect(api.listFiles).toHaveBeenCalledTimes(1)

    answer(file('ready'))
    api.getSection.mockResolvedValue({ data: section('s1', { counts: { person: 1 } }) })
    await vi.advanceTimersByTimeAsync(3000)
    expect(store.files[0].status).toBe('ready')
    expect(store.section?.counts).toEqual({ person: 1 })

    await vi.advanceTimersByTimeAsync(60_000)
    expect(api.listFiles).toHaveBeenCalledTimes(2)
  })

  it('keeps one loop when the section is opened again during a round', async () => {
    answer(file('processing'))
    const store = useGraphStore()
    await store.open('s1')
    let finish = (_: unknown) => {}
    api.listFiles.mockReturnValueOnce(new Promise((resolve) => (finish = resolve)))
    await vi.advanceTimersByTimeAsync(2500) // a round is waiting for its answer
    await store.open('s1')
    finish({ data: { documents: [file('processing')], total: 1 } })
    api.listFiles.mockClear()
    await vi.advanceTimersByTimeAsync(2500)
    expect(api.listFiles).toHaveBeenCalledTimes(1)
  })

  it('ignores the files of a section that is no longer open', async () => {
    let finish = (_: unknown) => {}
    api.listFiles.mockReturnValueOnce(new Promise((resolve) => (finish = resolve)))
    const store = useGraphStore()
    const first = store.open('s1')
    answer(file('ready', 'of-s2'))
    await store.open('s2')
    finish({ data: { documents: [file('ready', 'of-s1')], total: 1 } })
    await first
    expect(store.files.map((f) => f.id)).toEqual(['of-s2'])
  })

  it('says why an upload failed and goes on with the next file', async () => {
    answer()
    const store = useGraphStore()
    await store.open('s1')
    api.uploadFile.mockRejectedValueOnce({ response: { data: { error: 'already in this section' } } }).mockResolvedValueOnce({ data: file('pending') })
    await store.uploadFiles([{ name: 'a.pdf', size: 1 }, { name: 'b.pdf', size: 1 }] as File[])
    expect(store.uploads.map((u) => [u.name, u.status, u.error])).toEqual([['a.pdf', 'error', 'already in this section'], ['b.pdf', 'done', undefined]])
  })

  it('goes back a page when the last file of a page is deleted', async () => {
    answer(file('ready'))
    const store = useGraphStore()
    await store.open('s1')
    await store.fetchFiles(2)
    await store.removeFile('f1')
    expect(api.listFiles).toHaveBeenLastCalledWith('s1', 1, 50)
  })
})
