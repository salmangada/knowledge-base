import api from './client'

export interface ProviderSettingsView {
  configured: boolean
  has_user_key: boolean
  personal: boolean
  model: string
  base_url: string
  key_hint: string
}

export interface EmbeddingView {
  provider: string
  model: string
  needs_key: boolean
  has_key: boolean
  key_hint: string
  // The key is the user's chat-provider key (e.g. Gemini), not a separate one.
  from_provider_key?: boolean
}

export interface SearchKeyView {
  has_key: boolean
  key_hint: string
}

export interface Readiness {
  embedding: boolean
  model: boolean
  personal_model: boolean
  search: boolean
}

export interface Settings {
  default_provider: string
  default_model: string
  providers: Record<string, ProviderSettingsView>
  embedding: EmbeddingView
  search: {
    tavily: SearchKeyView
    serpapi: SearchKeyView
    brave: SearchKeyView
    searxng: { configured: boolean }
  }
  readiness: Readiness
  documents?: {
    // Write a summary of each new document (the user's switch).
    summarize: boolean
    // false when the server has summaries off for everyone
    summaries_available: boolean
  }
}

export interface ProviderSettingsUpdate {
  api_key?: string | null
  base_url?: string
  model?: string
}

export interface KeyUpdate {
  api_key?: string | null
}

// Every field is optional: the server changes only what a request carries,
// so each card on the Settings page saves on its own.
export interface SettingsUpdate {
  default_provider?: string
  default_model?: string
  providers?: Record<string, ProviderSettingsUpdate>
  embedding?: KeyUpdate
  search?: Record<string, KeyUpdate>
  summarize_documents?: boolean
}

export const SEARCH_ENGINE_KEYS = ['tavily', 'serpapi', 'brave'] as const

// keyPatch saves (or, with a blank key, removes) one key. target is
// 'embedding', a search engine, or a model provider name.
export function keyPatch(target: string, key: string): SettingsUpdate {
  const api_key = key.trim()
  if (target === 'embedding') return { embedding: { api_key } }
  if ((SEARCH_ENGINE_KEYS as readonly string[]).includes(target)) return { search: { [target]: { api_key } } }
  return { providers: { [target]: { api_key } } }
}

export function defaultsPatch(provider: string, model: string): SettingsUpdate {
  return { default_provider: provider, default_model: provider === 'auto' ? '' : model.trim() }
}

export function providerPatch(name: string, fields: { model: string; base_url: string }): SettingsUpdate {
  return { providers: { [name]: { model: fields.model.trim(), base_url: fields.base_url.trim() } } }
}

export type TestTarget = 'embedding' | 'tavily' | 'serpapi' | 'brave'

export interface TestResult {
  ok: boolean
  message?: string
}

// Omit apiKey to have the server test the saved key.
export const testKey = async (target: TestTarget, apiKey?: string): Promise<TestResult> => {
  const body: { target: TestTarget; api_key?: string } = { target }
  if (apiKey) body.api_key = apiKey
  const { data } = await api.post<TestResult>('/settings/test', body)
  return data
}

export const getSettings = () => api.get<Settings>('/settings')

export const updateSettings = (payload: SettingsUpdate) => api.put<Settings>('/settings', payload)
