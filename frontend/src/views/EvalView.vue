<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { createEvalJob, deleteEvalJob, listEvalJobs, listFeedback, listGolden } from '../api/eval'
import { errorMessage, useToastStore } from '../stores/toast'
import type { AnswerFeedback, EvalDataset, EvalJob, GoldenQuestion } from '../api/eval'
import { useDocumentStore } from '../stores/documents'
import { relativeTime } from '../components/relativeTime'
import KBSelector from '../components/KBSelector.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'
import BaseToggle from '../components/ui/BaseToggle.vue'
import AnswerDetail from '../components/eval/AnswerDetail.vue'
import ChatScores from '../components/eval/ChatScores.vue'
import FeedbackReview from '../components/eval/FeedbackReview.vue'
import TypeScores from '../components/eval/TypeScores.vue'
import { goldenDataset, MY_GOLDEN_SET } from '../components/eval/golden'
import {
  answerOutcome,
  formatDelta,
  formatMetric,
  matchesFilter,
  metricFraction,
  metricsOf,
  questionFilters,
  queryOutcome,
  typeLabel,
  type AnswerOutcome,
  type QueryOutcome,
  type QuestionFilter,
} from '../components/eval/evalReport'

const docStore = useDocumentStore()
const toast = useToastStore()

const jobs = ref<EvalJob[]>([])
const loaded = ref(false)
const selectedJobId = ref<string | null>(null)
const composing = ref(false) // the "New evaluation" form is open
const reviewing = ref(false) // the answers rated down are open
const sidebarOpen = ref(false)

const feedback = ref<AnswerFeedback[]>([])
const golden = ref<GoldenQuestion[]>([])

// New-evaluation form
const selectedKBs = ref<string[]>([])
const dataset = ref<EvalDataset | null>(null)
const datasetName = ref('')
const gradeAnswers = ref(false)
const dragOver = ref(false)
const submitting = ref(false)
const formError = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

// Results view
const filter = ref<QuestionFilter>('all')
const queryFilter = ref('')
const expanded = ref<Set<number>>(new Set())

const isActive = (j: EvalJob) => j.status === 'pending' || j.status === 'processing'
const selectedJob = computed(() => jobs.value.find((j) => j.id === selectedJobId.value) || null)
const report = computed(() => (selectedJob.value?.status === 'completed' ? selectedJob.value.report || null : null))
// The most common reason questions were skipped, e.g. "embedding failed: …".
const skipReason = computed(() => {
  const counts = new Map<string, number>()
  for (const r of report.value?.results ?? []) if (r.error) counts.set(r.error, (counts.get(r.error) ?? 0) + 1)
  let best = ''
  let most = 0
  for (const [err, n] of counts) if (n > most) [best, most] = [err, n]
  return best
})
const showForm = computed(() => !reviewing.value && (composing.value || (loaded.value && jobs.value.length === 0)))

const kbNames = computed(() => new Map(docStore.knowledgeBases.map((kb) => [kb.id, kb.name])))
// The knowledge bases a run searched. Runs save their names when created;
// older runs fall back to the ids and today's names.
function jobKBs(job: EvalJob): { id: string; name: string; gone: boolean }[] {
  // Until the knowledge bases load, nothing counts as deleted.
  const known = docStore.knowledgeBases.length > 0
  const saved = job.knowledge_bases || []
  if (saved.length > 0) {
    return saved.map((kb) => {
      const now = kbNames.value.get(kb.id)
      return { id: kb.id, name: now || kb.name || 'Unnamed knowledge base', gone: known && !now }
    })
  }
  const ids = job.kb_ids ? job.kb_ids.split(',').filter(Boolean) : []
  return ids.map((id) => {
    const now = kbNames.value.get(id)
    return { id, name: now || (known ? 'Deleted knowledge base' : '…'), gone: known && !now }
  })
}

function jobKBLabel(job: EvalJob): string {
  const names = jobKBs(job).map((kb) => kb.name)
  if (names.length === 0) return 'All your knowledge bases'
  return names.length <= 2 ? names.join(', ') : `${names[0]} + ${names.length - 1} more`
}

function jobDatasetLabel(job: EvalJob): string {
  return job.dataset_name || 'Golden set not recorded'
}

function jobQuestionCount(job: EvalJob): number | null {
  return job.query_count || job.report?.total_queries || null
}

function headline(job: EvalJob): string {
  const r = job.report
  if (job.status !== 'completed' || !r) return ''
  return `MRR ${(r.reranked || r.retrieval).mrr.toFixed(3)}`
}

// ---- Jobs and polling ----------------------------------------------------

let pollTimer: number | null = null

async function fetchJobs() {
  const { data } = await listEvalJobs()
  jobs.value = data.jobs || []
  loaded.value = true
  if (!selectedJobId.value && jobs.value.length > 0 && !composing.value) {
    selectedJobId.value = jobs.value[0].id
  }
}

function startPolling() {
  if (pollTimer !== null) return
  pollTimer = window.setInterval(async () => {
    try {
      await fetchJobs()
    } catch {
      /* keep polling; the next tick retries */
    }
    if (!jobs.value.some(isActive)) stopPolling()
  }, 5000)
}

function stopPolling() {
  if (pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

onMounted(async () => {
  await Promise.all([docStore.fetchKnowledgeBases(), fetchJobs().catch(() => (loaded.value = true)), fetchFeedback()])
  if (jobs.value.some(isActive)) startPolling()
})
onBeforeUnmount(stopPolling)

async function fetchFeedback() {
  try {
    const [toReview, mine] = await Promise.all([listFeedback(), listGolden()])
    feedback.value = toReview.data.feedback
    golden.value = mine.data.queries
  } catch (err) {
    toast.error('Could not load your ratings', errorMessage(err))
  }
}

// Delete asks twice: the first click arms the button for 3 seconds.
const confirmDeleteId = ref<string | null>(null)
const deletingId = ref<string | null>(null)

async function askDeleteJob(job: EvalJob) {
  if (confirmDeleteId.value !== job.id) {
    confirmDeleteId.value = job.id
    setTimeout(() => {
      if (confirmDeleteId.value === job.id) confirmDeleteId.value = null
    }, 3000)
    return
  }
  confirmDeleteId.value = null
  deletingId.value = job.id
  try {
    await deleteEvalJob(job.id)
    jobs.value = jobs.value.filter((j) => j.id !== job.id)
    if (selectedJobId.value === job.id) selectedJobId.value = jobs.value[0]?.id ?? null
  } catch (err) {
    toast.error('Could not delete evaluation', errorMessage(err))
  } finally {
    deletingId.value = null
  }
}

function selectJob(id: string) {
  selectedJobId.value = id
  composing.value = false
  reviewing.value = false
  sidebarOpen.value = false
}

function newEvaluation(kbIds: string[] = []) {
  composing.value = true
  reviewing.value = false
  selectedKBs.value = kbIds
  gradeAnswers.value = false
  formError.value = ''
  sidebarOpen.value = false
}

function review() {
  reviewing.value = true
  composing.value = false
  sidebarOpen.value = false
}

function useGolden() {
  dataset.value = goldenDataset(golden.value)
  datasetName.value = MY_GOLDEN_SET
  formError.value = ''
}

function runAgain(job: EvalJob) {
  newEvaluation(job.kb_ids ? job.kb_ids.split(',').filter(Boolean) : [])
}

watch(selectedJobId, () => {
  filter.value = 'all'
  queryFilter.value = ''
  expanded.value = new Set()
})

// ---- New evaluation form -----------------------------------------------

function readDataset(file: File) {
  const reader = new FileReader()
  reader.onload = () => {
    try {
      const parsed = JSON.parse(String(reader.result)) as EvalDataset
      if (!Array.isArray(parsed?.queries) || parsed.queries.length === 0) {
        throw new Error('no queries')
      }
      dataset.value = parsed
      datasetName.value = file.name
      formError.value = ''
    } catch {
      dataset.value = null
      datasetName.value = ''
      formError.value = `${file.name} is not a valid dataset: it needs a "queries" list.`
    }
  }
  reader.readAsText(file)
}

function onFilePicked(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) readDataset(file)
  input.value = ''
}

function onDrop(e: DragEvent) {
  dragOver.value = false
  const file = e.dataTransfer?.files?.[0]
  if (file) readDataset(file)
}

function clearDataset() {
  dataset.value = null
  datasetName.value = ''
}

// Grading asks the user's own model, so the form says how often.
const gradingCost = computed(() => {
  const n = dataset.value?.queries.length
  const calls = n ? `about ${(n * 3).toLocaleString()} calls for these ${n.toLocaleString()} questions` : 'about 3 calls per question'
  return `Asks the chat every question and compares its answers with yours. Uses your chat model: ${calls}.`
})

async function submit() {
  if (submitting.value) return
  submitting.value = true
  formError.value = ''
  try {
    const { data } = await createEvalJob(
      selectedKBs.value,
      dataset.value ?? undefined,
      dataset.value ? datasetName.value : undefined,
      gradeAnswers.value,
    )
    jobs.value = [data, ...jobs.value.filter((j) => j.id !== data.id)]
    selectedJobId.value = data.id
    composing.value = false
    startPolling()
  } catch (err: any) {
    formError.value = err.response?.data?.error || 'Could not start the evaluation'
  } finally {
    submitting.value = false
  }
}

// ---- Results -------------------------------------------------------------

const filterTabs = computed(() => (report.value ? questionFilters(report.value) : []))

const visibleResults = computed(() => {
  const r = report.value
  if (!r) return []
  const needle = queryFilter.value.trim().toLowerCase()
  return r.results
    .map((res, index) => ({ res, index, outcome: queryOutcome(res, !!r.reranked), answer: answerOutcome(res) }))
    .filter((x) => matchesFilter(x.res, filter.value, !!r.reranked))
    .filter((x) => !needle || x.res.query.toLowerCase().includes(needle))
})

function toggle(i: number) {
  const next = new Set(expanded.value)
  if (next.has(i)) next.delete(i)
  else next.add(i)
  expanded.value = next
}

function rankText(rank: number | undefined) {
  return rank && rank > 0 ? `#${rank}` : '—'
}

const outcomeStyle: Record<QueryOutcome, { label: string; cls: string }> = {
  better: { label: 'Improved', cls: 'bg-primary-100 text-primary-800' },
  worse: { label: 'Dropped', cls: 'bg-red-100 text-red-700' },
  same: { label: 'Same', cls: 'bg-surface-tertiary text-gray-600' },
  miss: { label: 'Missed', cls: 'bg-amber-100 text-amber-800' },
  unscored: { label: 'No evidence', cls: 'bg-surface-tertiary text-gray-500' },
  skipped: { label: 'Skipped', cls: 'bg-surface-tertiary text-gray-500' },
}

const answerStyle: Record<AnswerOutcome, { label: string; cls: string }> = {
  correct: { label: 'Correct', cls: 'bg-primary-100 text-primary-800' },
  missing: { label: 'Not found', cls: 'bg-amber-100 text-amber-800' },
  incorrect: { label: 'Wrong', cls: 'bg-red-100 text-red-700' },
  ungraded: { label: 'Not graded', cls: 'bg-surface-tertiary text-gray-500' },
}

function downloadReport(job: EvalJob) {
  if (!job.report) return
  const blob = new Blob([JSON.stringify(job.report, null, 2)], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `eval-${new Date(job.created_at).toISOString().slice(0, 16).replace(/[:T]/g, '-')}.json`
  a.click()
  URL.revokeObjectURL(url)
}

function elapsed(job: EvalJob) {
  const secs = Math.max(0, Math.round((Date.now() - new Date(job.created_at).getTime()) / 1000))
  return secs < 60 ? `${secs}s` : `${Math.floor(secs / 60)}m ${secs % 60}s`
}
</script>

<template>
  <div class="flex h-[calc(100dvh-3.5rem)] bg-white">
    <!-- Mobile backdrop -->
    <Transition name="fade">
      <div v-if="sidebarOpen" @click="sidebarOpen = false" class="lg:hidden fixed inset-0 bg-black/20 backdrop-blur-sm z-40" />
    </Transition>

    <!-- Runs sidebar -->
    <aside
      :class="[
        'w-72 bg-white border-r border-border flex flex-col shrink-0',
        'fixed inset-y-0 left-0 z-50 pt-14 lg:pt-0 lg:static lg:z-auto',
        'transition-transform duration-300 ease-out',
        sidebarOpen ? 'translate-x-0' : '-translate-x-full lg:translate-x-0',
      ]"
    >
      <div class="p-3 space-y-2.5">
        <div class="flex items-center justify-between px-1">
          <h2 class="text-sm font-semibold text-gray-900">Evaluations</h2>
          <span class="text-[11px] text-gray-400">{{ jobs.length }}</span>
        </div>
        <button
          type="button"
          @click="newEvaluation()"
          class="w-full flex items-center justify-center gap-2 rounded-xl bg-primary-600 px-4 py-2 text-sm font-medium text-white shadow-card hover:bg-primary-700"
        >
          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
          </svg>
          New evaluation
        </button>
        <button
          type="button"
          @click="review"
          :class="[
            'w-full flex items-center gap-2 rounded-xl px-3 py-2 text-left text-sm transition-colors',
            reviewing ? 'bg-primary-50 text-primary-800' : 'text-gray-700 hover:bg-surface-secondary',
          ]"
        >
          <span class="flex-1 truncate">Answers to review</span>
          <span v-if="feedback.length" class="rounded-full bg-red-50 px-2 py-0.5 text-[11px] font-medium text-red-700">{{ feedback.length }}</span>
        </button>
      </div>

      <nav class="flex-1 overflow-y-auto scrollbar-thin px-2 pb-3">
        <TransitionGroup name="list-stagger" tag="div" class="space-y-0.5">
          <div
            v-for="job in jobs"
            :key="job.id"
            role="button"
            tabindex="0"
            @click="selectJob(job.id)"
            @keydown.enter="selectJob(job.id)"
            :class="[
              'group flex items-center gap-3 rounded-xl px-2.5 py-2 cursor-pointer transition-colors',
              !showForm && !reviewing && selectedJobId === job.id ? 'bg-primary-50' : 'hover:bg-surface-secondary',
            ]"
          >
            <span
              :class="[
                'w-8 h-8 shrink-0 rounded-lg flex items-center justify-center',
                job.status === 'completed' ? 'bg-primary-100 text-primary-700'
                  : job.status === 'failed' ? 'bg-red-50 text-red-600'
                    : 'bg-amber-50 text-amber-600',
              ]"
            >
              <svg v-if="job.status === 'completed'" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 13h4l3 7 4-16 3 9h4" />
              </svg>
              <svg v-else-if="job.status === 'failed'" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M12 8v4m0 4h.01" />
              </svg>
              <BaseSpinner v-else size="sm" />
            </span>
            <span class="min-w-0 flex-1">
              <span class="flex items-center justify-between gap-2">
                <span class="truncate text-sm font-medium text-gray-800">{{ jobKBLabel(job) }}</span>
                <span class="shrink-0 text-[11px] text-gray-400">{{ relativeTime(job.created_at) }}</span>
              </span>
              <span class="block truncate text-[11px] text-gray-500" :title="jobDatasetLabel(job)">
                {{ jobDatasetLabel(job) }}<template v-if="jobQuestionCount(job)"> · {{ jobQuestionCount(job) }} q</template>
              </span>
              <span class="block truncate text-[11px] text-gray-400">
                <template v-if="job.status === 'completed'">{{ headline(job) }}</template>
                <template v-else-if="job.status === 'failed'"><span class="text-red-500">Failed</span></template>
                <template v-else>Running…</template>
              </span>
            </span>
            <button
              v-if="!isActive(job)"
              type="button"
              :disabled="deletingId === job.id"
              @click.stop="askDeleteJob(job)"
              @keydown.enter.stop
              :class="[
                'shrink-0 rounded transition-colors',
                confirmDeleteId === job.id
                  ? 'px-1.5 py-0.5 text-[11px] font-medium bg-red-600 text-white'
                  : 'hidden group-hover:block p-1 text-gray-400 hover:text-red-600 hover:bg-white',
              ]"
              :title="confirmDeleteId === job.id ? 'Click again to delete' : 'Delete evaluation'"
              :aria-label="confirmDeleteId === job.id ? 'Confirm delete evaluation' : 'Delete evaluation'"
            >
              <template v-if="confirmDeleteId === job.id">Delete?</template>
              <svg v-else class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
              </svg>
            </button>
          </div>
        </TransitionGroup>

        <div v-if="loaded && jobs.length === 0" class="px-4 py-10 text-center">
          <p class="text-sm text-gray-500">No evaluations yet</p>
          <p class="mt-1 text-xs text-gray-400">Run one to measure how well search finds the right passages.</p>
        </div>
      </nav>
    </aside>

    <!-- Main -->
    <div class="flex-1 min-w-0 overflow-y-auto scrollbar-thin bg-gradient-to-b from-surface-secondary/60 to-white">
      <!-- Mobile bar -->
      <div class="lg:hidden sticky top-0 z-10 flex items-center gap-2 border-b border-border bg-white/90 px-3 py-2 backdrop-blur">
        <button
          type="button"
          @click="sidebarOpen = true"
          class="flex items-center gap-2 rounded-lg px-2 py-1.5 text-sm font-medium text-gray-700 hover:bg-surface-tertiary"
        >
          <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h10M4 18h16" />
          </svg>
          Evaluations
        </button>
      </div>

      <div v-if="!loaded" class="flex justify-center py-24"><BaseSpinner size="lg" /></div>

      <FeedbackReview
        v-else-if="reviewing"
        v-model:feedback="feedback"
        v-model:golden="golden"
        :kb-names="kbNames"
        @run="newEvaluation(); useGolden()"
      />

      <!-- New evaluation -->
      <div v-else-if="showForm" key="form" class="mx-auto max-w-3xl px-4 sm:px-8 py-8 space-y-6 animate-msg-in">
        <header>
          <h1 class="text-2xl font-semibold tracking-tight text-gray-900">New evaluation</h1>
          <p class="mt-1 text-sm text-gray-500">
            Measure how well search finds what each question needs and, if you like, how good the chat's answers are. It runs in the background.
          </p>
        </header>

        <section class="rounded-2xl border border-border bg-white p-5 shadow-card space-y-5">
          <div>
            <p class="text-sm font-medium text-gray-900">Knowledge bases</p>
            <p class="mb-2 text-xs text-gray-500">Leave empty to search all of yours.</p>
            <KBSelector v-model="selectedKBs" :knowledge-bases="docStore.knowledgeBases" />
          </div>

          <div>
            <p class="text-sm font-medium text-gray-900">Golden dataset</p>
            <p class="mb-2 text-xs text-gray-500">
              Questions with the text that answers them. Optional: without one, the server's built-in dataset is used.
            </p>
            <div
              v-if="dataset"
              class="flex items-center gap-3 rounded-xl border border-primary-200 bg-primary-50/60 px-4 py-3"
            >
              <span class="w-8 h-8 shrink-0 rounded-lg bg-primary-100 text-primary-700 flex items-center justify-center">
                <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12h6m-6 4h6M7 4h7l5 5v11a1 1 0 01-1 1H7a1 1 0 01-1-1V5a1 1 0 011-1z" />
                </svg>
              </span>
              <div class="min-w-0 flex-1">
                <p class="truncate text-sm font-medium text-gray-900">{{ datasetName }}</p>
                <p class="text-xs text-gray-500">{{ dataset.queries.length }} question{{ dataset.queries.length === 1 ? '' : 's' }}</p>
              </div>
              <button type="button" @click="clearDataset" class="text-xs font-medium text-gray-500 hover:text-red-600">Remove</button>
            </div>
            <button
              v-else
              type="button"
              @click="fileInput?.click()"
              @dragover.prevent="dragOver = true"
              @dragleave="dragOver = false"
              @drop.prevent="onDrop"
              :class="[
                'w-full flex flex-col items-center gap-1.5 rounded-xl border-2 border-dashed px-4 py-6 text-sm transition-colors',
                dragOver ? 'border-primary-400 bg-primary-50 text-primary-700' : 'border-border text-gray-500 hover:border-primary-300 hover:text-primary-700',
              ]"
            >
              <svg class="w-6 h-6" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M7 16a4 4 0 01-.88-7.903A5 5 0 1115.9 6L16 6a5 5 0 011 9.9M15 13l-3-3m0 0l-3 3m3-3v12" />
              </svg>
              <span><span class="font-medium">Drop golden.json</span> or click to choose</span>
            </button>
            <input ref="fileInput" type="file" accept=".json,application/json" class="hidden" @change="onFilePicked" />
            <button
              v-if="!dataset && golden.length"
              type="button"
              @click="useGolden"
              class="mt-2 text-xs font-medium text-primary-700 hover:text-primary-900"
            >
              Use my golden set ({{ golden.length }} question{{ golden.length === 1 ? '' : 's' }})
            </button>

            <details class="mt-3 group">
              <summary class="cursor-pointer select-none text-xs font-medium text-gray-500 hover:text-gray-800">Dataset format</summary>
              <pre class="mt-2 overflow-x-auto rounded-lg bg-gray-900 p-3 text-[11px] leading-relaxed text-gray-100">{
  "default_kb_ids": [],
  "queries": [
    { "query": "What year was the refund policy last updated?",
      "evidence": ["2024"],
      "expected_answer": "2024" },
    { "query": "Which team owns billing, and who leads it?",
      "facts": ["Team Heron", ["Ana Ruiz", "A. Ruiz"]],
      "question_type": "two_part" },
    { "query": "What is the CEO's phone number?",
      "unanswerable": true }
  ]
}</pre>
              <ul class="mt-2 list-disc space-y-1 pl-4 text-xs text-gray-500">
                <li><code>evidence</code>: wordings of one fact; finding any of them counts.</li>
                <li><code>facts</code>: use instead when the answer needs several facts; all must be found.</li>
                <li><code>expected_answer</code>: what the chat's answer is graded against. Without it, the evidence is used.</li>
                <li><code>unanswerable</code>: the documents do not have the answer, and the chat should say so.</li>
                <li><code>question_type</code>: any label, to compare the results by type.</li>
              </ul>
            </details>
          </div>

          <BaseToggle v-model="gradeAnswers" label="Also grade the chat's answers" :description="gradingCost" />

          <p v-if="formError" class="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{{ formError }}</p>

          <div class="flex items-center justify-end gap-2 border-t border-border pt-4">
            <BaseButton v-if="jobs.length" variant="ghost" @click="composing = false">Cancel</BaseButton>
            <BaseButton :loading="submitting" @click="submit">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 3l14 9-14 9V3z" />
              </svg>
              Run evaluation
            </BaseButton>
          </div>
        </section>
      </div>

      <!-- A run -->
      <div v-else-if="selectedJob" :key="selectedJob.id" class="mx-auto max-w-5xl px-4 sm:px-8 py-8 space-y-6 animate-msg-in">
        <header class="flex flex-col gap-4 sm:flex-row sm:items-start">
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <h1 class="truncate text-2xl font-semibold tracking-tight text-gray-900">{{ jobKBLabel(selectedJob) }}</h1>
              <span
                :class="[
                  'shrink-0 rounded-full px-2 py-0.5 text-xs font-medium',
                  selectedJob.status === 'completed' ? 'bg-primary-100 text-primary-800'
                    : selectedJob.status === 'failed' ? 'bg-red-100 text-red-700'
                      : 'bg-amber-100 text-amber-800',
                ]"
              >
                {{ selectedJob.status === 'completed' ? 'Completed' : selectedJob.status === 'failed' ? 'Failed' : 'Running' }}
              </span>
            </div>
            <p class="mt-1 text-sm text-gray-500">
              {{ new Date(selectedJob.created_at).toLocaleString() }}
              <template v-if="jobQuestionCount(selectedJob)"> · {{ jobQuestionCount(selectedJob) }} questions</template>
            </p>
            <dl class="mt-3 grid gap-2 text-sm sm:grid-cols-[8rem_1fr]">
              <dt class="text-gray-500">Golden set</dt>
              <dd class="min-w-0">
                <span
                  :class="['inline-flex max-w-full items-center gap-1.5 rounded-lg px-2 py-0.5 font-mono text-[0.8rem]',
                    selectedJob.dataset_name ? 'bg-surface-secondary text-gray-800' : 'text-gray-400']"
                  :title="jobDatasetLabel(selectedJob)"
                >
                  <svg class="w-3.5 h-3.5 shrink-0 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
                  </svg>
                  <span class="truncate">{{ jobDatasetLabel(selectedJob) }}</span>
                </span>
              </dd>
              <dt class="text-gray-500">Knowledge bases</dt>
              <dd class="flex flex-wrap gap-1.5">
                <span v-if="jobKBs(selectedJob).length === 0" class="text-gray-400">All your knowledge bases</span>
                <span
                  v-for="kb in jobKBs(selectedJob)"
                  :key="kb.id"
                  :class="['inline-flex items-center rounded-lg px-2 py-0.5 text-[0.8rem]',
                    kb.gone ? 'bg-gray-100 text-gray-400 line-through' : 'bg-primary-50 text-primary-800']"
                  :title="kb.gone ? 'This knowledge base was deleted' : kb.id"
                >{{ kb.name }}</span>
              </dd>
            </dl>
          </div>
          <div class="flex shrink-0 items-center gap-2">
            <BaseButton v-if="report" variant="secondary" @click="downloadReport(selectedJob)">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16v2a2 2 0 002 2h12a2 2 0 002-2v-2M7 10l5 5 5-5M12 15V3" />
              </svg>
              Download
            </BaseButton>
            <BaseButton v-if="!isActive(selectedJob)" @click="runAgain(selectedJob)">Run again</BaseButton>
          </div>
        </header>

        <!-- Running -->
        <div v-if="isActive(selectedJob)" class="flex flex-col items-center gap-4 rounded-2xl border border-border bg-white px-6 py-16 text-center shadow-card">
          <div class="relative">
            <span class="absolute inset-0 rounded-full bg-primary-200 animate-ping opacity-40" />
            <span class="relative flex w-14 h-14 items-center justify-center rounded-full bg-primary-50 text-primary-700">
              <BaseSpinner />
            </span>
          </div>
          <div>
            <p class="text-sm font-medium text-gray-900">Running the questions…</p>
            <p class="mt-1 text-xs text-gray-500">Started {{ elapsed(selectedJob) }} ago · this page updates on its own</p>
          </div>
        </div>

        <!-- Failed -->
        <div v-else-if="selectedJob.status === 'failed'" class="rounded-2xl border border-red-200 bg-red-50 px-5 py-4">
          <p class="text-sm font-medium text-red-800">The evaluation failed</p>
          <p class="mt-1 text-sm text-red-700">{{ selectedJob.error || 'No error message was recorded.' }}</p>
        </div>

        <!-- Results -->
        <template v-else-if="report">
          <section>
            <div class="mb-3 flex items-baseline justify-between gap-3">
              <h2 class="text-sm font-semibold text-gray-900">Search</h2>
              <p class="text-xs text-gray-500">
                {{ report.retrieval.evaluated }} evaluated<template v-if="report.unscored"> · {{ report.unscored }} without evidence</template><template v-if="report.skipped"> · {{ report.skipped }} skipped</template>
              </p>
            </div>
            <div v-if="report.skipped && skipReason" class="mb-3 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
              {{ report.skipped }} question{{ report.skipped === 1 ? ' was' : 's were' }} skipped and left out of the metrics. Most common reason: {{ skipReason }}
            </div>
            <div class="grid grid-cols-2 gap-3 md:grid-cols-4">
              <div
                v-for="(def, i) in metricsOf(report)"
                :key="def.key"
                :style="{ animationDelay: `${i * 50}ms` }"
                :title="def.help"
                class="animate-source-in rounded-xl border border-border bg-white p-4"
              >
                <div class="flex items-center justify-between gap-2">
                  <p class="text-xs font-medium text-gray-500">{{ def.label }}</p>
                  <span
                    v-if="report.reranked && formatDelta(report.retrieval, report.reranked, def)"
                    :class="[
                      'rounded-full px-1.5 py-px text-[10px] font-semibold tabular-nums',
                      (report.reranked[def.key] ?? 0) > (report.retrieval[def.key] ?? 0) ? 'bg-primary-100 text-primary-800' : 'bg-red-100 text-red-700',
                    ]"
                  >
                    {{ formatDelta(report.retrieval, report.reranked, def) }}
                  </span>
                </div>
                <p class="mt-1 text-2xl font-semibold tabular-nums text-gray-900">
                  {{ formatMetric(report.reranked || report.retrieval, def) }}
                </p>
                <div class="mt-3 space-y-1.5">
                  <div class="flex items-center gap-2">
                    <span class="w-14 shrink-0 text-[10px] text-gray-400">Search</span>
                    <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-tertiary">
                      <div class="h-full rounded-full bg-gray-400 transition-all duration-700" :style="{ width: `${metricFraction(report.retrieval, def) * 100}%` }" />
                    </div>
                    <span class="w-12 shrink-0 text-right text-[10px] tabular-nums text-gray-500">{{ formatMetric(report.retrieval, def) }}</span>
                  </div>
                  <div v-if="report.reranked" class="flex items-center gap-2">
                    <span class="w-14 shrink-0 text-[10px] text-gray-400">Reranked</span>
                    <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-tertiary">
                      <div class="h-full rounded-full bg-primary-500 transition-all duration-700" :style="{ width: `${metricFraction(report.reranked, def) * 100}%` }" />
                    </div>
                    <span class="w-12 shrink-0 text-right text-[10px] tabular-nums text-gray-500">{{ formatMetric(report.reranked, def) }}</span>
                  </div>
                </div>
              </div>
            </div>
            <p class="mt-2 text-[11px] text-gray-400">
              Large numbers show the final result{{ report.reranked ? ' after reranking' : '' }}. Hover a card for what it measures.
            </p>
          </section>

          <ChatScores :context="report.context" :answers="report.answers" />

          <TypeScores v-if="report.by_type?.length" :types="report.by_type" :has-context="!!report.context" />

          <section>
            <div class="mb-3 flex flex-col gap-2 sm:flex-row sm:items-center">
              <div class="inline-flex flex-wrap rounded-lg bg-surface-tertiary p-0.5 self-start">
                <button
                  v-for="tab in filterTabs"
                  :key="tab.key"
                  type="button"
                  @click="filter = tab.key"
                  :class="[
                    'rounded-md px-2.5 py-1 text-xs font-medium transition-colors',
                    filter === tab.key ? 'bg-white text-gray-900 shadow-card' : 'text-gray-500 hover:text-gray-800',
                  ]"
                >
                  {{ tab.label }} <span class="tabular-nums text-gray-400">{{ tab.n }}</span>
                </button>
              </div>
              <div class="relative sm:ml-auto sm:w-64">
                <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
                </svg>
                <input
                  v-model="queryFilter"
                  placeholder="Find a question"
                  class="w-full rounded-lg border border-border bg-white pl-8 pr-2.5 py-1.5 text-xs outline-none focus:border-primary-400"
                />
              </div>
            </div>

            <div class="overflow-hidden rounded-2xl border border-border bg-white">
              <div v-if="visibleResults.length === 0" class="px-5 py-10 text-center text-sm text-gray-400">No questions match</div>
              <div v-for="{ res, index, outcome, answer } in visibleResults" :key="index" class="border-b border-border last:border-b-0">
                <button
                  type="button"
                  @click="toggle(index)"
                  class="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-surface-secondary/60"
                >
                  <svg
                    :class="['w-3.5 h-3.5 shrink-0 text-gray-400 transition-transform', expanded.has(index) ? 'rotate-90' : '']"
                    fill="none" viewBox="0 0 24 24" stroke="currentColor"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7" />
                  </svg>
                  <span class="min-w-0 flex-1">
                    <span class="block truncate text-sm text-gray-800">{{ res.query }}</span>
                    <span v-if="res.error" class="block truncate text-xs text-gray-400">{{ res.error }}</span>
                    <span v-else-if="res.type" class="block truncate text-xs text-gray-400">{{ typeLabel(res.type) }}</span>
                  </span>
                  <span v-if="!res.error && !res.unscored" class="hidden shrink-0 items-center gap-1 text-xs tabular-nums text-gray-500 sm:flex" title="Rank of the passage that completes the answer">
                    {{ rankText(res.relevant ? res.first_relevant_rank : 0) }}
                    <template v-if="report.reranked">
                      <svg class="w-3 h-3 text-gray-300" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 12h14m-4-4l4 4-4 4" />
                      </svg>
                      <span :class="outcome === 'better' ? 'text-primary-700 font-semibold' : outcome === 'worse' ? 'text-red-600 font-semibold' : ''">
                        {{ rankText(res.relevant ? res.reranked_first_relevant_rank : 0) }}
                      </span>
                    </template>
                  </span>
                  <span :class="['shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium', outcomeStyle[outcome].cls]">
                    {{ outcome === 'same' && !report.reranked ? 'Found' : outcomeStyle[outcome].label }}
                  </span>
                  <span
                    v-if="answer"
                    title="The chat's answer"
                    :class="['shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium', answerStyle[answer].cls]"
                  >
                    {{ answerStyle[answer].label }}
                  </span>
                </button>
                <div v-if="expanded.has(index)" class="space-y-1.5 bg-surface-secondary/40 px-4 pb-4 pl-10 animate-msg-in">
                  <AnswerDetail v-if="res.answer" :grade="res.answer" />
                  <p class="pt-1 text-xs text-gray-500">
                    {{ res.retrieved }} passage{{ res.retrieved === 1 ? '' : 's' }} retrieved<template v-if="res.missing?.length"> · not in the top 5: {{ res.missing.join(', ') }}</template>
                  </p>
                  <div
                    v-for="(p, pi) in res.preview || []"
                    :key="pi"
                    :class="[
                      'rounded-lg border bg-white px-3 py-2 text-xs text-gray-600',
                      res.relevant && pi + 1 === res.first_relevant_rank ? 'border-primary-300' : 'border-border',
                    ]"
                  >
                    <span class="mr-1 font-mono text-gray-400">#{{ pi + 1 }}</span>{{ p }}
                  </div>
                  <p v-if="!res.preview?.length" class="text-xs text-gray-400">No passage previews were saved for this question.</p>
                </div>
              </div>
            </div>
          </section>
        </template>
      </div>
    </div>
  </div>
</template>
