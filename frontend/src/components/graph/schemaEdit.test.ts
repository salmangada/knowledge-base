import { describe, expect, it } from 'vitest'
import type { GraphSchema } from '../../types/graph'
import { addSuggested, cleaned, connectionId, detailIds, removeType, suggestedTypes, typeId } from './schemaEdit'

const schema = (): GraphSchema => ({
  name: 'S',
  document_subject: 'person',
  entity_types: {
    person: { label: ' Person ', kind: 'person', same_name: 'merge', keys: ['email', 'phone'], attrs: ['email'] },
    company: { label: 'Company', kind: 'organization', same_name: 'merge' },
  },
  relation_types: {
    WORKED_AT: { label: 'worked at', from: ['person'], to: ['company'] },
    OWNS: { label: 'owns', from: ['person', 'company'], to: ['company'] },
  },
})

describe('ids from names', () => {
  it('makes ids the server accepts', () => {
    const s = schema()
    expect(typeId('Job Title', s)).toBe('job_title')
    expect(typeId('Company', s)).toBe('company_2')
    expect(typeId('2nd École', s)).toBe('nd_e_cole')
    expect(typeId('会社', s)).toBe('type')
    expect(typeId('x'.repeat(60), s)).toMatch(/^[a-z][a-z0-9_]{0,39}$/)
    expect(connectionId('Worked at', s)).toBe('WORKED_AT_2')
    expect(connectionId('reports to', s)).toBe('REPORTS_TO')
  })
  it('reads details from a list', () => {
    expect(detailIds('Email, Start date, , email')).toEqual(['email', 'start_date'])
    expect(detailIds('')).toEqual([])
  })
})

describe('editing', () => {
  it('removing a type removes only the connections it leaves one-sided', () => {
    const s = schema()
    removeType(s, 'person')
    expect(Object.keys(s.relation_types)).toEqual(['OWNS'])
    expect(s.relation_types.OWNS.from).toEqual(['company'])
    expect(s.document_subject).toBe('')
  })
  it('takes over what the template has gained', () => {
    const template = schema()
    template.entity_types.project = { label: 'Project', kind: 'product', same_name: 'own' }
    template.relation_types.WORKED_ON = { label: 'worked on', from: ['person'], to: ['project'] }
    template.relation_types.SOLD_TO = { label: 'sold to', from: ['project'], to: ['client'] }
    const s = schema()
    expect(suggestedTypes(s, template)).toEqual(['project'])
    const next = addSuggested(s, template, 'project')
    expect(Object.keys(next.relation_types)).toEqual(['WORKED_AT', 'OWNS', 'WORKED_ON'])
    expect(suggestedTypes(next, template)).toEqual([])
    expect(s.entity_types.project).toBeUndefined()
    expect(suggestedTypes(s)).toEqual([])
  })
  it('cleans what is saved and leaves the draft alone', () => {
    const s = schema()
    const out = cleaned(s)
    expect(out.entity_types.person).toMatchObject({ label: 'Person', keys: ['email'], same_name: 'ask' })
    expect(s.entity_types.person.label).toBe(' Person ')
  })
})
