import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'

vi.stubGlobal('localStorage', { getItem: () => null, setItem: () => {}, removeItem: () => {} })

const streams: { id: string; onEvent: (e: any) => void; onEnd: () => void; closed: boolean; opts?: any }[] = []
const getReport = vi.fn()
const listReports = vi.fn(async (): Promise<any[]> => [])
vi.mock('../api/deepResearch', async (orig) => {
  const real = await orig<typeof import('../api/deepResearch')>()
  return {
    ...real,
    getReport: (id: string) => getReport(id),
    listReports: () => listReports(),
    streamReportEvents: (id: string, _after: () => number, onEvent: any, onEnd: any, opts?: any) => {
      const s = { id, onEvent, onEnd, closed: false, opts }
      streams.push(s)
      return { close: () => void (s.closed = true) }
    },
  }
})

vi.mock('../api/documents', () => ({}))
vi.mock('../api/settings', () => ({ getSettings: vi.fn(), updateSettings: vi.fn() }))
vi.mock('../api/auth', () => ({ login: vi.fn(), register: vi.fn(), getMe: vi.fn() }))

import { useDeepResearchStore, LOAD_FAILED, LOST_CONNECTION } from './deepResearch'
import { useAuthStore } from './auth'

const rep = (id: string, status = 'running') => ({ id, status, error: '' })
const flush = () => new Promise((r) => setTimeout(r, 0))

beforeEach(() => {
  setActivePinia(createPinia())
  streams.length = 0
  getReport.mockReset()
  listReports.mockReset()
  listReports.mockResolvedValue([])
})

describe('deepResearch store', () => {
  it('overlapping open: the latest wins and only its stream stays open', async () => {
    let resolveA!: (v: any) => void
    getReport.mockImplementation((id: string) =>
      id === 'A' ? new Promise((r) => (resolveA = r)) : Promise.resolve(rep('B'))
    )
    const st = useDeepResearchStore()
    const pa = st.open('A')
    await st.open('B')
    resolveA(rep('A'))
    await pa
    expect(st.current?.id).toBe('B')
    expect(streams.filter((s) => !s.closed).map((s) => s.id)).toEqual(['B'])
    expect(st.loading).toBe(false)
  })

  it('ignores events from a stream closed by close/reopen', async () => {
    getReport.mockResolvedValue(rep('A'))
    const st = useDeepResearchStore()
    await st.open('A')
    const old = streams[0]
    await st.open('A')
    old.onEvent({ seq: 0, type: 'delta', data: { content: 'x' } })
    streams[1].onEvent({ seq: 0, type: 'delta', data: { content: 'y' } })
    expect(st.live.intro).toBe('y')
  })

  it.each([
    ['error', { message: 'boom' }],
    ['status', { status: 'cancelled' }],
  ])('%s terminal event refreshes the report', async (type, data) => {
    getReport.mockResolvedValue(rep('A'))
    const st = useDeepResearchStore()
    await st.open('A')
    getReport.mockClear()
    streams[0].onEvent({ seq: 1, type, data })
    await flush()
    expect(getReport).toHaveBeenCalledWith('A')
  })

  it('surfaces a lost connection when the stream gives up on a running report', async () => {
    getReport.mockResolvedValue(rep('A'))
    const st = useDeepResearchStore()
    await st.open('A')
    streams[0].onEnd()
    await flush()
    expect(st.live.error).toBe(LOST_CONNECTION)
    expect(st.live.done).toBe(false)
    await st.open('A')
    expect(st.live.error).toBe('')
  })

  it('replays a failed report once, rebuilding sections without a lost-connection error', async () => {
    getReport.mockResolvedValue({ ...rep('F', 'failed'), error: 'Interrupted by a server restart' })
    const st = useDeepResearchStore()
    await st.open('F')
    expect(streams).toHaveLength(1)
    expect(streams[0].opts).toEqual({ replayOnly: true })
    const ev = (seq: number, type: string, data: any) => streams[0].onEvent({ seq, type, data })
    ev(1, 'plan', { title: 'T', sections: [{ index: 0, heading: 'A', goal: 'g' }] })
    ev(2, 'section_done', { index: 0, markdown: '## A\n\nbody' })
    ev(3, 'section', { index: 0, state: 'done', detail: '2 notes' })
    // The log has no terminal event (server restart), then the stream ends.
    streams[0].onEnd()
    await flush()
    expect(st.live.sections[0].markdown).toBe('## A\n\nbody')
    expect(st.live.done).toBe(true)
    expect(st.live.status).toBe('failed')
    expect(st.live.error).toBe('Interrupted by a server restart')
    expect(getReport).toHaveBeenCalledTimes(1)
  })

  it('flags a failed final refetch after complete', async () => {
    getReport.mockResolvedValueOnce(rep('A'))
    const st = useDeepResearchStore()
    await st.open('A')
    getReport.mockRejectedValueOnce(new Error('net'))
    streams[0].onEvent({ seq: 1, type: 'complete', data: {} })
    await flush()
    expect(st.live.done).toBe(true)
    expect(st.live.error).toBe(LOAD_FAILED)
  })

  it('does not stream a completed report', async () => {
    getReport.mockResolvedValue(rep('C', 'completed'))
    await useDeepResearchStore().open('C')
    expect(streams).toHaveLength(0)
  })

  it('close() during a pending open cancels it', async () => {
    let resolveA!: (v: any) => void
    getReport.mockImplementation(() => new Promise((r) => (resolveA = r)))
    const st = useDeepResearchStore()
    const pa = st.open('A')
    st.close()
    resolveA(rep('A'))
    await pa
    expect(st.current).toBeNull()
    expect(streams).toHaveLength(0)
    expect(st.loading).toBe(false)
  })

  it('polls the report list every 10s while a listed report is active, then stops', async () => {
    vi.useFakeTimers()
    try {
      listReports.mockResolvedValue([{ id: 'A', status: 'running' }])
      const st = useDeepResearchStore()
      st.startPolling()
      await st.fetchReports()
      listReports.mockClear()
      listReports.mockResolvedValue([{ id: 'A', status: 'completed' }])
      await vi.advanceTimersByTimeAsync(10000)
      expect(listReports).toHaveBeenCalledTimes(1)
      expect(st.reports[0].status).toBe('completed')
      await vi.advanceTimersByTimeAsync(30000)
      expect(listReports).toHaveBeenCalledTimes(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('stopPolling ends polling and an unpolled store never polls', async () => {
    vi.useFakeTimers()
    try {
      listReports.mockResolvedValue([{ id: 'A', status: 'queued' }])
      const st = useDeepResearchStore()
      await st.fetchReports()
      listReports.mockClear()
      await vi.advanceTimersByTimeAsync(20000)
      expect(listReports).not.toHaveBeenCalled()
      st.startPolling()
      await vi.advanceTimersByTimeAsync(10000)
      expect(listReports).toHaveBeenCalledTimes(1)
      st.stopPolling()
      await vi.advanceTimersByTimeAsync(30000)
      expect(listReports).toHaveBeenCalledTimes(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('pruneKbIds drops knowledge bases that no longer exist', () => {
    const st = useDeepResearchStore()
    st.kbIds = ['a', 'gone', 'b']
    st.pruneKbIds(['a', 'b', 'c'])
    expect(st.kbIds).toEqual(['a', 'b'])
  })

  it('reset closes the stream and clears reports, current and live', async () => {
    getReport.mockResolvedValue(rep('A'))
    listReports.mockResolvedValue([rep('A')])
    const st = useDeepResearchStore()
    await st.fetchReports()
    await st.open('A')
    st.live.sections = [{ heading: 'x' } as any]
    expect(streams[0].closed).toBe(false)
    st.reset()
    expect(streams[0].closed).toBe(true)
    expect(st.reports).toEqual([])
    expect(st.current).toBeNull()
    expect(st.live.sections).toEqual([])
    expect(st.loading).toBe(false)
  })

  it('logout resets the deep research store', async () => {
    getReport.mockResolvedValue(rep('A'))
    listReports.mockResolvedValue([rep('A')])
    const st = useDeepResearchStore()
    await st.fetchReports()
    await st.open('A')
    useAuthStore().logout()
    expect(streams[0].closed).toBe(true)
    expect(st.reports).toEqual([])
    expect(st.current).toBeNull()
  })

  it('a source mode forced to kb is not saved, and the choice returns with an engine', async () => {
    const setItem = vi.spyOn(localStorage, 'setItem')
    const st = useDeepResearchStore()
    st.sourcesMode = 'both'
    await nextTick()
    expect(setItem).toHaveBeenCalledWith('kb.research.sourcesMode', '"both"')
    setItem.mockClear()

    st.setWebAvailable(false)
    await nextTick()
    expect(st.sourcesMode).toBe('kb')
    expect(setItem).not.toHaveBeenCalledWith('kb.research.sourcesMode', '"kb"')

    st.setWebAvailable(true)
    await nextTick()
    expect(st.sourcesMode).toBe('both')
    setItem.mockRestore()
  })

  it('a kb choice made by the user is kept when an engine appears', async () => {
    const st = useDeepResearchStore()
    st.sourcesMode = 'kb'
    st.setWebAvailable(false)
    st.setWebAvailable(true)
    await nextTick()
    expect(st.sourcesMode).toBe('kb')
  })
})
