import { describe, expect, it } from 'vitest'
import type { Evidence, GraphSchema } from '../../types/graph'
import { count, facts, mainKind, place, sectionCounts, sentence } from './words'

const source = (over: Partial<Evidence>): Evidence => ({
  fact_id: 'f', document_id: 'd', title: 'T', file_name: 'a.pdf', chunk_id: 'c', chunk_index: 0, quote: 'q', ...over,
})

describe('words', () => {
  it('counts in words', () => {
    expect(count(1, 'file')).toBe('1 file')
    expect(count(1200, 'person or thing', 'people and things')).toBe('1,200 people and things')
    expect(sentence('start_date')).toBe('Start date')
  })

  it('lists what a section holds, most first, without empty types', () => {
    const schema = { entity_types: { person: { label: 'Candidate', plural: 'Candidates' }, company: { label: 'Company', plural: 'Companies' } } } as unknown as GraphSchema
    expect(sectionCounts({ schema, counts: { company: 1, person: 12, skill: 0, old_type: 3 } }).map((c) => `${c.n} ${c.label}`))
      .toEqual(['12 Candidates', '3 Old type', '1 Company'])
  })

  it('puts what the files are about first and takes its icon from it', () => {
    const schema = {
      document_subject: 'paper',
      entity_types: { author: { label: 'Author', plural: 'Authors', kind: 'person' }, paper: { label: 'Paper', plural: 'Papers', kind: 'work' } },
    } as unknown as GraphSchema
    expect(sectionCounts({ schema, counts: { author: 9, paper: 2 } }).map((c) => c.label)).toEqual(['Papers', 'Authors'])
    expect(mainKind(schema)).toBe('work')
    expect(mainKind({ ...schema, document_subject: '' })).toBe('person')
    expect(mainKind({ ...schema, document_subject: '', entity_types: {} })).toBe('other')
  })

  it('says where a sentence is', () => {
    expect(place(source({ page: 2 }))).toBe('a.pdf, page 2')
    expect(place(source({}))).toBe('a.pdf')
  })

  it('names each date and detail once', () => {
    expect(facts([
      source({ details: { title: 'Engineer' }, dates: '2020 - 2022' }),
      source({ details: { title: 'engineer' }, dates: '2023' }),
    ])).toBe('Engineer · 2020 - 2022 · 2023')
    expect(facts([source({})])).toBe('')
  })
})
