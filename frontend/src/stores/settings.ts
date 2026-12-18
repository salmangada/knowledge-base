import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as settingsApi from '../api/settings'
import type { Settings, SettingsUpdate } from '../api/settings'

export const useSettingsStore = defineStore('settings', () => {
  const settings = ref<Settings | null>(null)
  const loading = ref(false)
  const saving = ref(false)
  const error = ref('')
  const readiness = computed(() => settings.value?.readiness ?? null)

  // Bumped by reset() so a fetch that started before it can't repopulate stale data.
  let epoch = 0

  async function fetch() {
    const mine = epoch
    loading.value = true
    error.value = ''
    try {
      const { data } = await settingsApi.getSettings()
      if (mine === epoch) settings.value = data
    } catch (err: any) {
      if (mine === epoch) error.value = err.response?.data?.error || 'Failed to load settings'
    } finally {
      if (mine === epoch) loading.value = false
    }
  }

  // Forget the signed-in user's settings (on logout).
  function reset() {
    epoch++
    settings.value = null
    error.value = ''
    loading.value = false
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

  return { settings, readiness, loading, saving, error, fetch, save, reset }
})
