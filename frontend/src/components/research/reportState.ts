import type { ReportEvent, ReportSource, ReportStats, ReportStatus } from '../../api/deepResearch'

export type SectionState =
  | 'queued'
  | 'searching'
  | 'reading'
  | 'noting'
  | 'checking'
  | 'deepening'
  | 'writing'
  | 'done'
  | 'failed'
  /** Unfinished when the report was cancelled; neutral, unlike 'failed'. */
  | 'stopped'

export interface LiveSection {
  index: number
  heading: string
  goal: string
  state: SectionState
  detail: string
  sourceIds: number[]
  markdown: string
}

export interface LiveReport {
  lastSeq: number
  status: ReportStatus
  title: string
  sections: LiveSection[]
  sources: Map<number, ReportSource>
  stats: Partial<ReportStats>
  /** Raw streamed intro+conclusion text; use introDisplay() to render it. */
  intro: string
  error: string
  done: boolean
}

export function initialLiveReport(): LiveReport {
  return {
    lastSeq: 0,
    status: 'queued',
    title: '',
    sections: [],
    sources: new Map(),
    stats: {},
    intro: '',
    error: '',
    done: false,
  }
}

const MARKER = ':::conclusion'

/**
 * The assembly stream carries intro and conclusion split by a ":::conclusion"
 * line. For the live preview, show the marker as a paragraph break and hide a
 * marker that is still arriving.
 */
export function introDisplay(raw: string): string {
  let out = raw.replace(/\s*:::conclusion[ \t]*\r?\n?/g, '\n\n')
  // A partially streamed marker at the very end (":::", ":::conc") is hidden.
  for (let n = MARKER.length - 1; n >= 3; n--) {
    if (out.endsWith(MARKER.slice(0, n))) return out.slice(0, -n).trimEnd()
  }
  return out
}

/** Applies one event to s in place. Idempotent per seq; deltas (seq 0) always append. */
export function applyEvent(s: LiveReport, e: ReportEvent): void {
  if (e.seq > 0) {
    if (e.seq <= s.lastSeq) return
    s.lastSeq = e.seq
  }
  const d = e.data ?? {}
  switch (e.type) {
    case 'status':
      if (d.status) s.status = d.status
      if (d.status === 'cancelled') s.done = true
      break
    case 'plan':
      s.title = d.title ?? s.title
      s.sections = (d.sections ?? []).map((p: any, i: number) => ({
        index: p.index ?? i,
        heading: p.heading ?? '',
        goal: p.goal ?? '',
        state: 'queued' as SectionState,
        detail: '',
        sourceIds: [],
        markdown: '',
      }))
      break
    case 'section': {
      const sec = s.sections[d.index]
      if (sec) {
        sec.state = d.state
        sec.detail = d.detail ?? ''
      }
      break
    }
    case 'section_done': {
      const sec = s.sections[d.index]
      if (sec) sec.markdown = d.markdown ?? ''
      break
    }
    case 'source': {
      if (typeof d.id !== 'number') break
      s.sources.set(d.id, d as ReportSource)
      const sec = s.sections[d.section]
      if (sec && !sec.sourceIds.includes(d.id)) sec.sourceIds.push(d.id)
      break
    }
    case 'stats':
      s.stats = { ...d }
      break
    case 'delta':
      s.intro += d.content ?? ''
      break
    case 'complete':
      s.status = 'completed'
      s.done = true
      break
    case 'error':
      s.status = 'failed'
      s.error = d.message ?? 'Unknown error'
      s.done = true
      break
  }
}
