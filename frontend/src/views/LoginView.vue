<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import BaseInput from '../components/ui/BaseInput.vue'
import BaseButton from '../components/ui/BaseButton.vue'

const auth = useAuthStore()
const router = useRouter()

const isLogin = ref(true)
const name = ref('')
const email = ref('')
const password = ref('')
const error = ref('')
const loading = ref(false)

async function handleSubmit() {
  error.value = ''
  loading.value = true
  try {
    if (isLogin.value) {
      await auth.login(email.value, password.value)
    } else {
      await auth.register(name.value, email.value, password.value)
    }
    router.push('/')
  } catch (err: any) {
    error.value = err.response?.data?.error || 'Something went wrong'
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="min-h-[calc(100vh-3.5rem)] flex items-center justify-center px-4 py-10">
    <div class="w-full max-w-4xl grid md:grid-cols-2 bg-white rounded-2xl shadow-elevated border border-border overflow-hidden">
      <!-- Brand panel -->
      <div class="hidden md:flex flex-col justify-between p-10 bg-primary-700 text-white">
        <div class="flex items-center gap-2.5">
          <div class="w-9 h-9 rounded-xl bg-white/15 flex items-center justify-center">
            <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6.253v13m0-13C10.832 5.477 9.246 5 7.5 5S4.168 5.477 3 6.253v13C4.168 18.477 5.754 18 7.5 18s3.332.477 4.5 1.253m0-13C13.168 5.477 14.754 5 16.5 5c1.747 0 3.332.477 4.5 1.253v13C19.832 18.477 18.247 18 16.5 18c-1.746 0-3.332.477-4.5 1.253" />
            </svg>
          </div>
          <span class="font-semibold">Knowledge Base</span>
        </div>

        <div>
          <h2 class="text-2xl font-semibold leading-snug">
            Your knowledge, organized and answerable.
          </h2>
          <p class="mt-3 text-sm text-white/80 leading-relaxed">
            Upload documents, build knowledge bases, and chat with your own data — all in one place.
          </p>
          <ul class="mt-6 space-y-3 text-sm text-white/90">
            <li class="flex items-center gap-2.5">
              <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" />
              </svg>
              Hybrid search across all your documents
            </li>
            <li class="flex items-center gap-2.5">
              <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" />
              </svg>
              Bring your own AI model and provider
            </li>
            <li class="flex items-center gap-2.5">
              <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" />
              </svg>
              Local-first options with Ollama
            </li>
          </ul>
        </div>

        <p class="text-xs text-white/50">Production-ready retrieval, right out of the box.</p>
      </div>

      <!-- Form panel -->
      <div class="p-6 sm:p-10">
        <div class="mb-8">
          <h2 class="text-xl font-semibold text-gray-900">
            {{ isLogin ? 'Welcome back' : 'Create your account' }}
          </h2>
          <p class="mt-1 text-sm text-gray-500">
            {{ isLogin ? 'Sign in to continue to your knowledge base' : 'Get started with your knowledge base' }}
          </p>
        </div>

        <form @submit.prevent="handleSubmit" class="space-y-4">
          <Transition name="slide-fade">
            <div
              v-if="error"
              class="flex items-start gap-2 bg-red-50 text-red-700 p-3 rounded-lg text-sm border border-red-100"
            >
              <svg class="w-4 h-4 mt-0.5 shrink-0" fill="currentColor" viewBox="0 0 20 20">
                <path fill-rule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zM8.707 7.293a1 1 0 00-1.414 1.414L8.586 10l-1.293 1.293a1 1 0 101.414 1.414L10 11.414l1.293 1.293a1 1 0 001.414-1.414L11.414 10l1.293-1.293a1 1 0 00-1.414-1.414L10 8.586 8.707 7.293z" clip-rule="evenodd" />
              </svg>
              <span>{{ error }}</span>
            </div>
          </Transition>

          <Transition name="slide-fade">
            <BaseInput
              v-if="!isLogin"
              v-model="name"
              label="Name"
              placeholder="Your name"
            />
          </Transition>

          <BaseInput v-model="email" label="Email" type="email" placeholder="you@example.com" />
          <BaseInput v-model="password" label="Password" type="password" placeholder="••••••••" />

          <BaseButton type="submit" :loading="loading" block>
            {{ isLogin ? 'Sign In' : 'Create Account' }}
          </BaseButton>
        </form>

        <div class="text-center mt-6">
          <button
            type="button"
            @click="isLogin = !isLogin"
            class="text-sm text-gray-500 hover:text-primary-600 transition-colors"
          >
            {{ isLogin ? "Don't have an account? Sign up" : 'Already have an account? Sign in' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
