import { describe, expect, it } from 'vitest'
import { blocksSetup, firstMissing, optionalItem, setupItems } from './setup'
import type { Readiness } from '../api/settings'

const none: Readiness = { embedding: false, model: false, personal_model: false, search: false }

describe('setupItems', () => {
  it('does not block before readiness has loaded', () => {
    const items = setupItems(null, ['embedding', 'model'])
    expect(items.filter((i) => !i.done)).toHaveLength(0)
    expect(firstMissing(null, ['embedding', 'model'])).toBeUndefined()
  })

  it('lists a missing embedding key for chat', () => {
    const items = setupItems({ ...none, model: true }, ['embedding', 'model'])
    const missing = items.filter((i) => !i.done)
    expect(missing).toHaveLength(1)
    expect(missing[0]).toMatchObject({ need: 'embedding', label: 'Add an embedding key', to: '/settings#embeddings' })
    expect(firstMissing({ ...none, model: true }, ['embedding', 'model'])).toBe('embedding')
  })

  it('deep both needs personal model, search and embedding', () => {
    const items = setupItems(none, ['personal_model', 'search', 'embedding'])
    expect(items.map((i) => i.need)).toEqual(['personal_model', 'search', 'embedding'])
    expect(items.map((i) => i.to)).toEqual(['/settings#providers', '/settings#search', '/settings#embeddings'])
    expect(items[0].label).toBe('Add your own model key')
    expect(items.every((i) => !i.done)).toBe(true)
  })

  it('an optional item shows as not done but never blocks', () => {
    const items = [...setupItems({ ...none, personal_model: true, embedding: true }, ['personal_model', 'embedding']), optionalItem('search', 'Add a search key to use web sources')]
    expect(items[2]).toMatchObject({ need: 'search', done: false, optional: true, to: '/settings#search', label: 'Add a search key to use web sources' })
    expect(blocksSetup(items)).toBe(false)
    expect(blocksSetup(setupItems(none, ['embedding']))).toBe(true)
  })
})
