import type { EvalMetrics, EvalQueryResult, EvalReport } from '../../api/eval'

/** How reranking changed one query's first relevant result. */
export type QueryOutcome = 'skipped' | 'miss' | 'better' | 'worse' | 'same'

export function queryOutcome(r: EvalQueryResult, reranked: boolean): QueryOutcome {
  if (r.error) return 'skipped'
  if (!r.relevant) return 'miss'
  if (!reranked) return 'same'
  const after = r.reranked_first_relevant_rank || 0
  if (after === 0) return 'worse' // reranking pushed it out of the results
  if (after < r.first_relevant_rank) return 'better'
  if (after > r.first_relevant_rank) return 'worse'
  return 'same'
}

export function outcomeCounts(report: EvalReport): Record<QueryOutcome, number> {
  const counts: Record<QueryOutcome, number> = { skipped: 0, miss: 0, better: 0, worse: 0, same: 0 }
  for (const r of report.results) counts[queryOutcome(r, !!report.reranked)]++
  return counts
}

export interface MetricDef {
  key: keyof EvalMetrics
  label: string
  help: string
  kind: 'score' | 'count' | 'percent'
}

export const METRICS: MetricDef[] = [
  { key: 'mrr', label: 'MRR', kind: 'score', help: 'Mean reciprocal rank: 1 ÷ the rank of the first relevant passage, averaged. 1.0 means it is always first.' },
  { key: 'hit_at_1', label: 'Hit@1', kind: 'count', help: 'Questions whose first passage is relevant.' },
  { key: 'hit_at_5', label: 'Hit@5', kind: 'count', help: 'Questions with a relevant passage in the top 5.' },
  { key: 'precision_at_5', label: 'Precision@5', kind: 'percent', help: 'Share of the top 5 passages that are relevant.' },
  { key: 'ndcg_at_5', label: 'nDCG@5', kind: 'score', help: 'Ranking quality of the top 5: relevant passages count more the higher they rank.' },
  { key: 'map', label: 'MAP', kind: 'score', help: 'Mean average precision over every relevant passage found.' },
]

/** The metric as a 0..1 fraction, for bars and comparisons. */
export function metricFraction(m: EvalMetrics, def: MetricDef): number {
  const v = m[def.key]
  if (def.kind === 'count') return m.evaluated > 0 ? v / m.evaluated : 0
  return v
}

export function formatMetric(m: EvalMetrics, def: MetricDef): string {
  const v = m[def.key]
  if (def.kind === 'count') return `${v}/${m.evaluated}`
  if (def.kind === 'percent') return `${Math.round(v * 100)}%`
  return v.toFixed(3)
}

/** Signed change from before to after, in the metric's own unit; '' when unchanged. */
export function formatDelta(before: EvalMetrics, after: EvalMetrics, def: MetricDef): string {
  const d = after[def.key] - before[def.key]
  if (def.kind === 'count') return d === 0 ? '' : `${d > 0 ? '+' : ''}${d}`
  if (def.kind === 'percent') {
    const pts = Math.round(d * 100)
    return pts === 0 ? '' : `${pts > 0 ? '+' : ''}${pts} pts`
  }
  return Math.abs(d) < 0.0005 ? '' : `${d > 0 ? '+' : ''}${d.toFixed(3)}`
}
