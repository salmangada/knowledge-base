import { describe, expect, it } from 'vitest'
import type { EvalMetrics, EvalQueryResult } from '../../api/eval'
import { METRICS, formatDelta, formatMetric, metricFraction, queryOutcome } from './evalReport'

const q = (over: Partial<EvalQueryResult>): EvalQueryResult => ({ query: 'q', retrieved: 5, first_relevant_rank: 2, relevant: true, ...over })
const m = (over: Partial<EvalMetrics>): EvalMetrics => ({
  evaluated: 79, hit_at_1: 60, hit_at_3: 70, hit_at_5: 74, mrr: 0.831, precision_at_5: 0.35, ndcg_at_5: 0.84, map: 0.791, ...over,
})
const def = (key: string) => METRICS.find((d) => d.key === key)!

describe('queryOutcome', () => {
  it('classifies skipped and missed queries first', () => {
    expect(queryOutcome(q({ error: 'no kb' }), true)).toBe('skipped')
    expect(queryOutcome(q({ relevant: false }), true)).toBe('miss')
  })
  it('compares ranks before and after reranking', () => {
    expect(queryOutcome(q({ reranked_first_relevant_rank: 1 }), true)).toBe('better')
    expect(queryOutcome(q({ reranked_first_relevant_rank: 4 }), true)).toBe('worse')
    expect(queryOutcome(q({ reranked_first_relevant_rank: 2 }), true)).toBe('same')
    expect(queryOutcome(q({}), true)).toBe('worse') // dropped out after rerank
    expect(queryOutcome(q({}), false)).toBe('same') // no rerank stage at all
  })
})

describe('metric formatting', () => {
  it('formats each kind in its own unit', () => {
    expect(formatMetric(m({}), def('mrr'))).toBe('0.831')
    expect(formatMetric(m({}), def('hit_at_1'))).toBe('60/79')
    expect(formatMetric(m({}), def('precision_at_5'))).toBe('35%')
    expect(metricFraction(m({}), def('hit_at_5'))).toBeCloseTo(74 / 79)
  })
  it('shows signed deltas and hides no change', () => {
    const before = m({})
    const after = m({ mrr: 0.787, hit_at_1: 57, precision_at_5: 0.31 })
    expect(formatDelta(before, after, def('mrr'))).toBe('-0.044')
    expect(formatDelta(before, after, def('hit_at_1'))).toBe('-3')
    expect(formatDelta(before, after, def('precision_at_5'))).toBe('-4 pts')
    expect(formatDelta(before, after, def('map'))).toBe('')
  })
})
