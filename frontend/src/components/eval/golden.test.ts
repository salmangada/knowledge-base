import { describe, expect, it } from 'vitest'
import { evidenceLines, goldenDataset } from './golden'

describe('golden set', () => {
  it('takes one phrase per line', () => {
    expect(evidenceLines(' seven days \n\n168 hours\r\n  ')).toEqual(['seven days', '168 hours'])
    expect(evidenceLines(' \n')).toEqual([])
  })

  it('becomes a dataset without the fields only the server needs', () => {
    const dataset = goldenDataset([
      { id: 'g1', query: 'How long?', knowledge_base_ids: ['kb1'], evidence: ['seven days'], created_at: '2026-12-31' },
      { id: 'g2', query: 'Where?', knowledge_base_ids: [], evidence: ['here'], created_at: '2026-12-31' },
    ])
    expect(dataset).toEqual({
      queries: [
        { query: 'How long?', knowledge_base_ids: ['kb1'], evidence: ['seven days'] },
        { query: 'Where?', evidence: ['here'] },
      ],
    })
  })
})
