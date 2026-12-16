import { defineStore } from 'pinia'
import { ref } from 'vue'
import * as settingsApi from '../api/settings'
import type { Settings, SettingsUpdate } from '../api/settings'

export const useSettingsStore = defineStore('settings', () => {
  const settings = ref<Settings | null>(null)
  const loading = ref(false)
  const saving = ref(false)
  const error = ref('')

  async function fetch() {
    loading.value = true
    error.value = ''
    try {
      const { data } = await settingsApi.getSettings()
      settings.value = data
    } catch (err: any) {
      error.value = err.response?.data?.error || 'Failed to load settings'
    } finally {
      loading.value = false
    }
  }

  async function save(payload: SettingsUpdate) {
    saving.value = true
    error.value = ''
    try {
      const { data } = await settingsApi.updateSettings(payload)
      settings.value = data
      return data
    } catch (err: any) {
      error.value = err.response?.data?.error || 'Failed to save settings'
      throw err
    } finally {
      saving.value = false
    }
  }

  return { settings, loading, saving, error, fetch, save }
})
