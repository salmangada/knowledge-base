<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useAuthStore } from './stores/auth'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
const mobileMenuOpen = ref(false)

router.afterEach(() => {
  mobileMenuOpen.value = false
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
</script>

<template>
  <div class="min-h-screen bg-surface-secondary">
    <!-- Navigation -->
    <nav class="sticky top-0 z-50 bg-white/80 backdrop-blur-lg border-b border-border">
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8">
        <div class="flex justify-between h-14">
          <!-- Left: Brand + Desktop links -->
          <div class="flex items-center">
            <div class="flex items-center space-x-2 mr-8">
              <div class="w-7 h-7 rounded-lg bg-gradient-to-br from-primary-500 to-primary-700 flex items-center justify-center">
                <svg class="w-4 h-4 text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253" />
                </svg>
              </div>
              <h1 class="text-base font-semibold text-gray-900 hidden sm:block">Knowledge Base</h1>
            </div>

            <!-- Desktop nav links -->
            <div class="hidden md:flex items-center space-x-1">
              <router-link
                to="/research"
                class="px-3 py-1.5 text-sm font-medium rounded-md transition-colors"
                :class="route.name === 'research' ? 'bg-primary-50 text-primary-700' : 'text-gray-600 hover:text-gray-900 hover:bg-gray-100'"
              >
                Research
              </router-link>
              <template v-if="auth.isAuthenticated">
                <router-link
                  to="/"
                  class="px-3 py-1.5 text-sm font-medium rounded-md transition-colors"
                  :class="route.path === '/' ? 'bg-primary-50 text-primary-700' : 'text-gray-600 hover:text-gray-900 hover:bg-gray-100'"
                >
                  Documents
                </router-link>
                <router-link
                  to="/chat"
                  class="px-3 py-1.5 text-sm font-medium rounded-md transition-colors"
                  :class="route.name === 'chat' ? 'bg-primary-50 text-primary-700' : 'text-gray-600 hover:text-gray-900 hover:bg-gray-100'"
                >
                  Chat
                </router-link>
                <router-link
                  to="/search"
                  class="px-3 py-1.5 text-sm font-medium rounded-md transition-colors"
                  :class="route.name === 'search' ? 'bg-primary-50 text-primary-700' : 'text-gray-600 hover:text-gray-900 hover:bg-gray-100'"
                >
                  Search
                </router-link>
              </template>
            </div>
          </div>

          <!-- Right: User + Mobile hamburger -->
          <div class="flex items-center space-x-3">
            <!-- User area (desktop) -->
            <div class="hidden md:flex items-center space-x-3">
              <template v-if="auth.isAuthenticated">
                <div class="flex items-center space-x-2">
                  <div class="w-7 h-7 rounded-full bg-primary-100 flex items-center justify-center text-xs font-semibold text-primary-700">
                    {{ auth.user?.name?.charAt(0)?.toUpperCase() }}
                  </div>
                  <span class="text-sm text-gray-600">{{ auth.user?.name }}</span>
                </div>
                <button
                  @click="logout"
                  class="text-sm text-gray-500 hover:text-red-600 px-2 py-1 rounded-md hover:bg-red-50 transition-colors"
                >
                  Logout
                </button>
              </template>
              <template v-else>
                <router-link
                  to="/login"
                  class="text-sm font-medium text-white bg-primary-600 hover:bg-primary-700 px-4 py-1.5 rounded-md transition-colors"
                >
                  Sign In
                </router-link>
              </template>
            </div>

            <!-- Mobile hamburger -->
            <button
              @click="mobileMenuOpen = !mobileMenuOpen"
              class="md:hidden p-2 rounded-md text-gray-500 hover:text-gray-700 hover:bg-gray-100"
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

      <!-- Mobile menu dropdown -->
      <Transition name="fade">
        <div v-if="mobileMenuOpen" class="md:hidden border-t border-border bg-white">
          <div class="px-4 py-3 space-y-1">
            <router-link
              to="/research"
              class="block px-3 py-2 text-sm font-medium rounded-md"
              :class="route.name === 'research' ? 'bg-primary-50 text-primary-700' : 'text-gray-700 hover:bg-gray-50'"
            >
              Research
            </router-link>
            <template v-if="auth.isAuthenticated">
              <router-link
                to="/"
                class="block px-3 py-2 text-sm font-medium rounded-md"
                :class="route.path === '/' ? 'bg-primary-50 text-primary-700' : 'text-gray-700 hover:bg-gray-50'"
              >
                Documents
              </router-link>
              <router-link
                to="/chat"
                class="block px-3 py-2 text-sm font-medium rounded-md"
                :class="route.name === 'chat' ? 'bg-primary-50 text-primary-700' : 'text-gray-700 hover:bg-gray-50'"
              >
                Chat
              </router-link>
              <router-link
                to="/search"
                class="block px-3 py-2 text-sm font-medium rounded-md"
                :class="route.name === 'search' ? 'bg-primary-50 text-primary-700' : 'text-gray-700 hover:bg-gray-50'"
              >
                Search
              </router-link>
            </template>
          </div>
          <div class="border-t border-border px-4 py-3">
            <template v-if="auth.isAuthenticated">
              <div class="flex items-center space-x-2 mb-2">
                <div class="w-8 h-8 rounded-full bg-primary-100 flex items-center justify-center text-sm font-semibold text-primary-700">
                  {{ auth.user?.name?.charAt(0)?.toUpperCase() }}
                </div>
                <div>
                  <div class="text-sm font-medium text-gray-900">{{ auth.user?.name }}</div>
                  <div class="text-xs text-gray-500">{{ auth.user?.email }}</div>
                </div>
              </div>
              <button
                @click="logout"
                class="w-full text-left px-3 py-2 text-sm text-red-600 hover:bg-red-50 rounded-md"
              >
                Logout
              </button>
            </template>
            <template v-else>
              <router-link
                to="/login"
                class="block w-full text-center text-sm font-medium text-white bg-primary-600 hover:bg-primary-700 px-4 py-2 rounded-md transition-colors"
              >
                Sign In
              </router-link>
            </template>
          </div>
        </div>
      </Transition>
    </nav>

    <main>
      <router-view v-slot="{ Component }">
        <Transition name="page" mode="out-in">
          <component :is="Component" :key="route.path" />
        </Transition>
      </router-view>
    </main>
  </div>
</template>
