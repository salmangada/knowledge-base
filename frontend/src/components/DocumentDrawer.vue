<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { getDocumentChunks, getDocumentOverview } from '../api/documents'
import { useDocumentStore } from '../stores/documents'
import MarkdownContent from './chat/MarkdownContent.vue'
import BaseSpinner from './ui/BaseSpinner.vue'
import type { Chunk, Document, DocumentOverview } from '../types'
import { isPdf, openingView, ownText, type CitedPassage, type DrawerView } from './citation'
import { currentActivity, formatDuration, queueWait, stepFacts, stepLabel, traceSpan } from './documentTrace'

const props = defineProps<{
  document: Document | null
  /** The passage to open at and highlight. */
  cited?: CitedPassage | null
  /** A file of a Graph section: it has no summary. */
  inSection?: boolean
}>()
const emit = defineEmits<{ close: []; changed: [document: Document] }>()

// pdf.js is large, so it loads with the first PDF opened.
const PdfViewer = defineAsyncComponent(() => import('./PdfViewer.vue'))

// Chunks are loaded a page at a time.
const PAGE_SIZE = 50
// While the document is still being processed, the overview refreshes this often.
const POLL_MS = 3000

const VIEWS: { key: DrawerView; label: string }[] = [
  { key: 'overview', label: 'Overview' },
  { key: 'processing', label: 'Processing' },
  { key: 'document', label: 'Reader' },
  { key: 'chunks', label: 'Chunks' },
  { key: 'original', label: 'Original' },
]
const views = computed(() => VIEWS.filter((v) => v.key !== 'original' || isPdf(props.document?.file_name ?? '')))

const store = useDocumentStore()
const view = ref<DrawerView>('overview')
const copiedId = ref<string | null>(null)

// ---- Overview ----
const overview = ref<DocumentOverview | null>(null)
const overviewLoading = ref(false)
const overviewError = ref('')
let pollTimer: ReturnType<typeof setTimeout> | undefined

const doc = computed<Document | null>(() => overview.value?.document ?? props.document)
const inProgress = computed(() => doc.value?.status === 'pending' || doc.value?.status === 'processing')

async function loadOverview(id: string, quiet = false) {
  clearTimeout(pollTimer)
  if (!quiet) overviewLoading.value = true
  try {
    const { data } = await getDocumentOverview(id)
    if (props.document?.id !== id) return
    overview.value = data
    overviewError.value = ''
  } catch (err) {
    if (props.document?.id !== id) return
    console.error('Failed to fetch document overview:', err)
    if (!quiet) overviewError.value = 'Could not load the overview.'
  } finally {
    if (props.document?.id === id) {
      overviewLoading.value = false
      if (inProgress.value) pollTimer = setTimeout(() => loadOverview(id, true), POLL_MS)
    }
  }
}

const activity = computed(() => (doc.value ? currentActivity(doc.value, overview.value?.progress, props.inSection) : null))
const activityPercent = computed(() => {
  const a = activity.value
  if (!a || !a.total) return null
  return Math.min(100, Math.round(((a.done ?? 0) / a.total) * 100))
})
const trace = computed(() => overview.value?.trace ?? [])
// Latest step first.
const timeline = computed(() => [...trace.value].reverse())
const wait = computed(() => (doc.value ? queueWait(doc.value.created_at, trace.value) : null))
const span = computed(() => traceSpan(trace.value))
const modelCalls = computed(() => trace.value.reduce((n, s) => n + (s.model_calls ?? 0), 0))

// ---- Actions ----
type Action = 'pause' | 'resume' | 'startOver' | 'resummarize'
// Actions that discard work or cost model calls need a second click.
const confirming = ref<Action | null>(null)
let confirmTimer: ReturnType<typeof setTimeout> | undefined
const busy = computed(() => !!doc.value && store.processingIds.includes(doc.value.id))
const canPause = computed(() => inProgress.value)
const canResume = computed(() => doc.value?.status === 'paused' || doc.value?.status === 'failed')
const canStartOver = computed(() => ['ready', 'failed', 'paused'].includes(doc.value?.status ?? ''))
const canResummarize = computed(() => doc.value?.status === 'ready')

const RUN: Record<Action, (id: string) => Promise<Document | null>> = {
  pause: (id) => store.pause(id),
  resume: (id) => store.process(id),
  startOver: (id) => store.startOver(id),
  resummarize: (id) => store.resummarize(id),
}

async function act(action: Action) {
  const id = doc.value?.id
  if (!id) return
  if ((action === 'startOver' || action === 'resummarize') && confirming.value !== action) {
    confirming.value = action
    clearTimeout(confirmTimer)
    confirmTimer = setTimeout(() => (confirming.value = null), 5000)
    return
  }
  confirming.value = null
  const updated = await RUN[action](id)
  if (!updated) return
  emit('changed', updated)
  loadOverview(id, true)
}

const STATUS_STYLES: Record<string, string> = {
  ok: 'bg-emerald-50 text-emerald-700',
  paused: 'bg-amber-50 text-amber-700',
  failed: 'bg-red-50 text-red-700',
  stopped: 'bg-amber-50 text-amber-700',
  skipped: 'bg-surface-tertiary text-gray-500',
}
const DOT_STYLES: Record<string, string> = {
  ok: 'bg-emerald-500',
  paused: 'bg-amber-500',
  failed: 'bg-red-500',
  stopped: 'bg-amber-500',
  skipped: 'bg-gray-300',
}
const STATUS_LABELS: Record<string, string> = { ok: 'Done', failed: 'Failed', stopped: 'Stopped', skipped: 'Skipped', paused: 'Paused' }

function startedAt(iso: string): string {
  return new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

// ---- Chunks (shared by Reader and Chunks) ----
const chunks = ref<Chunk[]>([])
const total = ref(0)
const offset = ref(0)
const filter = ref('')
const chunksLoading = ref(false)
const chunksLoaded = ref(false)
let filterTimer: ReturnType<typeof setTimeout> | undefined
let chunkRequest = 0

async function loadChunks() {
  const id = props.document?.id
  if (!id) return
  const request = ++chunkRequest
  chunksLoading.value = true
  try {
    const q = view.value === 'chunks' ? filter.value.trim() : ''
    const { data } = await getDocumentChunks(id, { offset: offset.value, limit: PAGE_SIZE, q: q || undefined })
    if (request !== chunkRequest) return
    chunks.value = data.chunks || []
    total.value = data.total
    chunksLoaded.value = true
  } catch (err) {
    if (request === chunkRequest) console.error('Failed to fetch chunks:', err)
  } finally {
    if (request === chunkRequest) chunksLoading.value = false
  }
}

const pageCount = computed(() => Math.max(1, Math.ceil(total.value / PAGE_SIZE)))
const page = computed(() => Math.floor(offset.value / PAGE_SIZE) + 1)
const rangeLabel = computed(() =>
  total.value ? `${(offset.value + 1).toLocaleString()}–${Math.min(offset.value + PAGE_SIZE, total.value).toLocaleString()} of ${total.value.toLocaleString()}` : '0 of 0'
)

function goToPage(p: number) {
  const next = Math.min(Math.max(1, p), pageCount.value)
  if (next === page.value) return
  offset.value = (next - 1) * PAGE_SIZE
  loadChunks()
  bodyEl.value?.scrollTo({ top: 0 })
}

watch(filter, () => {
  clearTimeout(filterTimer)
  filterTimer = setTimeout(() => {
    offset.value = 0
    loadChunks()
  }, 300)
})

watch(view, (v, old) => {
  if (v !== 'document' && v !== 'chunks') return
  // The filter applies only to the Chunks view.
  const filterChanged = !!filter.value.trim() && (v === 'chunks' || old === 'chunks')
  if ((!chunksLoaded.value && !chunksLoading.value) || filterChanged) {
    if (filterChanged) offset.value = 0
    loadChunks()
  }
})

// ---- The cited passage ----
const citedChunk = computed(() => chunks.value.find((c) => c.id === props.cited?.chunkId))
const citedText = computed(() => props.cited?.quote ?? (citedChunk.value ? ownText(citedChunk.value.content, citedChunk.value.metadata) : props.cited?.text))
/** The document was processed again, so the cited chunk no longer exists. */
const citedMoved = ref(false)
let scrollToCited = false

function openCited() {
  citedMoved.value = false
  const cited = props.cited
  scrollToCited = !!cited && !cited.summary
  if (!cited || cited.summary) return
  offset.value = Math.floor(cited.chunkIndex / PAGE_SIZE) * PAGE_SIZE
  loadChunks()
}

watch([view, chunks], async () => {
  if (!scrollToCited || view.value !== 'chunks' || !chunks.value.length) return
  scrollToCited = false
  const target = citedChunk.value ?? chunks.value.find((c) => c.chunk_index === props.cited?.chunkIndex)
  citedMoved.value = !citedChunk.value
  await nextTick()
  const el = bodyEl.value?.querySelector<HTMLElement>(`[data-chunk="${target?.id}"]`)
  if (!el || !bodyEl.value) return
  const top = el.getBoundingClientRect().top - bodyEl.value.getBoundingClientRect().top
  bodyEl.value.scrollTo({ top: bodyEl.value.scrollTop + top - 64 })
})

watch(
  [() => props.document?.id, () => props.cited],
  ([id]) => {
    clearTimeout(pollTimer)
    clearTimeout(filterTimer)
    chunkRequest++
    overview.value = null
    overviewError.value = ''
    chunks.value = []
    total.value = 0
    offset.value = 0
    filter.value = ''
    chunksLoaded.value = false
    chunksLoading.value = false
    view.value = openingView(props.document?.file_name ?? '', props.cited)
    confirming.value = null
    if (id) {
      loadOverview(id)
      openCited()
    }
  },
  { immediate: true }
)

interface ChunkMeta {
  page?: number
  section?: string
  questions?: string[]
}

function meta(chunk: Chunk): ChunkMeta {
  try {
    const parsed = JSON.parse(chunk.metadata || '{}')
    const section = parsed.section_path ?? parsed.section
    return {
      page: parsed.page,
      section: typeof section === 'string' ? section : undefined,
      questions: Array.isArray(parsed.questions) ? parsed.questions : undefined,
    }
  } catch {
    return {}
  }
}

const pageText = computed(() => chunks.value.map((c) => c.content).join('\n\n'))
const chunkCount = computed(() => overview.value?.progress.chunks ?? doc.value?.chunk_count ?? 0)

async function copyChunk(c: Chunk) {
  try {
    await navigator.clipboard.writeText(c.content)
    copiedId.value = c.id
    setTimeout(() => (copiedId.value = null), 1400)
  } catch {
    // clipboard unavailable
  }
}

const bodyEl = ref<HTMLElement | null>(null)

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.document) emit('close')
}
document.addEventListener('keydown', onKey)
onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKey)
  clearTimeout(pollTimer)
  clearTimeout(filterTimer)
  clearTimeout(confirmTimer)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="fade">
      <div v-if="document" class="fixed inset-0 z-[55] bg-gray-900/20 backdrop-blur-sm" @click="emit('close')" />
    </Transition>
    <Transition name="drawer">
      <aside
        v-if="document"
        class="fixed inset-y-0 right-0 z-[56] flex w-full flex-col bg-white shadow-elevated sm:w-[560px] border-l border-border"
        :class="view === 'original' ? 'lg:w-[820px]' : 'lg:w-[640px]'"
        role="dialog"
        aria-modal="true"
      >
        <!-- Header -->
        <div class="shrink-0 border-b border-border px-5 pt-4 pb-3">
          <div class="flex items-start gap-3">
            <div class="min-w-0 flex-1">
              <h3 class="truncate text-base font-semibold text-gray-900">{{ document.title }}</h3>
              <div class="mt-1 flex flex-wrap items-center gap-1.5 text-xs text-gray-500">
                <span class="truncate max-w-[16rem]">{{ document.file_name }}</span>
                <span class="text-gray-300">·</span>
                <span>{{ chunkCount.toLocaleString() }} chunk{{ chunkCount === 1 ? '' : 's' }}</span>
              </div>
            </div>
            <button
              type="button"
              @click="emit('close')"
              class="shrink-0 rounded-lg p-1.5 text-gray-400 hover:bg-surface-tertiary hover:text-gray-700"
              aria-label="Close"
            >
              <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
              </svg>
            </button>
          </div>

          <div class="mt-3 flex items-center gap-2">
            <div class="inline-flex rounded-lg bg-surface-tertiary p-0.5">
              <button
                v-for="v in views"
                :key="v.key"
                type="button"
                @click="view = v.key"
                :class="[
                  'rounded-md px-3 py-1 text-xs font-medium transition-all',
                  view === v.key ? 'bg-white text-gray-900 shadow-card' : 'text-gray-500 hover:text-gray-800',
                ]"
              >
                {{ v.label }}
              </button>
            </div>
            <div v-if="view === 'chunks'" class="relative flex-1">
              <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
              </svg>
              <input
                v-model="filter"
                placeholder="Find chunks containing…"
                class="w-full rounded-lg border border-border bg-surface-secondary py-1.5 pl-8 pr-2.5 text-xs outline-none focus:border-primary-400 focus:bg-white"
              />
            </div>
          </div>
        </div>

        <!-- Body -->
        <div ref="bodyEl" class="flex-1 overflow-y-auto scrollbar-thin">
          <!-- Overview and Processing -->
          <template v-if="view === 'overview' || view === 'processing'">
            <div v-if="overviewLoading && !overview" class="flex flex-col items-center justify-center gap-3 py-24">
              <BaseSpinner size="lg" />
              <p class="text-sm text-gray-500">Loading overview…</p>
            </div>
            <p v-else-if="overviewError && !overview" class="py-24 text-center text-sm text-red-600">{{ overviewError }}</p>

            <div v-else-if="overview && view === 'overview'" class="space-y-6 p-5">
              <!-- Actions -->
              <section v-if="canPause || canResume || canStartOver" class="flex flex-wrap items-center gap-2">
                <button
                  v-if="canPause"
                  type="button"
                  :disabled="busy"
                  @click="act('pause')"
                  title="Stop until you resume it; finished work is kept"
                  class="rounded-lg border border-border bg-white px-3 py-1.5 text-xs font-medium text-gray-700 hover:bg-surface-secondary disabled:opacity-50"
                >Pause</button>
                <button
                  v-if="canResume"
                  type="button"
                  :disabled="busy"
                  @click="act('resume')"
                  title="Continues where it stopped; finished work is kept"
                  class="rounded-lg bg-primary-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-primary-700 disabled:opacity-50"
                >{{ doc?.status === 'paused' ? 'Resume' : 'Retry' }}</button>
                <button
                  v-if="canStartOver"
                  type="button"
                  :disabled="busy"
                  @click="act('startOver')"
                  :class="[
                    'ml-auto rounded-lg border px-3 py-1.5 text-xs font-medium disabled:opacity-50',
                    confirming === 'startOver' ? 'border-red-300 bg-red-50 text-red-700 hover:bg-red-100' : 'border-border bg-white text-gray-600 hover:bg-surface-secondary',
                  ]"
                  title="Process it again from scratch: its chunks and what was read from them are discarded"
                >{{ confirming === 'startOver' ? 'Discard everything and start over?' : 'Start over' }}</button>
              </section>

              <section v-if="['awaiting_key', 'paused', 'ready'].includes(doc?.status ?? '') && doc?.error_message" class="rounded-xl border border-amber-200 bg-amber-50 p-4 text-sm text-amber-800">
                {{ doc.error_message }}
              </section>

              <!-- Live progress -->
              <section v-if="activity" class="rounded-xl border border-primary-100 bg-primary-50/50 p-4">
                <div class="flex items-center gap-2 text-sm font-medium text-primary-800">
                  <BaseSpinner size="sm" />
                  <span>{{ activity.label }}</span>
                  <span v-if="activity.total" class="ml-auto font-mono text-xs text-primary-700">
                    {{ (activity.done ?? 0).toLocaleString() }} / {{ activity.total.toLocaleString() }} chunks
                  </span>
                  <span v-else-if="activity.done" class="ml-auto font-mono text-xs text-primary-700">
                    {{ activity.done.toLocaleString() }} chunks so far
                  </span>
                </div>
                <div v-if="activityPercent !== null" class="mt-3 h-1.5 overflow-hidden rounded-full bg-primary-100">
                  <div class="h-full rounded-full bg-primary-500 transition-all duration-500" :style="{ width: `${activityPercent}%` }" />
                </div>
              </section>

              <section v-if="doc?.status === 'failed' && doc.error_message" class="rounded-xl border border-red-100 bg-red-50 p-4 text-sm text-red-700">
                {{ doc.error_message }}
              </section>

              <slot name="overview" />

              <!-- Summary -->
              <section v-if="!inSection">
                <div class="mb-2 flex items-center gap-2">
                  <h4 class="text-xs font-semibold uppercase tracking-wide text-gray-500">Summary</h4>
                  <button
                    v-if="canResummarize"
                    type="button"
                    :disabled="busy"
                    @click="act('resummarize')"
                    title="Write the summary again; chunks, questions and vectors are kept. The document is unavailable in chat until it is done."
                    :class="[
                      'ml-auto inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium disabled:opacity-50',
                      confirming === 'resummarize' ? 'border-primary-300 bg-primary-50 text-primary-700 hover:bg-primary-100' : 'border-border bg-white text-gray-600 hover:bg-surface-secondary',
                    ]"
                  >
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
                    </svg>
                    {{ confirming === 'resummarize' ? 'Summarize again (up to 25 model calls)?' : 'Summarize again' }}
                  </button>
                </div>
                <div v-if="overview.summary" class="rounded-xl border border-border bg-surface-secondary p-4">
                  <MarkdownContent :content="overview.summary" />
                </div>
                <p v-else class="text-sm text-gray-500">
                  {{ inProgress ? 'The summary is written once the document has been embedded.' : 'No summary for this document. It may be short, summaries may be turned off in Settings, or it was processed before summaries existed.' }}
                </p>
                <details v-if="overview.sections.length" class="mt-3">
                  <summary class="cursor-pointer select-none text-xs font-medium text-primary-700 hover:text-primary-800">
                    {{ overview.sections.length }} part summar{{ overview.sections.length === 1 ? 'y' : 'ies' }}
                  </summary>
                  <ol class="mt-3 space-y-3">
                    <li v-for="s in overview.sections" :key="s.seq" class="border-l-2 border-primary-100 pl-3">
                      <p class="text-xs font-medium text-gray-800">
                        {{ s.title || `Part ${s.seq + 1}` }}
                        <span class="font-normal text-gray-400">· chunks {{ s.first_chunk }}–{{ s.last_chunk }}</span>
                      </p>
                      <p class="mt-1 text-xs leading-relaxed text-gray-600">{{ s.summary }}</p>
                    </li>
                  </ol>
                </details>
              </section>

            </div>

            <!-- Processing: a timeline, latest step on top -->
            <div v-else-if="overview" class="space-y-5 p-5">
              <dl class="grid grid-cols-3 gap-2 text-center">
                <div class="rounded-lg bg-surface-secondary px-2 py-2">
                  <dt class="text-[11px] text-gray-500">Waited in queue</dt>
                  <dd class="font-mono text-sm text-gray-900">{{ wait === null ? '—' : formatDuration(wait) }}</dd>
                </div>
                <div class="rounded-lg bg-surface-secondary px-2 py-2">
                  <dt class="text-[11px] text-gray-500">Processing</dt>
                  <dd class="font-mono text-sm text-gray-900">{{ trace.length ? formatDuration(span) : '—' }}</dd>
                </div>
                <div class="rounded-lg bg-surface-secondary px-2 py-2">
                  <dt class="text-[11px] text-gray-500">Model calls</dt>
                  <dd class="font-mono text-sm text-gray-900">{{ modelCalls.toLocaleString() }}</dd>
                </div>
              </dl>

              <p v-if="!trace.length && !activity" class="text-sm text-gray-500">
                {{ inProgress ? 'Waiting for the first step to start.' : 'No processing trace. Documents processed before this feature have none; Start over records one.' }}
              </p>

              <ol v-else class="relative ml-2 border-l-2 border-border">
                <!-- Now -->
                <li v-if="activity" class="relative pb-5 pl-5">
                  <span class="absolute -left-[7px] top-1 flex h-3 w-3">
                    <span class="absolute inline-flex h-full w-full animate-ping rounded-full bg-primary-400 opacity-60" />
                    <span class="relative inline-flex h-3 w-3 rounded-full bg-primary-500 ring-2 ring-white" />
                  </span>
                  <div class="flex items-center gap-2">
                    <span class="text-sm font-medium text-primary-800">{{ activity.label }}</span>
                    <span class="rounded-md bg-primary-50 px-1.5 py-0.5 text-[11px] font-medium text-primary-700">Now</span>
                    <span v-if="activity.total" class="ml-auto font-mono text-xs text-primary-700">
                      {{ (activity.done ?? 0).toLocaleString() }} / {{ activity.total.toLocaleString() }}
                    </span>
                  </div>
                  <div v-if="activityPercent !== null" class="mt-2 h-1.5 overflow-hidden rounded-full bg-primary-100">
                    <div class="h-full rounded-full bg-primary-500 transition-all duration-500" :style="{ width: `${activityPercent}%` }" />
                  </div>
                </li>

                <li
                  v-for="(s, i) in timeline"
                  :key="`${s.stage}-${s.attempt}-${i}`"
                  class="relative pb-5 pl-5"
                >
                  <span :class="['absolute -left-[7px] top-1 h-3 w-3 rounded-full ring-2 ring-white', DOT_STYLES[s.status] ?? DOT_STYLES.skipped]" />
                  <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span class="text-sm font-medium text-gray-900">{{ stepLabel(s) }}</span>
                    <span v-if="s.attempt > 1" class="text-[11px] text-gray-400">attempt {{ s.attempt }}</span>
                    <span :class="['rounded-md px-1.5 py-0.5 text-[11px] font-medium', STATUS_STYLES[s.status] ?? STATUS_STYLES.skipped]">
                      {{ STATUS_LABELS[s.status] ?? s.status }}
                    </span>
                    <span class="ml-auto font-mono text-xs text-gray-700">{{ formatDuration(s.duration_ms) }}</span>
                  </div>
                  <p class="mt-0.5 text-[11px] text-gray-400">
                    {{ startedAt(s.started_at) }}<template v-if="s.model_calls"> · {{ s.model_calls.toLocaleString() }} model call{{ s.model_calls === 1 ? '' : 's' }}</template>
                  </p>
                  <div v-if="stepFacts(s).length" class="mt-2 flex flex-wrap gap-1">
                    <span v-for="f in stepFacts(s)" :key="f" class="rounded-md bg-surface-tertiary px-1.5 py-0.5 text-[11px] text-gray-600">{{ f }}</span>
                  </div>
                  <p v-if="s.error" class="mt-2 break-words text-xs text-red-600">{{ s.error }}</p>
                </li>

                <!-- Start -->
                <li v-if="doc" class="relative pl-5">
                  <span class="absolute -left-[7px] top-1 h-3 w-3 rounded-full bg-gray-300 ring-2 ring-white" />
                  <span class="text-sm font-medium text-gray-700">Uploaded</span>
                  <p class="mt-0.5 text-[11px] text-gray-400">{{ startedAt(doc.created_at) }}</p>
                </li>
              </ol>
            </div>
          </template>

          <!-- Original: opens once the cited text, if any, is known -->
          <PdfViewer
            v-else-if="view === 'original' && !(cited && chunksLoading)"
            :key="document.id"
            :document-id="document.id"
            :page="cited?.page"
            :passage="cited && !cited.summary ? citedText : undefined"
          />

          <!-- Reader and Chunks -->
          <template v-else>
            <div v-if="chunksLoading && !chunks.length" class="flex flex-col items-center justify-center gap-3 py-24">
              <BaseSpinner size="lg" />
              <p class="text-sm text-gray-500">Loading content…</p>
            </div>

            <div v-else-if="!total && !(view === 'chunks' && filter.trim())" class="py-24 text-center text-sm text-gray-500">
              {{ inProgress ? 'The content appears here once the document has been parsed.' : 'No content was extracted from this document.' }}
            </div>

            <div v-else-if="view === 'document'" :class="['px-6 py-6 sm:px-8', chunksLoading && 'opacity-60']">
              <MarkdownContent :content="pageText" />
            </div>

            <div v-else :class="['space-y-3 p-4', chunksLoading && 'opacity-60']">
              <p v-if="citedMoved" class="rounded-xl border border-amber-200 bg-amber-50 p-3 text-xs text-amber-800">
                This document was processed again after this was written, so the cited passage may have moved.
              </p>
              <p v-if="!total" class="py-12 text-center text-sm text-gray-500">No chunks contain “{{ filter }}”.</p>
              <article
                v-for="(chunk, i) in chunks"
                :key="chunk.id"
                :data-chunk="chunk.id"
                :style="{ animationDelay: `${Math.min(i, 10) * 30}ms` }"
                :class="[
                  'animate-source-in group rounded-xl border p-4',
                  chunk.id === cited?.chunkId ? 'border-amber-300 bg-amber-50' : 'border-border bg-white hover:border-primary-200',
                ]"
              >
                <header class="mb-2 flex items-center gap-2">
                  <span class="rounded-md bg-primary-50 px-1.5 py-0.5 font-mono text-[11px] font-semibold text-primary-700">#{{ chunk.chunk_index }}</span>
                  <span v-if="meta(chunk).page" class="rounded-md bg-surface-tertiary px-1.5 py-0.5 text-[11px] text-gray-600">Page {{ meta(chunk).page }}</span>
                  <span v-if="meta(chunk).section" class="truncate text-xs text-gray-500">{{ meta(chunk).section }}</span>
                  <span class="ml-auto shrink-0 text-[11px] text-gray-400">{{ chunk.token_count }} tokens</span>
                  <button
                    type="button"
                    @click="copyChunk(chunk)"
                    class="shrink-0 rounded-md p-1 text-gray-400 opacity-0 hover:bg-surface-tertiary hover:text-gray-700 group-hover:opacity-100"
                    :title="copiedId === chunk.id ? 'Copied' : 'Copy chunk'"
                  >
                    <svg v-if="copiedId !== chunk.id" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <rect x="9" y="9" width="11" height="11" rx="2" stroke-width="2" />
                      <path stroke-width="2" d="M5 15V5a2 2 0 012-2h10" />
                    </svg>
                    <svg v-else class="w-3.5 h-3.5 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" />
                    </svg>
                  </button>
                </header>
                <p class="whitespace-pre-wrap text-sm leading-relaxed text-gray-700">{{ chunk.content }}</p>
                <details v-if="meta(chunk).questions?.length" class="mt-3 group/q">
                  <summary class="cursor-pointer select-none text-xs font-medium text-primary-700 hover:text-primary-800">
                    {{ meta(chunk).questions!.length }} generated questions
                  </summary>
                  <ul class="mt-2 space-y-1 border-l-2 border-primary-100 pl-3">
                    <li v-for="q in meta(chunk).questions" :key="q" class="text-xs text-gray-600">{{ q }}</li>
                  </ul>
                </details>
              </article>
            </div>
          </template>
        </div>

        <!-- Pager -->
        <div
          v-if="(view === 'document' || view === 'chunks') && total > PAGE_SIZE"
          class="flex shrink-0 items-center gap-2 border-t border-border px-4 py-2.5 text-xs text-gray-600"
        >
          <span>{{ view === 'document' ? 'Chunks' : filter.trim() ? 'Matches' : 'Chunks' }} {{ rangeLabel }}</span>
          <div class="ml-auto flex items-center gap-1">
            <button
              type="button"
              :disabled="page <= 1 || chunksLoading"
              @click="goToPage(page - 1)"
              class="rounded-md border border-border px-2.5 py-1 hover:bg-surface-tertiary disabled:cursor-not-allowed disabled:opacity-40"
            >
              Previous
            </button>
            <span class="px-2 font-mono">{{ page }} / {{ pageCount }}</span>
            <button
              type="button"
              :disabled="page >= pageCount || chunksLoading"
              @click="goToPage(page + 1)"
              class="rounded-md border border-border px-2.5 py-1 hover:bg-surface-tertiary disabled:cursor-not-allowed disabled:opacity-40"
            >
              Next
            </button>
          </div>
        </div>
      </aside>
    </Transition>
  </Teleport>
</template>
