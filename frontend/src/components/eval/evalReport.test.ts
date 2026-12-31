import { describe, expect, it } from 'vitest'
import type { AnswerGrade, EvalMetrics, EvalQueryResult, EvalReport } from '../../api/eval'
import { METRICS, answerOutcome, formatDelta, formatMetric, matchesFilter, metricFraction, metricsOf, questionFilters, queryOutcome, typeLabel } from './evalReport'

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
  it('does not count a question without an answer to find as missed', () => {
    expect(queryOutcome(q({ relevant: false, unscored: true }), true)).toBe('unscored')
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

describe('reports from before the answer score', () => {
  it('leaves out the metrics they do not have', () => {
    const report = (over: Partial<EvalMetrics>) => ({ retrieval: m(over) }) as EvalReport
    expect(metricsOf(report({})).map((d) => d.key)).not.toContain('recall_at_5')
    expect(metricsOf(report({ recall_at_5: 0.9 })).map((d) => d.key)).toContain('recall_at_5')
  })
})

describe('answers', () => {
  const graded = (over: Partial<AnswerGrade>) => q({ answer: { answer: 'a', ...over } })
  const report = {
    total_queries: 5, skipped: 0, retrieval: m({}),
    results: [
      graded({ verdict: 'correct' }),
      graded({ verdict: 'incorrect' }),
      graded({ verdict: 'missing' }),
      graded({ error: 'timeout' }),
      q({ relevant: false }),
    ],
  } as EvalReport

  it('names the outcome of an answer', () => {
    expect(report.results.map(answerOutcome)).toEqual(['correct', 'incorrect', 'missing', 'ungraded', null])
  })
  it('offers a filter for each kind of bad answer', () => {
    const tabs = questionFilters(report)
    expect(tabs.map((t) => [t.key, t.n])).toEqual([['all', 5], ['miss', 1], ['incorrect', 1], ['missing', 1], ['ungraded', 1]])
    expect(report.results.filter((r) => matchesFilter(r, 'incorrect', false))).toEqual([report.results[1]])
    expect(report.results.filter((r) => matchesFilter(r, 'miss', false))).toEqual([report.results[4]])
  })
  it('has no answer filters without graded answers', () => {
    const plain = { ...report, results: [q({}), q({ unscored: true, relevant: false })] }
    expect(questionFilters(plain).map((t) => t.key)).toEqual(['all', 'miss', 'unscored'])
  })
})

it('names question types in plain words', () => {
  expect(typeLabel('multi_hop')).toBe('Multi hop')
  expect(typeLabel('fact_lookup')).toBe('Fact lookup')
})
