import { describe, expect, it, vi } from 'vitest'
import { downloadReport, streamReportEvents, type ReportEvent } from './deepResearch'

const apiGet = vi.fn()
vi.mock('./client', () => ({ default: { get: (...a: any[]) => apiGet(...a) } }))

vi.stubGlobal('localStorage', { getItem: () => null })
const enc = new TextEncoder()
function sse(text: string, status = 200): Response {
  return new Response(
    new ReadableStream({
      start(c) {
        c.enqueue(enc.encode(text))
        c.close()
      },
    }),
    { status }
  )
}
const frame = (seq: number, type: string, data: any = {}) => `data: ${JSON.stringify({ seq, type, data })}\n\n`

function run(responses: (() => Response | Promise<Response>)[], extra: { replayOnly?: boolean } = {}) {
  const urls: string[] = []
  const sleeps: number[] = []
  let last = 0
  const events: ReportEvent[] = []
  let i = 0
  const fetchFn = vi.fn(async (url: any) => {
    urls.push(String(url))
    const r = responses[Math.min(i++, responses.length - 1)]
    return r()
  }) as unknown as typeof fetch
  const ended = new Promise<void>((resolve) => {
    streamReportEvents(
      'r1',
      () => last,
      (e) => {
        events.push(e)
        if (e.seq > 0) last = e.seq
      },
      resolve,
      { fetchFn, sleep: async (ms) => void sleeps.push(ms), ...extra }
    )
  })
  return { ended, urls, sleeps, events }
}

describe('streamReportEvents', () => {
  it('stops at a terminal event and ignores ping comments', async () => {
    const r = run([() => sse(`: ping\n\n${frame(1, 'plan')}${frame(2, 'complete')}`)])
    await r.ended
    expect(r.events.map((e) => e.type)).toEqual(['plan', 'complete'])
    expect(r.urls).toHaveLength(1)
    expect(r.urls[0]).toContain('/research/reports/r1/events?after=0')
  })

  it('reconnects with after() when the stream ends without a terminal event', async () => {
    const r = run([() => sse(frame(1, 'plan') + frame(2, 'stats')), () => sse(frame(3, 'complete'))])
    await r.ended
    expect(r.urls[1]).toContain('after=2')
    expect(r.events.map((e) => e.seq)).toEqual([1, 2, 3])
  })

  it('replayOnly reads the log once and never reconnects', async () => {
    const r = run([() => sse(frame(1, 'plan') + frame(2, 'stats')), () => sse(frame(3, 'complete'))], { replayOnly: true })
    await r.ended
    expect(r.urls).toHaveLength(1)
    expect(r.events.map((e) => e.seq)).toEqual([1, 2])
    expect(r.sleeps).toEqual([])
    const f = run([() => sse('', 500)], { replayOnly: true })
    await f.ended
    expect(f.urls).toHaveLength(1)
  })

  it('treats status cancelled as terminal', async () => {
    const r = run([() => sse(frame(1, 'status', { status: 'cancelled' }))])
    await r.ended
    expect(r.urls).toHaveLength(1)
  })

  it('backs off 1s,2s,4s,8s and gives up after 5 failed attempts', async () => {
    const r = run([() => sse('', 500)])
    await r.ended
    expect(r.urls).toHaveLength(5)
    expect(r.sleeps).toEqual([1000, 2000, 4000, 8000])
  })

  it('resets the failure counter when an event arrives', async () => {
    const r = run([() => sse('', 500), () => sse('', 500), () => sse(frame(1, 'stats')), () => sse(frame(2, 'complete'))])
    await r.ended
    expect(r.sleeps).toEqual([1000, 2000, 1000])
    expect(r.urls).toHaveLength(4)
  })

  it('does not retry a 404', async () => {
    const r = run([() => sse('', 404)])
    await r.ended
    expect(r.urls).toHaveLength(1)
  })

  it('does not retry other 4xx but retries 429 and 5xx', async () => {
    const a = run([() => sse('', 400)])
    await a.ended
    expect(a.urls).toHaveLength(1)
    const b = run([() => sse('', 429), () => sse(frame(1, 'complete'))])
    await b.ended
    expect(b.urls).toHaveLength(2)
  })
})

describe('downloadReport', () => {
  it('revokes the object URL only after the download had time to start', async () => {
    vi.useFakeTimers()
    try {
      apiGet.mockResolvedValue({ data: new Blob(['# hi']), headers: { 'content-disposition': 'attachment; filename="r.md"' } })
      const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:x')
      const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
      const a = { href: '', download: '', click: vi.fn(), remove: vi.fn() }
      vi.stubGlobal('document', { createElement: () => a, body: { appendChild: vi.fn() } })
      await downloadReport('r1', 'fallback.md')
      expect(create).toHaveBeenCalled()
      expect(a.click).toHaveBeenCalled()
      expect(a.download).toBe('r.md')
      expect(revoke).not.toHaveBeenCalled()
      vi.advanceTimersByTime(1000)
      expect(revoke).toHaveBeenCalledWith('blob:x')
    } finally {
      vi.useRealTimers()
    }
  })
})
