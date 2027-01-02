import { describe, expect, it } from 'vitest'
import type { EntitySummary, GraphSchema, SearchForm } from '../../types/graph'
import { choose, exampleQuestions, formTitle, withName, withoutCondition } from './search'

const schema = {
  document_subject: 'person',
  entity_types: { person: { label: 'Candidate', plural: 'Candidates', kind: 'person' }, skill: { label: 'Skill', plural: 'Skills', kind: 'topic' } },
} as unknown as GraphSchema
const thing = (name: string, kind = 'person') => ({ id: name, name, kind }) as EntitySummary
const form: SearchForm = {
  action: 'find', type: 'person',
  conditions: [{ connection: 'HAS_SKILL', label: 'knows', name: 'Java', ids: ['1'] }, { connection: 'HAS_SKILL', label: 'knows', name: 'AWS', ids: ['2'] }],
}

describe('search', () => {
  it('suggests questions only with names that are there', () => {
    expect(exampleQuestions(schema, [thing('Asha'), thing('Ben')], [thing('Java'), thing('Go'), thing('C')])).toEqual([
      'Candidates with Java and Go', 'How are Asha and Ben connected?', 'Who worked together, and for how long?', 'Who is similar to Asha?',
    ])
    expect(exampleQuestions(schema, [thing('Asha')], [])).toEqual(['Who is similar to Asha?'])
    expect(exampleQuestions(schema, [thing('A paper', 'work')], [])).toEqual(['What is similar to A paper?'])
    expect(exampleQuestions(schema, [], [])).toEqual([])
  })

  it('names what is looked for', () => {
    expect(formTitle(form, schema)).toBe('Candidates')
    expect(formTitle({ action: 'path' }, schema)).toBe('The way between')
    expect(formTitle({ action: 'find', type: 'gone' }, schema)).toBe('Everything')
  })

  it('changes a form without touching the old one', () => {
    expect(withoutCondition(form, 0).conditions?.map((c) => c.name)).toEqual(['AWS'])
    expect(withName(form, 'Go').conditions?.map((c) => c.name)).toEqual(['Java', 'AWS', 'Go'])
    expect(choose(form, form.conditions![1], '9').conditions?.map((c) => c.ids[0])).toEqual(['1', '9'])
    expect(form.conditions?.map((c) => c.ids[0])).toEqual(['1', '2'])
  })
})
