import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import type { Settings } from '../api/settings'

const getSettings = vi.fn()
vi.mock('../api/settings', () => ({ getSettings: (...a: unknown[]) => getSettings(...a), updateSettings: vi.fn() }))
vi.mock('../api/auth', () => ({ login: vi.fn(), register: vi.fn(), getMe: vi.fn() }))

import { useSettingsStore } from './settings'
import { useAuthStore } from './auth'

const sample = { readiness: { embedding: true, model: true, personal_model: false, search: true } } as unknown as Settings

describe('settings store reset', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', { getItem: () => null, setItem: vi.fn(), removeItem: vi.fn() })
    setActivePinia(createPinia())
    getSettings.mockReset()
    getSettings.mockResolvedValue({ data: sample })
  })

  it('clears readiness on reset', async () => {
    const s = useSettingsStore()
    await s.fetch()
    expect(s.readiness).not.toBeNull()
    s.reset()
    expect(s.readiness).toBeNull()
    expect(s.settings).toBeNull()
  })

  it('logout resets settings', async () => {
    const s = useSettingsStore()
    await s.fetch()
    useAuthStore().logout()
    expect(s.readiness).toBeNull()
  })

  it('a fetch in flight during reset does not repopulate', async () => {
    const s = useSettingsStore()
    const p = s.fetch()
    s.reset()
    await p
    expect(s.readiness).toBeNull()
  })
})
