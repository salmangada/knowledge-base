import { describe, expect, it } from 'vitest'
import { toolUseLabel } from './types'

describe('toolUseLabel', () => {
  const search = { tool: 'search_knowledge_base', input: 'q' }
  it('says whether and how often tools were used', () => {
    expect(toolUseLabel([])).toBe('Search tool not used')
    expect(toolUseLabel([search])).toBe('Search tool used once')
    expect(toolUseLabel([search, search])).toBe('Search tool used 2 times')
    expect(toolUseLabel([search, { tool: 'read_document', input: 'x' }])).toBe('Tools used 2 times')
  })
})
