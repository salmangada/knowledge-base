<script setup lang="ts">
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from './stores/auth'

const auth = useAuthStore()
const router = useRouter()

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
  <div class="min-h-screen bg-gray-50">
    <!-- Navigation -->
    <nav v-if="auth.isAuthenticated" class="bg-white border-b border-gray-200">
      <div class="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8">
        <div class="flex justify-between h-16">
          <div class="flex items-center space-x-8">
            <h1 class="text-xl font-bold text-gray-900">Knowledge Base</h1>
            <router-link
              to="/"
              class="text-gray-600 hover:text-gray-900 px-3 py-2 text-sm font-medium"
              active-class="text-blue-600 border-b-2 border-blue-600"
            >
              Documents
            </router-link>
            <router-link
              to="/chat"
              class="text-gray-600 hover:text-gray-900 px-3 py-2 text-sm font-medium"
              active-class="text-blue-600 border-b-2 border-blue-600"
            >
              Chat
            </router-link>
            <router-link
              to="/search"
              class="text-gray-600 hover:text-gray-900 px-3 py-2 text-sm font-medium"
              active-class="text-blue-600 border-b-2 border-blue-600"
            >
              Search
            </router-link>
          </div>
          <div class="flex items-center space-x-4">
            <span class="text-sm text-gray-600">{{ auth.user?.name }}</span>
            <button
              @click="logout"
              class="text-sm text-red-600 hover:text-red-800"
            >
              Logout
            </button>
          </div>
        </div>
      </div>
    </nav>

    <main>
      <router-view />
    </main>
  </div>
</template>
