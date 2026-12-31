import type { EvalMetrics, EvalQueryResult, EvalReport } from '../../api/eval'

/** How reranking changed one query's first relevant result. */
export type QueryOutcome = 'skipped' | 'unscored' | 'miss' | 'better' | 'worse' | 'same'

/** How the chat's answer was graded; "missing" means it found no answer. */
export type AnswerOutcome = 'correct' | 'missing' | 'incorrect' | 'ungraded'

export type QuestionFilter = 'all' | QueryOutcome | AnswerOutcome

export function queryOutcome(r: EvalQueryResult, reranked: boolean): QueryOutcome {
  if (r.error) return 'skipped'
  if (r.unscored) return 'unscored'
  if (!r.relevant) return 'miss'
  if (!reranked) return 'same'
  const after = r.reranked_first_relevant_rank || 0
  if (after === 0) return 'worse' // reranking pushed it out of the results
  if (after < r.first_relevant_rank) return 'better'
  if (after > r.first_relevant_rank) return 'worse'
  return 'same'
}

export function answerOutcome(r: EvalQueryResult): AnswerOutcome | null {
  if (!r.answer) return null
  return r.answer.verdict || 'ungraded'
}

export function matchesFilter(r: EvalQueryResult, filter: QuestionFilter, reranked: boolean): boolean {
  return filter === 'all' || queryOutcome(r, reranked) === filter || answerOutcome(r) === filter
}

/** The filters worth offering for a report, with how many questions each has. */
export function questionFilters(report: EvalReport): { key: QuestionFilter; label: string; n: number }[] {
  const reranked = !!report.reranked
  const count = (key: QuestionFilter) => report.results.filter((r) => matchesFilter(r, key, reranked)).length
  const tab = (key: QuestionFilter, label: string) => ({ key, label, n: count(key) })
  const some = (t: { n: number }) => t.n > 0
  return [
    tab('all', 'All'),
    ...(reranked ? [tab('better', 'Rerank helped'), tab('worse', 'Rerank hurt')] : []),
    tab('miss', 'Missed by search'),
    ...[tab('incorrect', 'Wrong answer'), tab('missing', 'Answer not found'), tab('ungraded', 'Not graded')].filter(some),
    ...[tab('unscored', 'No evidence'), tab('skipped', 'Skipped')].filter(some),
  ]
}

/** "multi_hop" as "Multi hop". */
export function typeLabel(type: string): string {
  const words = type.replace(/[_-]+/g, ' ').trim()
  return words.charAt(0).toUpperCase() + words.slice(1)
}

export const percent = (part: number, whole = 1) => (whole > 0 ? `${Math.round((part / whole) * 100)}%` : '—')

export interface MetricDef {
  key: keyof EvalMetrics
  label: string
  help: string
  kind: 'score' | 'count' | 'percent'
}

export const METRICS: MetricDef[] = [
  { key: 'mrr', label: 'MRR', kind: 'score', help: 'Mean reciprocal rank: 1 ÷ the rank of the first relevant passage, averaged. 1.0 means it is always first.' },
  { key: 'hit_at_1', label: 'Hit@1', kind: 'count', help: 'Questions whose first passage is relevant.' },
  { key: 'hit_at_5', label: 'Hit@5', kind: 'count', help: 'Questions with every fact they need in the top 5.' },
  { key: 'recall_at_5', label: 'Recall@5', kind: 'percent', help: 'Share of the needed facts found in the top 5. A two-part question needs both.' },
  { key: 'precision_at_5', label: 'Precision@5', kind: 'percent', help: 'Share of the top 5 passages that are relevant.' },
  { key: 'ndcg_at_5', label: 'nDCG@5', kind: 'score', help: 'Ranking quality of the top 5: relevant passages count more the higher they rank.' },
  { key: 'map', label: 'MAP', kind: 'score', help: 'Mean average precision over every relevant passage found.' },
]

/** The metrics a report has; older reports have no recall. */
export function metricsOf(report: EvalReport): MetricDef[] {
  return METRICS.filter((def) => report.retrieval[def.key] !== undefined)
}

/** The metric as a 0..1 fraction, for bars and comparisons. */
export function metricFraction(m: EvalMetrics, def: MetricDef): number {
  const v = m[def.key] ?? 0
  if (def.kind === 'count') return m.evaluated > 0 ? v / m.evaluated : 0
  return v
}

export function formatMetric(m: EvalMetrics, def: MetricDef): string {
  const v = m[def.key] ?? 0
  if (def.kind === 'count') return `${v}/${m.evaluated}`
  if (def.kind === 'percent') return `${Math.round(v * 100)}%`
  return v.toFixed(3)
}

/** Signed change from before to after, in the metric's own unit; '' when unchanged. */
export function formatDelta(before: EvalMetrics, after: EvalMetrics, def: MetricDef): string {
  const d = (after[def.key] ?? 0) - (before[def.key] ?? 0)
  if (def.kind === 'count') return d === 0 ? '' : `${d > 0 ? '+' : ''}${d}`
  if (def.kind === 'percent') {
    const pts = Math.round(d * 100)
    return pts === 0 ? '' : `${pts > 0 ? '+' : ''}${pts} pts`
  }
  return Math.abs(d) < 0.0005 ? '' : `${d > 0 ? '+' : ''}${d.toFixed(3)}`
}
