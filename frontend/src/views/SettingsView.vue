<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { useSettingsStore } from '../stores/settings'
import { useAuthStore } from '../stores/auth'
import { defaultsPatch, keyPatch, providerPatch, testKey } from '../api/settings'
import type { SettingsUpdate, TestTarget } from '../api/settings'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseInput from '../components/ui/BaseInput.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'
import KeyField from '../components/settings/KeyField.vue'

const store = useSettingsStore()
const auth = useAuthStore()
const router = useRouter()
const route = useRoute()

const providers = [
  { key: 'openai', label: 'OpenAI', description: 'GPT chat models', needsKey: true, tile: 'bg-gray-900 text-white', baseHint: 'https://api.openai.com/v1', docs: 'platform.openai.com' },
  { key: 'claude', label: 'Anthropic Claude', description: 'Claude chat models', needsKey: true, tile: 'bg-orange-100 text-orange-700', baseHint: 'Default endpoint', docs: 'console.anthropic.com' },
  { key: 'gemini', label: 'Google Gemini', description: 'Gemini chat models', needsKey: true, tile: 'bg-indigo-100 text-indigo-700', baseHint: 'https://generativelanguage.googleapis.com/v1beta', docs: 'aistudio.google.com/apikey' },
  { key: 'deepseek', label: 'DeepSeek', description: 'DeepSeek chat models', needsKey: true, tile: 'bg-blue-100 text-blue-700', baseHint: 'https://api.deepseek.com', docs: 'platform.deepseek.com' },
  { key: 'ollama', label: 'Ollama', description: 'Local models — no API key needed', needsKey: false, tile: 'bg-primary-100 text-primary-700', baseHint: 'http://localhost:11434', docs: 'ollama.com' },
]

const sections = [
  { id: 'account', label: 'Account' },
  { id: 'embeddings', label: 'Embeddings' },
  { id: 'defaults', label: 'Default model' },
  { id: 'providers', label: 'Model providers' },
  { id: 'search', label: 'Search engines' },
  { id: 'documents', label: 'Documents' },
]

const searchEngines: { key: 'tavily' | 'serpapi' | 'brave'; label: string; docs: string }[] = [
  { key: 'tavily', label: 'Tavily', docs: 'tavily.com' },
  { key: 'serpapi', label: 'SerpAPI', docs: 'serpapi.com' },
  { key: 'brave', label: 'Brave', docs: 'brave.com/search/api' },
]

const providerLabels: Record<string, string> = { openai: 'OpenAI', deepseek: 'DeepSeek', claude: 'Claude', gemini: 'Gemini', ollama: 'Ollama' }

// Each card saves on its own. A save sends only that card's fields.
async function apply(update: SettingsUpdate) {
  await store.save(update)
}
const saveKey = (target: string) => (key: string) => apply(keyPatch(target, key))
const runKeyTest = (target: TestTarget) => (key?: string) => testKey(target, key)

// "Saved" flashes next to whatever was just saved, keyed by card.
const flashed = reactive<Record<string, boolean>>({})
const errors = reactive<Record<string, string>>({})
const busy = reactive<Record<string, boolean>>({})
const timers: Record<string, ReturnType<typeof setTimeout>> = {}
function flash(id: string) {
  flashed[id] = true
  clearTimeout(timers[id])
  timers[id] = setTimeout(() => (flashed[id] = false), 2500)
}
async function run(id: string, fn: () => Promise<void>) {
  busy[id] = true
  errors[id] = ''
  try {
    await fn()
    flash(id)
  } catch (err: any) {
    errors[id] = err?.response?.data?.error || 'Could not save'
  } finally {
    busy[id] = false
  }
}

// Default model: picking a tile saves at once; the model name has its own Save.
const defaultModel = ref('')
const savedDefaultModel = computed(() => store.settings?.default_model || '')
const defaultModelChanged = computed(() => defaultModel.value.trim() !== savedDefaultModel.value)
function pickDefault(provider: string) {
  if (provider === store.settings?.default_provider) return
  defaultModel.value = ''
  run('defaults', () => apply(defaultsPatch(provider, '')))
}
function saveDefaultModel() {
  if (!defaultModelChanged.value) return
  run('defaults', () => apply(defaultsPatch(store.settings?.default_provider || 'auto', defaultModel.value)))
}

// Provider model / base URL, edited inside each provider card.
const providerFields = reactive<Record<string, { model: string; base_url: string }>>({})
function providerChanged(key: string) {
  const view = store.settings?.providers?.[key]
  const f = providerFields[key]
  return !!f && (f.model.trim() !== (view?.model || '') || f.base_url.trim() !== (view?.base_url || ''))
}
function resetProvider(key: string) {
  const view = store.settings?.providers?.[key]
  providerFields[key] = { model: view?.model || '', base_url: view?.base_url || '' }
}
function saveProvider(key: string) {
  run('provider-' + key, async () => {
    await apply(providerPatch(key, providerFields[key]))
    resetProvider(key)
  })
}

// Document summaries: the switch saves at once.
const summariesAvailable = computed(() => store.settings?.documents?.summaries_available !== false)
const summarizeOn = computed(() => store.settings?.documents?.summarize !== false)
function toggleSummaries() {
  run('documents', () => apply({ summarize_documents: !summarizeOn.value }))
}

function syncFromStore() {
  defaultModel.value = store.settings?.default_model || ''
  for (const p of providers) resetProvider(p.key)
}

const expanded = ref<string | null>(null)
const activeSection = ref('account')

// Typed but unsaved keys or fields: ask before leaving the page.
const dirtyKeys = reactive(new Set<string>())
function markDirty(id: string, dirty: boolean) {
  if (dirty) dirtyKeys.add(id)
  else dirtyKeys.delete(id)
}
const hasUnsaved = computed(() => dirtyKeys.size > 0 || defaultModelChanged.value || providers.some((p) => providerChanged(p.key)))
onBeforeRouteLeave(() => (hasUnsaved.value ? window.confirm('You have changes that are not saved. Leave anyway?') : true))
function beforeUnload(e: BeforeUnloadEvent) {
  if (hasUnsaved.value) e.preventDefault()
}

// Highlight the section nav entry for whatever is on screen.
let observer: IntersectionObserver | null = null
onMounted(async () => {
  window.addEventListener('beforeunload', beforeUnload)
  await store.fetch()
  syncFromStore()
  await nextTick() // sections render once settings have loaded
  const hash = route.hash.replace(/^#/, '')
  if (hash && sections.some((s) => s.id === hash)) scrollTo(hash)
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
onBeforeUnmount(() => {
  observer?.disconnect()
  window.removeEventListener('beforeunload', beforeUnload)
  for (const t of Object.values(timers)) clearTimeout(t)
})

function status(key: string): { label: string; tone: 'user' | 'server' | 'off' } {
  const view = store.settings?.providers?.[key]
  if (view?.has_user_key) return { label: 'Your key', tone: 'user' }
  if (view?.configured) return { label: key === 'ollama' ? 'Enabled' : 'Ready', tone: 'server' }
  return { label: 'Not set up', tone: 'off' }
}

const defaultOptions = computed(() => [
  { value: 'auto', label: 'Auto', description: 'First available provider', usable: true },
  ...providers.map((p) => ({
    value: p.key,
    label: p.label.replace('Anthropic ', ''),
    description: store.settings?.providers?.[p.key]?.model || '',
    usable: !!store.settings?.providers?.[p.key]?.configured,
  })),
])

const searchReady = computed(() => !!store.settings?.readiness?.search)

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
  <div class="mx-auto max-w-6xl px-4 sm:px-8 py-8 pb-16">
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

        <!-- Embeddings -->
        <section id="embeddings" class="scroll-mt-20 animate-source-in" style="animation-delay: 30ms">
          <div class="flex items-center justify-between gap-3">
            <h2 class="text-sm font-semibold text-gray-900">Embeddings</h2>
            <span
              v-if="store.settings?.embedding"
              :class="[
                'inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-medium',
                !store.settings.embedding.needs_key ? 'bg-sky-50 text-sky-700' : store.settings.embedding.has_key ? 'bg-primary-50 text-primary-700' : 'bg-amber-50 text-amber-700',
              ]"
            >
              <span :class="['w-1.5 h-1.5 rounded-full', !store.settings.embedding.needs_key ? 'bg-sky-500' : store.settings.embedding.has_key ? 'bg-primary-500' : 'bg-amber-500']" />
              {{ !store.settings.embedding.needs_key ? 'Server' : store.settings.embedding.has_key ? 'Ready' : 'Required' }}
            </span>
          </div>
          <p class="mb-3 mt-0.5 text-xs text-gray-500">Used to index your documents and search them. Uploads wait until this is set.</p>
          <div
            v-if="store.settings?.embedding"
            :class="[
              'rounded-2xl border bg-white p-5 shadow-card',
              store.settings.embedding.needs_key && !store.settings.embedding.has_key ? 'border-amber-200' : 'border-border',
            ]"
          >
            <p class="mb-3 text-sm text-gray-700">
              <span class="font-mono text-[0.8rem]">{{ store.settings.embedding.model }}</span>
              · {{ providerLabels[store.settings.embedding.provider] || store.settings.embedding.provider }}
              <span class="text-xs text-gray-400">(set by this server)</span>
            </p>
            <p v-if="!store.settings.embedding.needs_key" class="text-sm text-gray-500">Handled by this server</p>
            <p v-else-if="store.settings.embedding.from_provider_key" class="mb-3 text-sm text-gray-500">
              Using your {{ providerLabels[store.settings.embedding.provider] || store.settings.embedding.provider }} key from
              <a href="#providers" class="text-primary-700 hover:underline">Model providers</a>
              (<span class="font-mono text-[0.8rem]">{{ store.settings.embedding.key_hint }}</span>). Add a key below only to use a different one for embeddings.
            </p>
            <KeyField
              v-if="store.settings.embedding.needs_key"
              :saved="store.settings.embedding.has_key && !store.settings.embedding.from_provider_key"
              :key-hint="store.settings.embedding.from_provider_key ? '' : store.settings.embedding.key_hint"
              :docs="providerLabels[store.settings.embedding.provider] ? `your ${providerLabels[store.settings.embedding.provider]} account` : 'your embedding provider'"
              remove-note="New uploads will wait and chat will stop until you add a key again."
              :save="saveKey('embedding')"
              :test="runKeyTest('embedding')"
              @dirty="markDirty('embedding', $event)"
            />
          </div>
        </section>

        <!-- Defaults -->
        <section id="defaults" class="scroll-mt-20 animate-source-in" style="animation-delay: 60ms">
          <div class="flex items-center justify-between gap-3">
            <h2 class="text-sm font-semibold text-gray-900">Default model</h2>
            <Transition name="toast">
              <span v-if="flashed['defaults']" class="inline-flex items-center gap-1 text-xs font-medium text-primary-700">
                <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" /></svg>
                Saved
              </span>
            </Transition>
          </div>
          <p class="mb-3 mt-0.5 text-xs text-gray-500">Used when the model picker in Chat or Research is left on <span class="font-medium text-gray-700">Auto</span>. Changes save as you pick.</p>
          <div class="rounded-2xl border border-border bg-white p-5 shadow-card">
            <div class="grid grid-cols-2 gap-2 sm:grid-cols-5">
              <button
                v-for="opt in defaultOptions"
                :key="opt.value"
                type="button"
                :disabled="!opt.usable || busy['defaults']"
                @click="pickDefault(opt.value)"
                :class="[
                  'relative rounded-xl border p-3 text-left transition-all',
                  (store.settings?.default_provider || 'auto') === opt.value
                    ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20'
                    : 'border-border hover:border-gray-300 hover:bg-surface-secondary',
                  !opt.usable && 'opacity-45 cursor-not-allowed hover:bg-transparent hover:border-border',
                ]"
                :title="opt.usable ? '' : 'Add an API key below to use this provider'"
              >
                <span class="block text-sm font-medium text-gray-900">{{ opt.label }}</span>
                <span class="block truncate text-[11px] text-gray-500">{{ opt.usable ? opt.description || ' ' : 'Not set up' }}</span>
                <span v-if="(store.settings?.default_provider || 'auto') === opt.value" class="absolute right-2 top-2 w-4 h-4 rounded-full bg-primary-600 text-white flex items-center justify-center">
                  <svg class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3.5" d="M5 13l4 4L19 7" />
                  </svg>
                </span>
              </button>
            </div>
            <Transition name="slide-fade">
              <div v-if="(store.settings?.default_provider || 'auto') !== 'auto'" class="mt-4 flex max-w-lg items-end gap-2">
                <div class="min-w-0 flex-1">
                  <BaseInput
                    v-model="defaultModel"
                    label="Model"
                    mono
                    :placeholder="store.settings?.providers?.[store.settings?.default_provider || '']?.model || 'Provider default'"
                    hint="Leave blank to use this provider's model"
                    @enter="saveDefaultModel"
                  />
                </div>
                <BaseButton v-if="defaultModelChanged" class="mb-5" :disabled="busy['defaults']" @click="saveDefaultModel">
                  <BaseSpinner v-if="busy['defaults']" size="sm" />
                  Save
                </BaseButton>
              </div>
            </Transition>
            <p v-if="errors['defaults']" class="mt-2 text-xs text-red-600" role="alert">{{ errors['defaults'] }}</p>
          </div>
        </section>

        <!-- Providers -->
        <section id="providers" class="scroll-mt-20 animate-source-in" style="animation-delay: 120ms">
          <h2 class="text-sm font-semibold text-gray-900">Model providers</h2>
          <p class="mb-3 mt-0.5 text-xs text-gray-500">Add a key for at least one provider to chat. Keys are stored encrypted and used only for your account.</p>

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
                <div v-if="expanded === p.key" class="space-y-5 border-t border-border px-4 py-5 sm:px-5">
                  <div v-if="p.needsKey">
                    <p class="mb-1.5 text-sm font-medium text-gray-700">API key</p>
                    <KeyField
                      :saved="!!store.settings?.providers?.[p.key]?.has_user_key"
                      :key-hint="store.settings?.providers?.[p.key]?.key_hint"
                      :docs="p.docs"
                      remove-note="You won't be able to use this provider until you add a key again."
                      :save="saveKey(p.key)"
                      @dirty="markDirty('provider-' + p.key, $event)"
                    />
                  </div>
                  <div v-if="providerFields[p.key]" class="rounded-xl bg-surface-secondary/60 p-4">
                    <div class="grid gap-4 md:grid-cols-2">
                      <BaseInput v-model="providerFields[p.key].model" label="Model" mono placeholder="Provider default" hint="The model ID to call" @enter="saveProvider(p.key)" />
                      <BaseInput v-model="providerFields[p.key].base_url" label="Base URL" mono :placeholder="p.baseHint" hint="Only change for proxies or self-hosted endpoints" @enter="saveProvider(p.key)" />
                    </div>
                    <div class="mt-3 flex min-h-[2.25rem] items-center justify-end gap-2">
                      <p v-if="errors['provider-' + p.key]" class="mr-auto text-xs text-red-600" role="alert">{{ errors['provider-' + p.key] }}</p>
                      <Transition name="toast">
                        <span v-if="flashed['provider-' + p.key] && !providerChanged(p.key)" class="inline-flex items-center gap-1 text-xs font-medium text-primary-700">
                          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" /></svg>
                          Saved
                        </span>
                      </Transition>
                      <template v-if="providerChanged(p.key)">
                        <BaseButton variant="ghost" size="sm" :disabled="busy['provider-' + p.key]" @click="resetProvider(p.key)">Undo</BaseButton>
                        <BaseButton size="sm" :disabled="busy['provider-' + p.key]" @click="saveProvider(p.key)">
                          <BaseSpinner v-if="busy['provider-' + p.key]" size="sm" />
                          Save
                        </BaseButton>
                      </template>
                    </div>
                  </div>
                </div>
              </Transition>
            </article>
          </div>
        </section>

        <!-- Search engines -->
        <section id="search" class="scroll-mt-20 animate-source-in" style="animation-delay: 180ms">
          <div class="flex items-center justify-between gap-3">
            <h2 class="text-sm font-semibold text-gray-900">Search engines</h2>
            <span
              v-if="store.settings"
              :class="['inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-medium', searchReady ? 'bg-primary-50 text-primary-700' : 'bg-gray-100 text-gray-500']"
            >
              <span :class="['w-1.5 h-1.5 rounded-full', searchReady ? 'bg-primary-500' : 'bg-gray-400']" />
              {{ searchReady ? 'Ready' : 'Needed for research' }}
            </span>
          </div>
          <p class="mb-3 mt-0.5 text-xs text-gray-500">Needed for Quick and Deep research. One key is enough.</p>
          <div class="divide-y divide-border rounded-2xl border border-border bg-white shadow-card">
            <div v-for="e in searchEngines" :key="e.key" class="p-5">
              <h3 class="mb-2.5 text-sm font-semibold text-gray-900">{{ e.label }}</h3>
              <KeyField
                :saved="!!store.settings?.search?.[e.key]?.has_key"
                :key-hint="store.settings?.search?.[e.key]?.key_hint"
                :docs="e.docs"
                test-label="Test (uses 1 search)"
                remove-note="Research will use another engine, if you have one."
                :save="saveKey(e.key)"
                :test="runKeyTest(e.key)"
                @dirty="markDirty('search-' + e.key, $event)"
              />
            </div>
            <div class="flex items-center justify-between gap-3 p-5">
              <h3 class="text-sm font-semibold text-gray-900">SearXNG</h3>
              <span class="text-sm text-gray-500">{{ store.settings?.search?.searxng?.configured ? 'Provided by this server' : 'Not set up on this server' }}</span>
            </div>
          </div>
        </section>

        <!-- Documents -->
        <section id="documents" class="scroll-mt-20 animate-source-in" style="animation-delay: 240ms">
          <div class="flex items-center justify-between gap-3">
            <h2 class="text-sm font-semibold text-gray-900">Documents</h2>
            <Transition name="toast">
              <span v-if="flashed['documents']" class="inline-flex items-center gap-1 text-xs font-medium text-primary-700">
                <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" /></svg>
                Saved
              </span>
            </Transition>
          </div>
          <p class="mb-3 mt-0.5 text-xs text-gray-500">How new uploads are processed. Each document shows the model calls it took.</p>
          <div class="rounded-2xl border border-border bg-white p-5 shadow-card">
            <div class="flex items-start justify-between gap-4">
              <div class="min-w-0">
                <h3 class="text-sm font-semibold text-gray-900">Summarize documents</h3>
                <p class="mt-0.5 text-xs text-gray-500">
                  <template v-if="summariesAvailable">
                    Writes a summary of each document after indexing, used for "summarize" and "compare" questions and to find
                    the right document. Costs 1 model call for a short document and up to 25 for a long one. Off: those
                    questions use excerpts instead. Applies to documents processed from now on.
                  </template>
                  <template v-else>Turned off on this server for everyone.</template>
                </p>
              </div>
              <button
                type="button"
                role="switch"
                :aria-checked="summariesAvailable && summarizeOn"
                aria-label="Summarize documents"
                :disabled="!summariesAvailable || busy['documents'] || !store.settings"
                @click="toggleSummaries"
                :class="[
                  'relative inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors',
                  summariesAvailable && summarizeOn ? 'bg-primary-600' : 'bg-gray-200',
                  (!summariesAvailable || busy['documents']) && 'opacity-50 cursor-not-allowed',
                ]"
              >
                <span
                  :class="[
                    'inline-block h-5 w-5 rounded-full bg-white shadow transition-transform',
                    summariesAvailable && summarizeOn ? 'translate-x-5' : 'translate-x-0.5',
                  ]"
                />
              </button>
            </div>
            <p v-if="errors['documents']" class="mt-2 text-xs text-red-600" role="alert">{{ errors['documents'] }}</p>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>
