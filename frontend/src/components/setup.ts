import type { Readiness } from '../api/settings'

export type Need = 'embedding' | 'model' | 'personal_model' | 'search'

export interface SetupItem {
  need: Need
  label: string
  done: boolean
  to: string
  /** Informational: shown as not done, never blocks. */
  optional?: boolean
}

const META: Record<Need, { label: string; to: string }> = {
  embedding: { label: 'Add an embedding key', to: '/settings#embeddings' },
  model: { label: 'Add a model key', to: '/settings#providers' },
  personal_model: { label: 'Add your own model key', to: '/settings#providers' },
  search: { label: 'Add a search key', to: '/settings#search' },
}

// Server-side messages for each missing need (match the 400 responses).
export const NEED_MESSAGES: Record<Need, string> = {
  embedding: 'Add your embedding key in Settings',
  model: 'Add a model key in Settings',
  personal_model: 'Deep research uses your own API key. Add one in Settings.',
  search: 'Add a search key in Settings',
}

// Before readiness has loaded (null) nothing counts as missing, so nothing is blocked.
export function setupItems(r: Readiness | null, needs: Need[]): SetupItem[] {
  return needs.map((need) => ({ need, ...META[need], done: r ? r[need] : true }))
}

export function firstMissing(r: Readiness | null, needs: Need[]): Need | undefined {
  return setupItems(r, needs).find((i) => !i.done)?.need
}

/** An informational item: always shown as not done, never blocks. */
export function optionalItem(need: Need, label: string): SetupItem {
  return { need, ...META[need], label, done: false, optional: true }
}

/** True when a required (non-optional) item is still missing. */
export function blocksSetup(items: SetupItem[]): boolean {
  return items.some((i) => !i.done && !i.optional)
}
