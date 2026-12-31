import type { EvalDataset, GoldenQuestion } from '../../api/eval'

export const MY_GOLDEN_SET = 'My golden set'

/** The phrases typed in a box, one per line. */
export function evidenceLines(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
}

/** A user's golden questions in the format an evaluation takes. */
export function goldenDataset(questions: GoldenQuestion[]): EvalDataset {
  return {
    queries: questions.map(({ query, knowledge_base_ids, evidence }) =>
      knowledge_base_ids.length ? { query, knowledge_base_ids, evidence } : { query, evidence }
    ),
  }
}
