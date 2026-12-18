import type { ReportSource, ReportStatus, ResearchReport } from '../../api/deepResearch'
import type { ChatSource } from '../chat/types'
import { hostname } from '../chat/types'
import type { LiveReport, LiveSection, SectionState } from './reportState'

/** Only http(s) URLs may become links. */
export function safeUrl(url?: string): string | undefined {
  return url && /^https?:\/\//i.test(url.trim()) ? url.trim() : undefined
}

export function toChatSources(sources: ReportSource[]): ChatSource[] {
  return sources.map((s) => ({
    n: s.id,
    title: s.title || s.url || s.kb_name || `Source ${s.id}`,
    subtitle: s.kind === 'web' ? (s.url ? hostname(s.url) : undefined) : s.kb_name || undefined,
    snippet: s.snippet,
    url: s.kind === 'web' ? safeUrl(s.url) : undefined,
    kind: s.kind === 'kb' ? 'document' : 'web',
  }))
}

/**
 * State label for a section row. The server's reading detail is already a phrase
 * ("Reading 4 pages") and the done detail is the note count ("7 notes").
 */
export function sectionLabel(sec: Pick<LiveSection, 'state' | 'detail' | 'sourceIds'>): string {
  switch (sec.state) {
    case 'queued':
      return 'Queued'
    case 'searching':
      return 'Searching…'
    case 'reading':
      return sec.detail ? `${sec.detail}…` : 'Reading pages…'
    case 'noting':
      return 'Taking notes…'
    case 'checking':
      return 'Checking for gaps'
    case 'deepening':
      return 'Digging deeper…'
    case 'writing':
      return 'Writing…'
    case 'done':
      return sec.detail ? `✓ ${sec.detail} · ${pluralSources(sec.sourceIds.length)}` : `✓ ${pluralSources(sec.sourceIds.length)}`
    case 'failed':
      return 'Failed'
    case 'stopped':
      return 'Stopped'
  }
}

export function pluralSources(n: number): string {
  return `${n} source${n === 1 ? '' : 's'}`
}

/** Cancelled reports show unfinished sections as neutral "Stopped"; failed ones as "Failed". */
export function endedState(status: string): SectionState {
  return status === 'cancelled' ? 'stopped' : 'failed'
}

function isUnfinished(state: SectionState, status: string): boolean {
  return isActiveState(state) || (status === 'cancelled' && state === 'queued')
}

export function isActiveState(s: SectionState): boolean {
  return s !== 'queued' && s !== 'done' && s !== 'failed' && s !== 'stopped'
}

/** Formats elapsed milliseconds as mm:ss (minutes may exceed 59). */
export function formatElapsed(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000))
  const m = Math.floor(total / 60)
  const s = total % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

/**
 * The "mm:ss" shown in the progress header, or null when there is nothing
 * honest to show. A running/queued report ticks from created_at; an ended one
 * shows the run's duration_ms when recorded (> 0), else completed_at minus
 * created_at, else nothing.
 */
export function elapsedLabel(
  report: Pick<ResearchReport, 'created_at' | 'completed_at'>,
  stats: Partial<{ duration_ms: number }> | undefined,
  running: boolean,
  now: number,
): string | null {
  const created = new Date(report.created_at).getTime()
  if (running) return Number.isNaN(created) ? null : formatElapsed(now - created)
  if (stats?.duration_ms && stats.duration_ms > 0) return formatElapsed(stats.duration_ms)
  if (report.completed_at) {
    const d = new Date(report.completed_at).getTime() - created
    if (Number.isFinite(d) && d > 0) return formatElapsed(d)
  }
  return null
}

export function sourcesLabel(mode: string): string {
  return mode === 'web' ? 'Web' : mode === 'kb' ? 'Knowledge bases' : 'Web + knowledge bases'
}

/**
 * Drops the leading `# title` line and the `> query · preset · ...` blockquote the
 * backend puts at the top of report_md; the reader shows its own header.
 */
export function stripReportHeader(markdown: string): string {
  const lines = markdown.split('\n')
  let i = 0
  while (i < lines.length && lines[i].trim() === '') i++
  if (i >= lines.length || !/^# /.test(lines[i])) return markdown
  i++
  while (i < lines.length && lines[i].trim() === '') i++
  while (i < lines.length && lines[i].startsWith('>')) i++
  while (i < lines.length && lines[i].trim() === '') i++
  return lines.slice(i).join('\n')
}

/** Mirrors the backend slug rule: lowercase, non-alphanumeric runs to "-", trimmed, at most 60 chars. */
export function slugFromTitle(title: string): string {
  let s = title.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '')
  if (s.length > 60) s = s.slice(0, 60).replace(/-+$/g, '')
  return s || 'research-report'
}

export function wordCount(markdown: string): number {
  return markdown.split(/\s+/).filter(Boolean).length
}

/** Highest source id seen so far, so citation chips in section previews cover every source. */
export function maxSourceId(sources: Map<number, ReportSource>): number {
  let max = 0
  for (const id of sources.keys()) if (id > max) max = id
  return max
}

export function statsLine(live: Pick<LiveReport, 'sources' | 'stats'>): string {
  const searches = (live.stats.web_searches ?? 0) + (live.stats.kb_searches ?? 0)
  return `${pluralSources(live.sources.size)} · ${live.stats.pages_read ?? 0} pages read · ${searches} searches`
}

const ACTIVE_STATUSES = ['queued', 'running']

export function reportEnded(report: ResearchReport): boolean {
  return !ACTIVE_STATUSES.includes(report.status)
}

/** A report can be deleted from the UI once its run is no longer queued or running. */
export function canDeleteReport(status: ReportStatus): boolean {
  return !ACTIVE_STATUSES.includes(status)
}

/** Copy shown before the plan arrives: a queued run is waiting for a server slot. */
export function planningLabel(status: ReportStatus): string {
  return status === 'queued' ? 'Waiting for a free slot…' : 'Planning the report…'
}

/** A finished report whose event log is still being replayed (nothing to show yet). */
export function isReplaying(report: ResearchReport, live: LiveReport): boolean {
  return reportEnded(report) && !live.done && live.sections.length === 0 && live.sources.size === 0
}

/**
 * The state the progress view renders. For a report that already ended, the
 * report's own status wins over replayed status events. Once the run is over
 * (live.done, not completed) a section still in an active state was cut off
 * (e.g. by a server restart, which logs no terminal event), so it shows as failed.
 * Only when the replay has finished with an empty event log are sections and sources rebuilt from the persisted
 * outline and source list.
 */
export function effectiveLive(report: ResearchReport, live: LiveReport): LiveReport {
  const ended = reportEnded(report)
  const done = live.done || ended
  if (live.sections.length > 0 || live.sources.size > 0 || !live.done) {
    const status = ended ? report.status : live.status || report.status
    const cutOff = live.done && status !== 'completed'
    const sections = cutOff
      ? live.sections.map((s) => (isUnfinished(s.state, status) ? { ...s, state: endedState(status) } : s))
      : live.sections
    return { ...live, sections, done, status }
  }
  const sources = new Map<number, ReportSource>(report.sources.map((s) => [s.id, s]))
  const sections: LiveSection[] = (report.outline?.sections ?? []).map((p, i) => {
    const index = p.index ?? i
    const sourceIds = report.sources.filter((s) => s.section === index).map((s) => s.id)
    return {
      index,
      heading: p.heading,
      goal: p.goal,
      state: sourceIds.length > 0 ? 'done' : report.status === 'cancelled' ? 'stopped' : 'queued',
      detail: '',
      sourceIds,
      markdown: '',
    }
  })
  return {
    ...live,
    status: report.status,
    title: live.title || report.outline?.title || report.title,
    sections,
    sources,
    stats: report.stats,
    error: live.error || report.error,
    done: true,
  }
}
