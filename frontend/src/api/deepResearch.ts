import api from './client'

export type Preset = 'quick' | 'standard' | 'deep'
export type SourcesMode = 'web' | 'kb' | 'both'
export type ReportStatus = 'queued' | 'running' | 'completed' | 'failed' | 'cancelled'

export interface ReportSource {
  id: number
  kind: 'web' | 'kb'
  title: string
  url?: string
  kb_name?: string
  snippet: string
  section: number
}

export interface ReportStats {
  web_searches: number
  kb_searches: number
  pages_read: number
  notes: number
  llm_calls: number
  words: number
  duration_ms: number
  capped: boolean
}

export interface ResearchReport {
  id: string
  query: string
  title: string
  preset: Preset
  sources_mode: SourcesMode
  kb_ids: string[]
  search_provider: string
  llm_provider: string
  llm_model: string
  status: ReportStatus
  /** The persisted plan event: sections carry index/heading/goal (no queries). */
  outline: { title: string; sections: { index?: number; heading: string; goal: string; queries?: string[] }[] } | null
  report_md?: string
  sources: ReportSource[]
  stats: Partial<ReportStats>
  error: string
  created_at: string
  updated_at: string
  completed_at?: string | null
}

export interface ReportEvent {
  seq: number
  type: string
  data: any
}

export interface CreateReportInput {
  query: string
  preset: Preset
  sources_mode: SourcesMode
  kb_ids: string[]
  search_provider: string
  provider: string
  model: string
}

export class ApiBusyError extends Error {
  constructor(public reportId: string) {
    super('A deep research run is already in progress')
    this.name = 'ApiBusyError'
  }
}

export const createReport = async (input: CreateReportInput): Promise<ResearchReport> => {
  try {
    const { data } = await api.post<ResearchReport>('/research/reports', input)
    return data
  } catch (err: any) {
    if (err?.response?.status === 409 && err.response.data?.report_id) {
      throw new ApiBusyError(err.response.data.report_id)
    }
    throw err
  }
}

export const listReports = async (): Promise<ResearchReport[]> => {
  const { data } = await api.get<ResearchReport[]>('/research/reports')
  return data ?? []
}

export const getReport = async (id: string): Promise<ResearchReport> => {
  const { data } = await api.get<ResearchReport>(`/research/reports/${id}`)
  return data
}

export const cancelReport = async (id: string): Promise<void> => {
  await api.post(`/research/reports/${id}/cancel`)
}

export const deleteReport = async (id: string): Promise<void> => {
  await api.delete(`/research/reports/${id}`)
}

export const downloadReport = async (id: string, fallbackName: string): Promise<void> => {
  const res = await api.get(`/research/reports/${id}/download`, { responseType: 'blob' })
  const cd: string = res.headers?.['content-disposition'] ?? ''
  const name = /filename="?([^";]+)"?/.exec(cd)?.[1] ?? fallbackName
  const url = URL.createObjectURL(res.data as Blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.appendChild(a)
  a.click()
  a.remove()
  // Revoking right away can cancel the download in some browsers.
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

/** True for the events after which the server sends nothing more. */
export function isTerminalEvent(e: ReportEvent): boolean {
  return e.type === 'complete' || e.type === 'error' || (e.type === 'status' && e.data?.status === 'cancelled')
}

export interface StreamOptions {
  fetchFn?: typeof fetch
  sleep?: (ms: number) => Promise<void>
  /** Read the log once and stop: no reconnect when it ends (for reports already finished). */
  replayOnly?: boolean
}

const MAX_FAILED_ATTEMPTS = 5
const sleepMs = (ms: number) => new Promise<void>((r) => setTimeout(r, ms))

/**
 * Follows a report's SSE stream, reconnecting with after() whenever it ends
 * without a terminal event (the server drops slow subscribers). onEnd fires
 * once when the stream finishes, is abandoned, or can't be reached; not after close().
 */
export function streamReportEvents(
  id: string,
  after: () => number,
  onEvent: (e: ReportEvent) => void,
  onEnd: () => void,
  opts: StreamOptions = {}
): { close: () => void } {
  const doFetch = opts.fetchFn ?? ((...a: Parameters<typeof fetch>) => fetch(...a))
  const sleep = opts.sleep ?? sleepMs
  const controller = new AbortController()
  let closed = false
  let ended = false
  const end = () => {
    if (ended || closed) return
    ended = true
    onEnd()
  }

  const headers: Record<string, string> = {}
  const token = localStorage.getItem('token')
  if (token) headers['Authorization'] = `Bearer ${token}`

  /** Reads one connection. Returns whether events arrived and whether to stop for good. */
  async function connect(): Promise<{ gotEvent: boolean; stop: boolean }> {
    let gotEvent = false
    let response: Response
    try {
      response = await doFetch(`/api/v1/research/reports/${encodeURIComponent(id)}/events?after=${after()}`, {
        headers,
        signal: controller.signal,
      })
    } catch {
      return { gotEvent, stop: false }
    }
    if (response.status === 404 || response.status === 401) return { gotEvent, stop: true }
    if (response.status >= 400 && response.status < 500 && response.status !== 408 && response.status !== 429) {
      return { gotEvent, stop: true }
    }
    const reader = response.ok ? response.body?.getReader() : undefined
    if (!reader) return { gotEvent, stop: false }

    const decoder = new TextDecoder()
    let buffer = ''
    try {
      while (!closed) {
        const { done, value } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split('\n')
        buffer = lines.pop() || ''
        for (const line of lines) {
          if (closed) return { gotEvent, stop: true }
          if (!line.startsWith('data: ')) continue // ": ping" comments, blank separators
          let ev: ReportEvent
          try {
            ev = JSON.parse(line.slice(6))
          } catch {
            continue
          }
          gotEvent = true
          onEvent(ev)
          if (isTerminalEvent(ev)) return { gotEvent, stop: true }
        }
      }
    } catch {
      // aborted or network error: fall through to the reconnect decision
    }
    return { gotEvent, stop: false }
  }

  ;(async () => {
    let failures = 0
    while (!closed) {
      const { gotEvent, stop } = await connect()
      if (closed) return
      if (stop || opts.replayOnly) break
      failures = gotEvent ? 0 : failures + 1
      if (failures >= MAX_FAILED_ATTEMPTS) break
      await sleep(Math.min(10000, 1000 * 2 ** Math.max(0, failures - 1)))
    }
    end()
  })()

  return {
    close: () => {
      closed = true
      controller.abort()
    },
  }
}
