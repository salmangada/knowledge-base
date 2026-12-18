<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useSettingsStore } from '../stores/settings'
import { useAuthStore } from '../stores/auth'
import { errorMessage, useToastStore } from '../stores/toast'
import type { SettingsUpdate } from '../api/settings'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseInput from '../components/ui/BaseInput.vue'
import BaseToggle from '../components/ui/BaseToggle.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'

const store = useSettingsStore()
const auth = useAuthStore()
const toast = useToastStore()
const router = useRouter()

interface ProviderForm {
  api_key: string
  base_url: string
  model: string
  clearKey: boolean
}

const providers = [
  { key: 'openai', label: 'OpenAI', description: 'GPT chat models and embeddings', needsKey: true, tile: 'bg-gray-900 text-white', baseHint: 'https://api.openai.com/v1', docs: 'platform.openai.com' },
  { key: 'claude', label: 'Anthropic Claude', description: 'Claude chat models', needsKey: true, tile: 'bg-orange-100 text-orange-700', baseHint: 'Default endpoint', docs: 'console.anthropic.com' },
  { key: 'deepseek', label: 'DeepSeek', description: 'DeepSeek chat models', needsKey: true, tile: 'bg-blue-100 text-blue-700', baseHint: 'https://api.deepseek.com', docs: 'platform.deepseek.com' },
  { key: 'ollama', label: 'Ollama', description: 'Local models — no API key needed', needsKey: false, tile: 'bg-primary-100 text-primary-700', baseHint: 'http://localhost:11434', docs: 'ollama.com' },
]

const sections = [
  { id: 'account', label: 'Account' },
  { id: 'defaults', label: 'Default model' },
  { id: 'providers', label: 'Providers' },
]

const form = reactive<{
  default_provider: string
  default_model: string
  providers: Record<string, ProviderForm>
}>({
  default_provider: 'auto',
  default_model: '',
  providers: Object.fromEntries(providers.map((p) => [p.key, { api_key: '', base_url: '', model: '', clearKey: false }])),
})

const snapshot = ref('')
const expanded = ref<string | null>(null)
const showKey = reactive<Record<string, boolean>>({})
const activeSection = ref('account')

const dirty = computed(() => snapshot.value !== '' && JSON.stringify(form) !== snapshot.value)

// Highlight the section nav entry for whatever is on screen.
let observer: IntersectionObserver | null = null
onMounted(async () => {
  await store.fetch()
  hydrate()
  await nextTick() // sections render once settings have loaded
  observer = new IntersectionObserver(
    (entries) => {
      const visible = entries.filter((e) => e.isIntersecting).sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)
      if (visible[0]) activeSection.value = visible[0].target.id
    },
    { rootMargin: '-80px 0px -55% 0px' }
  )
  for (const s of sections) {
    const el = document.getElementById(s.id)
    if (el) observer.observe(el)
  }
})
onBeforeUnmount(() => observer?.disconnect())

function hydrate() {
  const s = store.settings
  form.default_provider = s?.default_provider || 'auto'
  form.default_model = s?.default_model || ''
  for (const p of providers) {
    const view = s?.providers?.[p.key]
    form.providers[p.key] = { api_key: '', base_url: view?.base_url || '', model: view?.model || '', clearKey: false }
  }
  snapshot.value = JSON.stringify(form)
}

function status(key: string): { label: string; tone: 'user' | 'server' | 'off' } {
  const view = store.settings?.providers?.[key]
  if (view?.has_user_key) return { label: 'Your key', tone: 'user' }
  if (view?.configured) return { label: key === 'ollama' ? 'Enabled' : 'Server key', tone: 'server' }
  return { label: 'Not set up', tone: 'off' }
}

function isUsable(key: string) {
  const view = store.settings?.providers?.[key]
  return !!view?.configured || !!form.providers[key].api_key.trim()
}

const defaultOptions = computed(() => [
  { value: 'auto', label: 'Auto', description: 'First available provider', usable: true },
  ...providers.map((p) => ({ value: p.key, label: p.label.replace('Anthropic ', ''), description: store.settings?.providers?.[p.key]?.model || '', usable: isUsable(p.key) })),
])

async function save() {
  const payload: SettingsUpdate = {
    default_provider: form.default_provider,
    default_model: form.default_provider === 'auto' ? '' : form.default_model.trim(),
    providers: {},
  }
  for (const p of providers) {
    const f = form.providers[p.key]
    payload.providers[p.key] = {
      base_url: f.base_url.trim(),
      model: f.model.trim(),
      api_key: f.clearKey ? '' : f.api_key.trim() ? f.api_key.trim() : null,
    }
  }
  try {
    await store.save(payload)
    hydrate()
    toast.success('Settings saved', 'New chats will use these models.')
  } catch (err) {
    toast.error('Could not save settings', errorMessage(err))
  }
}

function scrollTo(id: string) {
  activeSection.value = id
  document.getElementById(id)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

function logout() {
  auth.logout()
  router.push('/login')
}

const memberSince = computed(() =>
  auth.user?.created_at ? new Date(auth.user.created_at).toLocaleDateString(undefined, { month: 'long', year: 'numeric' }) : ''
)
</script>

<template>
  <div class="mx-auto max-w-6xl px-4 sm:px-8 py-8 pb-32">
    <header class="mb-8 animate-msg-in">
      <h1 class="text-2xl font-semibold tracking-tight text-gray-900">Settings</h1>
      <p class="mt-1 text-sm text-gray-500">Manage your account and the AI models used for chat and research.</p>
    </header>

    <div v-if="store.loading && !store.settings" class="flex justify-center py-24">
      <BaseSpinner size="lg" />
    </div>

    <div v-else class="grid gap-8 lg:grid-cols-[200px_1fr]">
      <!-- Section nav -->
      <nav class="hidden lg:block">
        <ul class="sticky top-20 space-y-0.5">
          <li v-for="s in sections" :key="s.id">
            <button
              type="button"
              @click="scrollTo(s.id)"
              :class="[
                'w-full rounded-lg px-3 py-2 text-left text-sm transition-colors',
                activeSection === s.id ? 'bg-primary-50 font-medium text-primary-800' : 'text-gray-600 hover:bg-surface-tertiary hover:text-gray-900',
              ]"
            >
              {{ s.label }}
            </button>
          </li>
        </ul>
      </nav>

      <div class="min-w-0 space-y-8">
        <p v-if="store.error && !store.settings" class="rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">{{ store.error }}</p>

        <!-- Account -->
        <section id="account" class="scroll-mt-20 animate-source-in">
          <h2 class="mb-3 text-sm font-semibold text-gray-900">Account</h2>
          <div class="flex flex-col gap-4 rounded-2xl border border-border bg-white p-5 shadow-card sm:flex-row sm:items-center">
            <span class="w-14 h-14 shrink-0 rounded-2xl bg-gradient-to-br from-primary-500 to-primary-700 text-white flex items-center justify-center text-xl font-semibold shadow-card">
              {{ auth.user?.name?.charAt(0)?.toUpperCase() || 'U' }}
            </span>
            <div class="min-w-0 flex-1">
              <p class="truncate text-base font-semibold text-gray-900">{{ auth.user?.name }}</p>
              <p class="truncate text-sm text-gray-500">{{ auth.user?.email }}</p>
              <p v-if="memberSince" class="mt-0.5 text-xs text-gray-400">Member since {{ memberSince }}</p>
            </div>
            <BaseButton variant="secondary" @click="logout">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M17 16l4-4m0 0l-4-4m4 4H7m6 4v1a3 3 0 01-3 3H6a3 3 0 01-3-3V7a3 3 0 013-3h4a3 3 0 013 3v1" />
              </svg>
              Sign out
            </BaseButton>
          </div>
        </section>

        <!-- Defaults -->
        <section id="defaults" class="scroll-mt-20 animate-source-in" style="animation-delay: 60ms">
          <h2 class="text-sm font-semibold text-gray-900">Default model</h2>
          <p class="mb-3 mt-0.5 text-xs text-gray-500">Used when the model picker in Chat or Research is left on <span class="font-medium text-gray-700">Auto</span>.</p>
          <div class="rounded-2xl border border-border bg-white p-5 shadow-card">
            <div class="grid grid-cols-2 gap-2 sm:grid-cols-5">
              <button
                v-for="opt in defaultOptions"
                :key="opt.value"
                type="button"
                :disabled="!opt.usable"
                @click="form.default_provider = opt.value"
                :class="[
                  'relative rounded-xl border p-3 text-left transition-all',
                  form.default_provider === opt.value
                    ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20'
                    : 'border-border hover:border-gray-300 hover:bg-surface-secondary',
                  !opt.usable && 'opacity-45 cursor-not-allowed hover:bg-transparent hover:border-border',
                ]"
                :title="opt.usable ? '' : 'Add an API key below to use this provider'"
              >
                <span class="block text-sm font-medium text-gray-900">{{ opt.label }}</span>
                <span class="block truncate text-[11px] text-gray-500">{{ opt.usable ? opt.description || ' ' : 'Not set up' }}</span>
                <span v-if="form.default_provider === opt.value" class="absolute right-2 top-2 w-4 h-4 rounded-full bg-primary-600 text-white flex items-center justify-center">
                  <svg class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3.5" d="M5 13l4 4L19 7" />
                  </svg>
                </span>
              </button>
            </div>
            <Transition name="slide-fade">
              <div v-if="form.default_provider !== 'auto'" class="mt-4 max-w-sm">
                <BaseInput
                  v-model="form.default_model"
                  label="Model"
                  mono
                  :placeholder="store.settings?.providers?.[form.default_provider]?.model || 'Provider default'"
                  hint="Leave blank to use this provider's model below"
                />
              </div>
            </Transition>
          </div>
        </section>

        <!-- Providers -->
        <section id="providers" class="scroll-mt-20 animate-source-in" style="animation-delay: 120ms">
          <h2 class="text-sm font-semibold text-gray-900">Providers</h2>
          <p class="mb-3 mt-0.5 text-xs text-gray-500">Your own keys override the server's and are stored encrypted. Leave a field blank to keep the current value.</p>

          <div class="space-y-3">
            <article
              v-for="p in providers"
              :key="p.key"
              :class="[
                'rounded-2xl border bg-white shadow-card transition-all',
                expanded === p.key ? 'border-primary-200' : 'border-border',
              ]"
            >
              <button
                type="button"
                class="flex w-full items-center gap-3 p-4 text-left"
                @click="expanded = expanded === p.key ? null : p.key"
                :aria-expanded="expanded === p.key"
              >
                <span :class="['w-10 h-10 shrink-0 rounded-xl flex items-center justify-center text-sm font-bold', p.tile]">
                  {{ p.label.replace('Anthropic ', '').charAt(0) }}
                </span>
                <span class="min-w-0 flex-1">
                  <span class="block text-sm font-semibold text-gray-900">{{ p.label }}</span>
                  <span class="block truncate text-xs text-gray-500">
                    {{ p.description }}
                    <template v-if="store.settings?.providers?.[p.key]?.model"> · <span class="font-mono">{{ store.settings.providers[p.key].model }}</span></template>
                  </span>
                </span>
                <span
                  :class="[
                    'shrink-0 inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-medium',
                    status(p.key).tone === 'user' ? 'bg-primary-50 text-primary-700' : status(p.key).tone === 'server' ? 'bg-sky-50 text-sky-700' : 'bg-gray-100 text-gray-500',
                  ]"
                >
                  <span :class="['w-1.5 h-1.5 rounded-full', status(p.key).tone === 'user' ? 'bg-primary-500' : status(p.key).tone === 'server' ? 'bg-sky-500' : 'bg-gray-400']" />
                  {{ status(p.key).label }}
                </span>
                <svg :class="['w-4 h-4 shrink-0 text-gray-400 chevron-rotate', expanded === p.key && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
                </svg>
              </button>

              <Transition name="slide-fade">
                <div v-if="expanded === p.key" class="border-t border-border px-4 py-5 sm:px-5">
                  <div class="grid gap-5 md:grid-cols-2">
                    <div v-if="p.needsKey" class="md:col-span-2">
                      <BaseInput
                        v-model="form.providers[p.key].api_key"
                        :type="showKey[p.key] ? 'text' : 'password'"
                        label="API key"
                        mono
                        :disabled="form.providers[p.key].clearKey"
                        :placeholder="store.settings?.providers?.[p.key]?.key_hint || 'Paste your API key'"
                        :hint="store.settings?.providers?.[p.key]?.has_user_key ? 'A key is saved. Paste a new one to replace it.' : `Get a key from ${p.docs}`"
                      >
                        <template #suffix>
                          <button
                            type="button"
                            @click.prevent="showKey[p.key] = !showKey[p.key]"
                            class="rounded-md p-1 text-gray-400 hover:text-gray-700"
                            :aria-label="showKey[p.key] ? 'Hide key' : 'Show key'"
                          >
                            <svg v-if="!showKey[p.key]" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M2.036 12.322a1.012 1.012 0 010-.639C3.423 7.51 7.36 4.5 12 4.5c4.638 0 8.573 3.007 9.963 7.178.07.207.07.431 0 .639C20.577 16.49 16.64 19.5 12 19.5c-4.638 0-8.573-3.007-9.963-7.178z" />
                              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
                            </svg>
                            <svg v-else class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3.98 8.223A10.477 10.477 0 001.934 12C3.226 16.338 7.244 19.5 12 19.5c.993 0 1.953-.138 2.863-.395M6.228 6.228A10.45 10.45 0 0112 4.5c4.756 0 8.773 3.162 10.065 7.498a10.523 10.523 0 01-4.293 5.774M6.228 6.228L3 3m3.228 3.228l3.65 3.65m7.894 7.894L21 21m-3.228-3.228l-3.65-3.65m0 0a3 3 0 10-4.243-4.243m4.242 4.242L9.88 9.88" />
                            </svg>
                          </button>
                        </template>
                      </BaseInput>
                      <div v-if="store.settings?.providers?.[p.key]?.has_user_key" class="mt-3 rounded-lg bg-surface-secondary px-3 py-2.5">
                        <BaseToggle
                          v-model="form.providers[p.key].clearKey"
                          label="Remove my saved key"
                          description="Falls back to the server's key, if it has one"
                        />
                      </div>
                    </div>
                    <BaseInput v-model="form.providers[p.key].model" label="Model" mono placeholder="Provider default" hint="e.g. the model ID to call" />
                    <BaseInput v-model="form.providers[p.key].base_url" label="Base URL" mono :placeholder="p.baseHint" hint="Only change for proxies or self-hosted endpoints" />
                  </div>
                </div>
              </Transition>
            </article>
          </div>
        </section>
      </div>
    </div>

    <!-- Unsaved changes bar -->
    <Transition name="toast">
      <div v-if="dirty" class="fixed inset-x-0 bottom-5 z-40 flex justify-center px-4">
        <div class="flex w-full max-w-xl items-center gap-3 rounded-2xl border border-border bg-gray-900 px-4 py-3 text-white shadow-elevated">
          <span class="w-2 h-2 shrink-0 rounded-full bg-amber-400 animate-pulse" />
          <span class="flex-1 text-sm">You have unsaved changes</span>
          <button type="button" @click="hydrate" class="rounded-lg px-3 py-1.5 text-sm text-gray-300 hover:bg-white/10 hover:text-white">Discard</button>
          <button
            type="button"
            @click="save"
            :disabled="store.saving"
            class="inline-flex items-center gap-2 rounded-lg bg-primary-500 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-primary-400 disabled:opacity-60"
          >
            <BaseSpinner v-if="store.saving" size="sm" class="!text-white" />
            Save changes
          </button>
        </div>
      </div>
    </Transition>
  </div>
</template>
