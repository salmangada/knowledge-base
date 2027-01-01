import { describe, expect, it } from 'vitest'
import type { IngestStep } from '../types'
import { currentActivity, formatDuration, nextStep, queueWait, stepFacts, traceSpan } from './documentTrace'

const step = (over: Partial<IngestStep>): IngestStep => ({
  stage: 'parse', attempt: 1, started_at: '2026-12-30T08:22:07Z', duration_ms: 1000, status: 'ok', ...over,
})

describe('formatDuration', () => {
  it('picks a readable unit', () => {
    expect(formatDuration(420)).toBe('420 ms')
    expect(formatDuration(4_250)).toBe('4.3 s')
    expect(formatDuration(42_000)).toBe('42 s')
    expect(formatDuration(1_264_000)).toBe('21 min 4 s')
    expect(formatDuration(120_000)).toBe('2 min')
    expect(formatDuration(3_900_000)).toBe('1 h 5 min')
  })
})

describe('stepFacts', () => {
  it('describes how DocReader read the file', () => {
    const facts = stepFacts(step({
      detail: { parser: 'pymupdf4llm', pages: 1512, processes: 4, chunks: 6561, extract_ms: 444_000, split_ms: 700 },
    }))
    expect(facts).toEqual(['pymupdf4llm', '1,512 pages', '4 processes', '6,561 chunks', 'reading 7 min 24 s', 'splitting 700 ms'])
  })
  it('counts questions, retries and failed batches', () => {
    const facts = stepFacts(step({
      stage: 'questions', model_calls: 659,
      detail: { chunks: 6561, with_questions: 6431, concurrency: 8, retries: 2, failed_batches: 1, provider: 'openai' },
    }))
    expect(facts).toEqual(['6,431 of 6,561 chunks', '8 at once', '2 retried', '1 batch failed', 'openai', '659 model calls'])
  })
  it('says why a step was skipped', () => {
    expect(stepFacts(step({ stage: 'questions', status: 'skipped', detail: { skipped: 'no model key' } }))[0])
      .toBe('skipped: no model key')
  })
  it('shows embedding requests', () => {
    expect(stepFacts(step({ stage: 'embed', detail: { chunks: 6561, calls: 66, provider: 'openai/text-embedding-3-small' } })))
      .toEqual(['6,561 chunks', '66 requests', 'openai/text-embedding-3-small'])
  })

  it('a resumed embed step says where the whole document stands', () => {
    expect(stepFacts(step({ stage: 'embed', detail: { chunks: 5620, already_embedded: 26000, total: 31620, calls: 191 } })))
      .toEqual(['5,620 embedded in this attempt', '26,000 before', '31,620 total', '191 requests'])
  })
})

describe('timing', () => {
  const trace = [
    step({ started_at: '2026-12-30T08:22:07Z', duration_ms: 60_000 }),
    step({ stage: 'embed', started_at: '2026-12-30T08:23:07Z', duration_ms: 30_000 }),
  ]
  it('measures the wait in the queue and the whole run', () => {
    expect(queueWait('2026-12-30T08:22:06Z', trace)).toBe(1000)
    expect(queueWait('2026-12-30T08:22:06Z', [])).toBeNull()
    expect(traceSpan(trace)).toBe(90_000)
  })
})

describe('currentActivity', () => {
  const progress = { chunks: 6561, embedded: 3200, with_questions: 6561 }
  it('follows the stage with live counts', () => {
    expect(currentActivity({ status: 'processing', stage: 'enriched' }, progress)).toEqual({ label: 'Embedding', done: 3200, total: 6561 })
    expect(currentActivity({ status: 'processing', stage: 'parsed' }, progress)).toEqual({ label: 'Generating questions', done: 6561, total: 6561 })
    expect(currentActivity({ status: 'processing', stage: '' }, { chunks: 0, embedded: 0, with_questions: 0 })).toEqual({ label: 'Parsing' })
    expect(currentActivity({ status: 'pending', stage: '' })).toEqual({ label: 'Waiting for a worker' })
  })
  it('is empty once processing ended', () => {
    expect(currentActivity({ status: 'ready', stage: 'summarized' }, progress)).toBeNull()
  })
})

describe('paused steps', () => {
  it('shows the cost guard estimate', () => {
    expect(stepFacts(step({ stage: 'questions', status: 'paused', detail: { chunks: 31620, estimated_calls: 3162 } })))
      .toEqual(['31,620 chunks need questions', 'about 3,162 model calls'])
  })
  it('shows chunks answered without questions and embeddings redone', () => {
    expect(stepFacts(step({ stage: 'questions', detail: { chunks: 30, with_questions: 28, without_questions: 2 } })))
      .toEqual(['28 of 30 chunks', '2 answered without questions'])
    expect(stepFacts(step({ stage: 'embed', detail: { chunks: 10, embedded_again: 'embedding model changed from openai/a@4' } })))
      .toEqual(['10 chunks', 'embedded again: embedding model changed from openai/a@4'])
  })
  it('a paused document has no live activity', () => {
    expect(currentActivity({ status: 'paused', stage: 'parsed' })).toBeNull()
  })
})

describe('files of a Graph section', () => {
  it('names their own steps', () => {
    expect(['', 'parsed', 'embedded', 'extracted', 'connected'].map((stage) => nextStep(stage, true)))
      .toEqual(['Parsing', 'Embedding', 'Finding people and things', 'Connecting', 'Finishing'])
    expect(nextStep('parsed')).toBe('Generating questions')
    expect(currentActivity({ status: 'processing', stage: 'parsed' }, { chunks: 4, embedded: 1, with_questions: 0 }, true))
      .toEqual({ label: 'Embedding', done: 1, total: 4 })
  })
  it('says what was found and left out', () => {
    expect(stepFacts(step({
      stage: 'extract', model_calls: 1,
      detail: { things: 14, connections: 1200, model: 'some-model', provider: 'openai', left_out: { 'names no line of the document': 2 } },
    }))).toEqual(['14 people and things', '1,200 connections', 'left out 2: names no line of the document', 'some-model', '1 model call'])
  })
})
