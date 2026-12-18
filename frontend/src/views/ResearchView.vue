<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useResearchStore } from '../stores/research'
import { useDeepResearchStore } from '../stores/deepResearch'
import { useAuthStore } from '../stores/auth'
import { useSettingsStore } from '../stores/settings'
import { errorMessage, useToastStore } from '../stores/toast'
import ChatWorkspace from '../components/chat/ChatWorkspace.vue'
import { listSearchProviders, type Availability } from '../api/research'
import SetupChecklist from '../components/SetupChecklist.vue'
import { blocksSetup, firstMissing, NEED_MESSAGES, optionalItem, setupItems, type Need } from '../components/setup'
import PillDropdown, { type PillOption } from '../components/chat/PillDropdown.vue'
import DeepResearchControls from '../components/research/DeepResearchControls.vue'
import ReportArea from '../components/research/ReportArea.vue'
import ConfirmDialog from '../components/ui/ConfirmDialog.vue'
import { canDeleteReport } from '../components/research/reportView'
import { relativeTime } from '../components/relativeTime'

const store = useResearchStore()
const deep = useDeepResearchStore()
const auth = useAuthStore()
const settingsStore = useSettingsStore()
const toast = useToastStore()
const route = useRoute()
const router = useRouter()

const provider = ref('')
const model = ref('')
const searchProvider = ref('')

const engines = ref<Availability[]>([])
const enginesState = ref<'loading' | 'ok' | 'failed'>('loading')
// No engine is usable only after a successful answer; a failed fetch doesn't
// block (the server will answer).
const noEngine = computed(() => enginesState.value === 'ok' && !engines.value.some((e) => e.available))

const searchProviders = computed<PillOption[]>(() => [
  { value: '', label: 'Auto', description: 'First available search engine' },
  ...engines.value.map((e) => ({
    value: e.id,
    label: e.name,
    disabled: !e.available,
    description: e.available ? undefined : e.reason === 'no_key' ? 'Add key in Settings' : 'Not set up on this server',
  })),
])

// A choice that isn't usable (or no longer listed) goes back to Auto.
watch(
  [engines, searchProvider],
  () => {
    if (!searchProvider.value || enginesState.value !== 'ok') return
    const e = engines.value.find((x) => x.id === searchProvider.value)
    if (!e || !e.available) searchProvider.value = ''
  },
  { immediate: true },
)

const isReportRoute = computed(() => route.name === 'research-report')
const reportId = computed(() => (isReportRoute.value && typeof route.params.id === 'string' ? route.params.id : ''))
const isDeep = computed(() => auth.isAuthenticated && deep.mode === 'deep')
const showEngine = computed(() => !isDeep.value || deep.sourcesMode !== 'kb')

// Not loaded yet (null): don't block.
const hasPersonalKey = computed(() => settingsStore.readiness?.personal_model ?? true)

// Deep research runs only on the user's own key; without one it can't be picked.
watch(
  [isDeep, hasPersonalKey],
  () => {
    if (isDeep.value && !hasPersonalKey.value) deep.mode = 'quick'
  },
  { immediate: true },
)

const modeOptions = computed<PillOption[]>(() => [
  { value: 'quick', label: 'Quick answer', description: 'One search, a fast cited answer' },
  {
    value: 'deep',
    label: 'Deep research',
    description: !auth.isAuthenticated
      ? 'Sign in to run deep research'
      : hasPersonalKey.value
        ? 'A long cited report · 1–7 min'
        : 'Needs your own API key (Settings)',
    disabled: !auth.isAuthenticated || !hasPersonalKey.value,
  },
])
const modeValue = computed({
  get: () => (isDeep.value ? 'deep' : 'quick'),
  set: (v: string) => (deep.mode = v === 'deep' ? 'deep' : 'quick'),
})

// A provider without the user's own key can't run deep research: fall back to Auto.
watch(
  [isDeep, () => settingsStore.settings],
  () => {
    if (!isDeep.value || !provider.value) return
    const view = settingsStore.settings?.providers?.[provider.value]
    if (view && !view.personal) {
      provider.value = ''
      model.value = ''
    }
  },
  { immediate: true }
)

onMounted(async () => {
  if (auth.isAuthenticated) {
    void settingsStore.fetch()
    deep.startPolling()
    void deep.fetchReports()
  } else {
    // Research needs a login; guests don't call the research API.
    enginesState.value = 'failed'
    return
  }
  try {
    engines.value = await listSearchProviders()
    enginesState.value = 'ok'
  } catch {
    engines.value = []
    enginesState.value = 'failed'
  }
})

onBeforeUnmount(() => {
  deep.stopPolling()
  deep.close()
})

watch(
  reportId,
  async (id) => {
    if (!id) {
      deep.close()
      return
    }
    if (!settingsStore.settings && !settingsStore.loading) void settingsStore.fetch()
    try {
      await deep.open(id)
    } catch (err) {
      if (reportId.value !== id) return
      toast.error('Could not open the report', errorMessage(err))
      router.replace('/research')
    }
  },
  { immediate: true }
)

const reportForArea = computed(() => (deep.current && deep.current.id === reportId.value ? deep.current : null))
const headerTitle = computed(() =>
  isReportRoute.value ? reportForArea.value?.title || reportForArea.value?.query || 'Research report' : store.currentSession?.title || 'New research'
)

const suggestions = [
  { icon: '⚡', text: 'What changed in the latest stable Go release?' },
  { icon: '📊', text: 'Compare Qdrant, Weaviate and pgvector for RAG' },
  { icon: '🧠', text: 'Explain reciprocal rank fusion with an example' },
  { icon: '🔭', text: 'What are the newest techniques for reducing LLM hallucinations?' },
]

const starting = ref(false)
const workspace = ref<InstanceType<typeof ChatWorkspace> | null>(null)

async function send(text: string) {
  if (!isDeep.value) {
    store.send(text, { provider: provider.value, model: model.value, searchProvider: searchProvider.value })
    return
  }
  if (starting.value) return
  starting.value = true
  try {
    const id = await deep.start(text, provider.value, model.value, searchProvider.value)
    await router.push({ name: 'research-report', params: { id } })
  } catch (err) {
    toast.error('Could not start deep research', errorMessage(err))
    // The composer cleared its draft on send; put the question back.
    workspace.value?.setDraft(text)
  } finally {
    starting.value = false
  }
}

const needs = computed<Need[]>(() => {
  if (!isDeep.value) return ['model', 'search']
  const n: Need[] = ['personal_model']
  if (deep.sourcesMode !== 'kb' && !noEngine.value) n.push('search')
  if (deep.sourcesMode !== 'web') n.push('embedding')
  return n
})
// Deep research without any search engine still runs on knowledge bases;
// point the user to Search without blocking the run.
const searchHint = computed(() => isDeep.value && noEngine.value)
const checklist = computed(() => {
  const items = setupItems(settingsStore.readiness, needs.value)
  if (searchHint.value) items.push(optionalItem('search', 'Add a search key to use web sources'))
  return items
})
const setupMissing = computed(() => blocksSetup(checklist.value))

const blockedReason = computed(() => {
  if (!auth.isAuthenticated) return 'Sign in to use research'
  const missing = firstMissing(settingsStore.readiness, needs.value)
  if (missing) return NEED_MESSAGES[missing]
  if (isDeep.value) {
    if (deep.sourcesMode !== 'web' && deep.kbIds.length === 0) return 'Pick at least one knowledge base'
    return undefined
  }
  return store.busy && !store.streaming ? 'Another research thread is still running…' : undefined
})

function newResearch() {
  store.startNew()
  if (isReportRoute.value) router.push('/research')
}

function selectChat(id: string) {
  store.select(id)
  if (isReportRoute.value) router.push('/research')
}

function openReport(id: string) {
  router.push({ name: 'research-report', params: { id } })
}

const pendingDelete = ref<string | null>(null)
async function confirmDeleteReport() {
  const id = pendingDelete.value
  pendingDelete.value = null
  if (!id) return
  try {
    await deep.remove(id)
    if (reportId.value === id) router.push('/research')
  } catch (err) {
    toast.error('Could not delete the report', errorMessage(err))
  }
}

const isActive = (status: string) => status === 'queued' || status === 'running'
function dotClass(status: string) {
  if (isActive(status)) return 'bg-sky-500 animate-pulse'
  if (status === 'failed') return 'bg-red-500'
  if (status === 'cancelled') return 'bg-gray-300'
  return 'bg-emerald-500'
}
</script>

<template>
  <ChatWorkspace
    ref="workspace"
    heading="Research"
    :sessions="store.sessions"
    :current-id="isReportRoute ? null : store.currentId"
    :title="headerTitle"
    :messages="store.messages"
    :streaming="store.streaming"
    :blocked-reason="blockedReason"
    placeholder="Ask a research question…"
    v-model:provider="provider"
    v-model:model="model"
    :personal-only="isDeep"
    @new="newResearch"
    @select="selectChat"
    @rename="store.rename"
    @delete="store.remove"
    @send="send"
    @stop="store.stop()"
  >
    <template #header-extra>
      <span class="hidden md:inline-flex items-center gap-1.5 rounded-full bg-sky-50 px-2.5 py-1 text-[11px] font-medium text-sky-700">
        <span class="relative flex w-1.5 h-1.5">
          <span class="absolute inline-flex h-full w-full rounded-full bg-sky-400 opacity-75 animate-ping" />
          <span class="relative inline-flex w-1.5 h-1.5 rounded-full bg-sky-500" />
        </span>
        Live web
      </span>
    </template>

    <template #sidebar-top="{ close }">
      <div v-if="auth.isAuthenticated" class="mb-2">
        <div class="px-2.5 pt-2 pb-1 text-[10px] font-semibold uppercase tracking-wider text-gray-400">Reports</div>
        <div v-if="deep.reports.length === 0" class="px-2.5 py-2 text-xs text-gray-400">No reports yet</div>
        <div
          v-for="r in deep.reports"
          :key="r.id"
          :class="[
            'group flex items-center rounded-lg text-sm transition-colors',
            reportId === r.id ? 'bg-primary-50 text-primary-800' : 'text-gray-700 hover:bg-surface-secondary',
          ]"
        >
          <button
            type="button"
            class="min-w-0 flex-1 flex items-center gap-2 px-2.5 py-2 text-left"
            @click="openReport(r.id); close()"
          >
            <span :class="['w-2 h-2 rounded-full shrink-0', dotClass(r.status)]" :title="r.status" />
            <span class="truncate flex-1">{{ r.title || r.query }}</span>
            <span
              :class="['text-[11px] text-gray-400 shrink-0', canDeleteReport(r.status) && 'group-hover:hidden group-focus-within:hidden']"
            >
              {{ relativeTime(r.created_at) }}
            </span>
          </button>
          <button
            v-if="canDeleteReport(r.status)"
            type="button"
            class="hidden group-hover:flex group-focus-within:flex shrink-0 mr-1.5 p-1 rounded text-gray-400 hover:text-red-600 hover:bg-white"
            title="Delete report"
            aria-label="Delete report"
            @click.stop="pendingDelete = r.id"
          >
            <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
            </svg>
          </button>
        </div>
        <div class="mx-2.5 mt-2 border-t border-border" />
        <div class="px-2.5 pt-3 pb-1 text-[10px] font-semibold uppercase tracking-wider text-gray-400">Chats</div>
        <ConfirmDialog
          :open="pendingDelete !== null"
          title="Delete this report?"
          description="The report and its sources will be removed permanently."
          @close="pendingDelete = null"
          @confirm="confirmDeleteReport"
        />
      </div>
    </template>

    <template v-if="isReportRoute" #main>
      <ReportArea :report="reportForArea" :live="deep.live" />
    </template>

    <template #tools>
      <PillDropdown v-model="modeValue" :options="modeOptions" heading="Mode">
        <template #icon>
          <svg class="w-3.5 h-3.5 text-amber-500" fill="currentColor" viewBox="0 0 20 20">
            <path d="M11.3 1.05a.75.75 0 01.45.8L11 7.5h4.25a.75.75 0 01.58 1.23l-6.5 8a.75.75 0 01-1.33-.58L8.5 11.5H4.75a.75.75 0 01-.58-1.23l6.5-8a.75.75 0 01.63-.22z" />
          </svg>
        </template>
      </PillDropdown>
      <DeepResearchControls v-if="isDeep" :web-available="!noEngine" />
      <PillDropdown v-if="showEngine" v-model="searchProvider" :options="searchProviders" heading="Search engine" prefix="Web">
        <template #icon>
          <svg class="w-3.5 h-3.5 text-sky-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 12a9 9 0 01-9 9m9-9a9 9 0 00-9-9m9 9H3m9 9a9 9 0 01-9-9m9 9c1.657 0 3-4.03 3-9s-1.343-9-3-9m0 18c-1.657 0-3-4.03-3-9s1.343-9 3-9" />
          </svg>
        </template>
      </PillDropdown>
    </template>

    <template #empty="{ ask }">
      <div v-if="!auth.isAuthenticated" class="pt-10 sm:pt-16 text-center animate-msg-in">
        <h2 class="text-xl font-semibold text-gray-900">Sign in to use research</h2>
        <p class="mt-1.5 text-sm text-gray-500">Research runs on your own keys, so it needs an account.</p>
        <router-link :to="{ name: 'login' }" class="mt-4 inline-block rounded-lg bg-primary-600 px-4 py-2 text-sm font-medium text-white hover:bg-primary-700">
          Sign in
        </router-link>
      </div>
      <div v-else-if="setupMissing" class="pt-10 sm:pt-16">
        <SetupChecklist title="Finish setup to start researching" :items="checklist" />
      </div>
      <div v-else class="pt-8 sm:pt-14 text-center">
        <SetupChecklist
          v-if="searchHint"
          class="mb-6"
          title="Optional: research the web too"
          :items="checklist.filter((i) => i.optional)"
        />
        <!-- Animated globe -->
        <div class="relative mx-auto mb-6 w-24 h-24 animate-msg-in">
          <div class="absolute inset-0 rounded-full bg-gradient-to-br from-sky-400/20 to-primary-500/20 blur-xl" />
          <div class="absolute inset-0 rounded-full border border-dashed border-sky-300 animate-orbit" />
          <div class="absolute inset-3 rounded-full border border-primary-200 animate-orbit" style="animation-direction: reverse; animation-duration: 5s" />
          <span class="absolute top-0 left-1/2 -ml-1 w-2 h-2 rounded-full bg-sky-500 shadow" />
          <div class="absolute inset-6 rounded-full bg-gradient-to-br from-sky-500 to-primary-600 text-white flex items-center justify-center shadow-elevated">
            <svg class="w-6 h-6" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M21 12a9 9 0 01-9 9m9-9a9 9 0 00-9-9m9 9H3m9 9a9 9 0 01-9-9m9 9c1.657 0 3-4.03 3-9s-1.343-9-3-9m0 18c-1.657 0-3-4.03-3-9s1.343-9 3-9" />
            </svg>
          </div>
        </div>
        <h2 class="text-xl font-semibold text-gray-900 animate-msg-in" style="animation-delay: 60ms">Research anything on the web</h2>
        <p class="mt-1.5 text-sm text-gray-500 animate-msg-in" style="animation-delay: 120ms">
          Searches live sources, reads them, and writes a cited answer. Each thread keeps its own context for follow-ups.
        </p>
        <div class="mt-8 grid gap-2 sm:grid-cols-2 text-left">
          <button
            v-for="(s, i) in suggestions"
            :key="s.text"
            type="button"
            @click="ask(s.text)"
            :style="{ animationDelay: `${180 + i * 70}ms` }"
            class="animate-source-in group flex items-start gap-3 rounded-xl border border-border bg-white p-3 text-sm text-gray-700 hover:border-sky-300 hover:shadow-card-hover hover-lift"
          >
            <span class="text-base leading-none mt-0.5">{{ s.icon }}</span>
            <span class="flex-1">{{ s.text }}</span>
            <svg class="w-4 h-4 text-gray-300 group-hover:text-sky-500 transition-colors shrink-0 mt-0.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 7l5 5m0 0l-5 5m5-5H6" />
            </svg>
          </button>
        </div>
      </div>
    </template>
  </ChatWorkspace>
</template>
