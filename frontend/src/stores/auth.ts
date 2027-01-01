import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import * as authApi from '../api/auth'
import { useSettingsStore } from './settings'
import { useDocumentStore } from './documents'
import { useChatStore } from './chat'
import { useDeepResearchStore } from './deepResearch'
import { useGraphStore } from './graph'
import type { User } from '../types'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const token = ref<string>(localStorage.getItem('token') || '')

  const isAuthenticated = computed(() => !!token.value)

  async function login(email: string, password: string) {
    const { data } = await authApi.login(email, password)
    token.value = data.token
    user.value = data.user
    localStorage.setItem('token', data.token)
  }

  async function register(name: string, email: string, password: string) {
    const { data } = await authApi.register(name, email, password)
    token.value = data.token
    user.value = data.user
    localStorage.setItem('token', data.token)
  }

  async function fetchUser() {
    if (!token.value) return
    try {
      const { data } = await authApi.getMe()
      user.value = data
    } catch {
      logout()
    }
  }

  function logout() {
    user.value = null
    token.value = ''
    localStorage.removeItem('token')
    useSettingsStore().reset()
    useDocumentStore().reset()
    useChatStore().reset()
    useDeepResearchStore().reset()
    useGraphStore().reset()
  }

  return { user, token, isAuthenticated, login, register, fetchUser, logout }
})
