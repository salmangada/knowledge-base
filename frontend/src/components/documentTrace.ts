import type { ChunkProgress, Document, IngestStep } from '../types'

const n = (v: unknown) => Number(v ?? 0)
const fmt = (v: unknown) => n(v).toLocaleString('en-US')

/** A duration in ms as "420 ms", "12.3 s", "21 min 4 s" or "1 h 5 min". */
export function formatDuration(ms: number): string {
  if (ms < 1000) return `${Math.max(0, Math.round(ms))} ms`
  const s = ms / 1000
  if (s < 60) return `${s < 10 ? s.toFixed(1) : Math.round(s)} s`
  const total = Math.round(s)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  if (h > 0) return m ? `${h} h ${m} min` : `${h} h`
  const rest = total % 60
  return rest ? `${m} min ${rest} s` : `${m} min`
}

export const STEP_LABELS: Record<string, string> = {
  parse: 'Parse',
  copy: 'Copy from another knowledge base',
  questions: 'Generate questions',
  embed: 'Embed',
  summarize: 'Summarize',
  finalize: 'Finalize',
}

export function stepLabel(step: IngestStep): string {
  return STEP_LABELS[step.stage] ?? step.stage
}

/** Short facts about one step, for chips under its row. */
export function stepFacts(step: IngestStep): string[] {
  const d = step.detail ?? {}
  const facts: string[] = []
  switch (step.stage) {
    case 'parse':
      if (d.parser) facts.push(String(d.parser))
      if (n(d.pages)) facts.push(`${fmt(d.pages)} pages`)
      if (n(d.ocr_pages)) facts.push(`${fmt(d.ocr_pages)} with OCR`)
      if (n(d.processes) > 1) facts.push(`${d.processes} processes`)
      if (n(d.chunks)) facts.push(`${fmt(d.chunks)} chunks`)
      if (n(d.extract_ms)) facts.push(`reading ${formatDuration(n(d.extract_ms))}`)
      if (n(d.split_ms)) facts.push(`splitting ${formatDuration(n(d.split_ms))}`)
      break
    case 'copy':
      if (n(d.chunks)) facts.push(`${fmt(d.chunks)} chunks reused`)
      break
    case 'questions':
      if (step.status === 'paused' && d.chunks !== undefined) facts.push(`${fmt(d.chunks)} chunks need questions`)
      else if (d.chunks !== undefined) facts.push(`${fmt(d.with_questions)} of ${fmt(d.chunks)} chunks`)
      if (n(d.without_questions)) facts.push(`${fmt(d.without_questions)} answered without questions`)
      if (n(d.already_done)) facts.push(`${fmt(d.already_done)} done earlier`)
      if (n(d.concurrency)) facts.push(`${d.concurrency} at once`)
      if (n(d.retries)) facts.push(`${fmt(d.retries)} retried`)
      if (n(d.failed_batches)) facts.push(`${fmt(d.failed_batches)} batch${n(d.failed_batches) === 1 ? '' : 'es'} failed`)
      if (d.provider) facts.push(String(d.provider))
      if (n(d.estimated_calls)) facts.push(`about ${fmt(d.estimated_calls)} model calls`)
      break
    case 'embed':
      // "chunks" counts this attempt; total and already_embedded cover the document.
      if (n(d.total) && n(d.already_embedded)) {
        facts.push(`${fmt(d.chunks ?? 0)} embedded in this attempt`)
        facts.push(`${fmt(d.already_embedded)} before`)
        facts.push(`${fmt(d.total)} total`)
      } else if (n(d.chunks)) facts.push(`${fmt(d.chunks)} chunks`)
      if (n(d.calls)) facts.push(`${fmt(d.calls)} request${n(d.calls) === 1 ? '' : 's'}`)
      if (d.provider) facts.push(String(d.provider))
      if (d.embedded_again) facts.push(`embedded again: ${d.embedded_again}`)
      break
    case 'summarize':
      if (n(d.sections)) facts.push(`${fmt(d.sections_summarized ?? d.sections)} of ${fmt(d.sections)} parts`)
      if (d.copied_from) facts.push(`copied from ${d.copied_from}`)
      break
  }
  if (step.status === 'skipped' && d.skipped) facts.unshift(`skipped: ${d.skipped}`)
  if (n(step.model_calls)) facts.push(`${fmt(step.model_calls)} model call${n(step.model_calls) === 1 ? '' : 's'}`)
  return facts
}

/** Time between the upload and the first step, or null before it starts. */
export function queueWait(createdAt: string, trace: IngestStep[]): number | null {
  if (!trace.length) return null
  return Math.max(0, Date.parse(trace[0].started_at) - Date.parse(createdAt))
}

/** Wall time from the first step's start to the last step's end. */
export function traceSpan(trace: IngestStep[]): number {
  if (!trace.length) return 0
  const last = trace[trace.length - 1]
  return Math.max(0, Date.parse(last.started_at) + last.duration_ms - Date.parse(trace[0].started_at))
}

export interface Activity {
  label: string
  done?: number
  total?: number
}

/** What a document being processed is doing now, with counts when known. */
export function currentActivity(doc: Pick<Document, 'status' | 'stage'>, progress?: ChunkProgress): Activity | null {
  if (doc.status === 'pending') return { label: 'Waiting for a worker' }
  if (doc.status !== 'processing') return null
  const p = progress ?? { chunks: 0, embedded: 0, with_questions: 0 }
  switch (doc.stage ?? '') {
    case '':
      return p.chunks ? { label: 'Parsing', done: p.chunks } : { label: 'Parsing' }
    case 'parsed':
      return { label: 'Generating questions', done: p.with_questions, total: p.chunks }
    case 'enriched':
      return { label: 'Embedding', done: p.embedded, total: p.chunks }
    case 'embedded':
      return { label: 'Summarizing' }
    default:
      return { label: 'Finishing' }
  }
}
