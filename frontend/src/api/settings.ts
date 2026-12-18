import api from './client'

export interface ProviderSettingsView {
  configured: boolean
  has_user_key: boolean
  personal: boolean
  model: string
  base_url: string
  key_hint: string
}

export interface Settings {
  default_provider: string
  default_model: string
  providers: Record<string, ProviderSettingsView>
}

export interface ProviderSettingsUpdate {
  api_key?: string | null
  base_url?: string
  model?: string
}

export interface SettingsUpdate {
  default_provider: string
  default_model: string
  providers: Record<string, ProviderSettingsUpdate>
}

export const getSettings = () => api.get<Settings>('/settings')

export const updateSettings = (payload: SettingsUpdate) => api.put<Settings>('/settings', payload)
