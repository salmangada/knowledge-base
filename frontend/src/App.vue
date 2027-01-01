<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useAuthStore } from './stores/auth'
import ToastHost from './components/ui/ToastHost.vue'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
const mobileMenuOpen = ref(false)
const userMenuOpen = ref(false)

router.afterEach(() => {
  mobileMenuOpen.value = false
  userMenuOpen.value = false
})

onMounted(async () => {
  if (auth.isAuthenticated) {
    await auth.fetchUser()
  }
})

function logout() {
  auth.logout()
  router.push('/login')
}

const navItems = [
  { to: '/', name: 'documents', label: 'Documents', icon: 'folder', auth: true },
  { to: '/chat', name: 'chat', label: 'Chat', icon: 'chat', auth: true },
  { to: '/graph', name: 'graph', label: 'Graph', icon: 'graph', auth: true },
  { to: '/eval', name: 'eval', label: 'Eval', icon: 'eval', auth: true },
  { to: '/research', name: 'research', label: 'Research', icon: 'globe' },
]

function isActive(item: { name: string; to: string }) {
  if (item.name === 'documents') return route.path === '/'
  if (item.name === 'graph') return route.path.startsWith('/graph')
  return route.name === item.name
}
</script>

<template>
  <div class="min-h-screen bg-surface-secondary text-gray-900">
    <nav class="sticky top-0 z-50 bg-white/85 backdrop-blur-lg border-b border-border">
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8">
        <div class="flex justify-between h-14">
          <div class="flex items-center">
            <router-link to="/" class="flex items-center gap-2.5 mr-8">
              <div class="w-8 h-8 rounded-xl bg-primary-600 flex items-center justify-center shadow-sm">
                <svg class="w-5 h-5 text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253" />
                </svg>
              </div>
              <span class="text-base font-semibold hidden sm:block">Knowledge Base</span>
            </router-link>

            <div class="hidden md:flex items-center gap-1">
              <router-link
                v-for="item in navItems.filter((n) => !n.auth || auth.isAuthenticated)"
                :key="item.to"
                :to="item.to"
                class="group relative px-3 py-1.5 text-sm font-medium rounded-lg transition-colors"
                :class="isActive(item) ? 'text-primary-700 bg-primary-50' : 'text-gray-600 hover:text-gray-900 hover:bg-surface-tertiary'"
              >
                <span class="inline-flex items-center gap-1.5">
                  <svg
                    v-if="item.icon === 'globe'"
                    class="w-4 h-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 12a9 9 0 01-9 9m9-9a9 9 0 00-9-9m9 9H3m9 9a9 9 0 01-9-9m9 9c1.657 0 3-4.03 3-9s-1.343-9-3-9m0 18c-1.657 0-3-4.03-3-9s1.343-9 3-9" />
                  </svg>
                  <svg
                    v-else-if="item.icon === 'folder'"
                    class="w-4 h-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 7a2 2 0 012-2h4l2 2h8a2 2 0 012 2v9a2 2 0 01-2 2H5a2 2 0 01-2-2V7z" />
                  </svg>
                  <svg
                    v-else-if="item.icon === 'chat'"
                    class="w-4 h-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 12h.01M12 12h.01M16 12h.01M21 12c0 4.418-4.03 8-9 8a9.863 9.863 0 01-4.255-.949L3 20l1.395-3.72C3.512 15.042 3 13.574 3 12c0-4.418 4.03-8 9-8s9 3.582 9 8z" />
                  </svg>
                  <svg
                    v-else-if="item.icon === 'graph'"
                    class="w-4 h-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M7 7a2 2 0 11-4 0 2 2 0 014 0zm14-1a2 2 0 11-4 0 2 2 0 014 0zm-7 12a2 2 0 11-4 0 2 2 0 014 0zM7 7l10-1M6 9l5 7m6.5-8.3L13 16" />
                  </svg>
                  <svg
                    v-else-if="item.icon === 'eval'"
                    class="w-4 h-4"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 19v-6a2 2 0 00-2-2H5a2 2 0 00-2 2v6a2 2 0 002 2h2a2 2 0 002-2zm0 0V9a2 2 0 012-2h2a2 2 0 012 2v10m-6 0a2 2 0 002 2h2a2 2 0 002-2m0 0V5a2 2 0 012-2h2a2 2 0 012 2v14a2 2 0 01-2 2h-2a2 2 0 01-2-2z" />
                  </svg>
                  {{ item.label }}
                </span>
              </router-link>
            </div>
          </div>

          <div class="flex items-center gap-1.5">
            <template v-if="auth.isAuthenticated">
              <router-link
                to="/settings"
                title="Settings"
                aria-label="Settings"
                :class="[
                  'group p-2 rounded-lg transition-colors',
                  route.name === 'settings'
                    ? 'text-primary-700 bg-primary-50'
                    : 'text-gray-500 hover:text-gray-900 hover:bg-surface-tertiary',
                ]"
              >
                <svg class="w-5 h-5 transition-transform duration-500 group-hover:rotate-90" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z" />
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
                </svg>
              </router-link>
              <div class="relative">
                <button
                  @click="userMenuOpen = !userMenuOpen"
                  class="flex items-center gap-2 pl-1 pr-2 py-1 rounded-full hover:bg-surface-tertiary transition-colors"
                >
                  <div class="w-8 h-8 rounded-full bg-primary-600 text-white flex items-center justify-center text-sm font-semibold">
                    {{ auth.user?.name?.charAt(0)?.toUpperCase() || 'U' }}
                  </div>
                  <span class="hidden sm:block text-sm font-medium text-gray-700 max-w-[140px] truncate">
                    {{ auth.user?.name }}
                  </span>
                  <svg class="w-4 h-4 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
                  </svg>
                </button>

                <Transition name="pop">
                  <div v-if="userMenuOpen" class="absolute right-0 top-full mt-1 w-56 bg-white rounded-xl border border-border shadow-elevated overflow-hidden z-50">
                    <div class="px-4 py-3 border-b border-border">
                      <div class="text-sm font-medium text-gray-900 truncate">{{ auth.user?.name }}</div>
                      <div class="text-xs text-gray-500 truncate">{{ auth.user?.email }}</div>
                    </div>
                    <button
                      @click="logout"
                      class="w-full flex items-center gap-2.5 px-4 py-2.5 text-sm text-red-600 hover:bg-red-50 transition-colors"
                    >
                      <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1" />
                      </svg>
                      Log out
                    </button>
                  </div>
                </Transition>

                <div v-if="userMenuOpen" class="fixed inset-0 z-40" @click="userMenuOpen = false" />
              </div>
            </template>
            <router-link
              v-else
              to="/login"
              class="text-sm font-medium text-white bg-primary-600 hover:bg-primary-700 px-4 py-1.5 rounded-lg transition-colors"
            >
              Sign In
            </router-link>

            <button
              @click="mobileMenuOpen = !mobileMenuOpen"
              class="md:hidden p-2 rounded-lg text-gray-500 hover:text-gray-700 hover:bg-surface-tertiary"
              aria-label="Menu"
            >
              <svg v-if="!mobileMenuOpen" class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h16M4 18h16" />
              </svg>
              <svg v-else class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
              </svg>
            </button>
          </div>
        </div>
      </div>
    </nav>

    <Transition name="fade">
      <div v-if="mobileMenuOpen" class="md:hidden border-t border-border bg-white">
        <div class="px-3 py-3 space-y-1">
          <router-link
            v-for="item in navItems.filter((n) => !n.auth || auth.isAuthenticated)"
            :key="item.to"
            :to="item.to"
            class="block px-3 py-2.5 text-sm font-medium rounded-lg"
            :class="isActive(item) ? 'bg-primary-50 text-primary-700' : 'text-gray-700 hover:bg-surface-secondary'"
          >
            {{ item.label }}
          </router-link>
          <router-link
            v-if="auth.isAuthenticated"
            to="/settings"
            class="block px-3 py-2.5 text-sm font-medium rounded-lg text-gray-700 hover:bg-surface-secondary"
          >
            Settings
          </router-link>
        </div>
      </div>
    </Transition>

    <main>
      <router-view v-slot="{ Component }">
        <Transition name="page" mode="out-in">
          <component :is="Component" :key="route.path" />
        </Transition>
      </router-view>
    </main>

    <ToastHost />
  </div>
</template>
