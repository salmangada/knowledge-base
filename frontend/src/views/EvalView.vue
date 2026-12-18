<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { createEvalJob, listEvalJobs } from '../api/eval'
import type { EvalJob, EvalDataset, EvalQueryResult } from '../api/eval'
import { useDocumentStore } from '../stores/documents'
import KBSelector from '../components/KBSelector.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'

const docStore = useDocumentStore()
const jobs = ref<EvalJob[]>([])
const selectedJobId = ref<string | null>(null)
const submitting = ref(false)
const error = ref('')
const selectedKBs = ref<string[]>([])
const fileInput = ref<HTMLInputElement | null>(null)
const uploadedDataset = ref<EvalDataset | null>(null)
const uploadedName = ref('')

let pollTimer: number | null = null

const selectedJob = computed(() => jobs.value.find((j) => j.id === selectedJobId.value) || null)
const report = computed(() => selectedJob.value?.report || null)

async function fetchJobs() {
  const { data } = await listEvalJobs()
  jobs.value = data.jobs || []
  if (!selectedJobId.value && jobs.value.length > 0) {
    selectedJobId.value = jobs.value[0].id
  }
}

function startPolling() {
  if (pollTimer) return
  pollTimer = window.setInterval(async () => {
    await fetchJobs()
    const hasActive = jobs.value.some((j) => j.status === 'pending' || j.status === 'processing')
    if (!hasActive) stopPolling()
  }, 6000)
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

async function submit() {
  submitting.value = true
  error.value = ''
  try {
    const { data } = await createEvalJob(selectedKBs.value, uploadedDataset.value ?? undefined)
    jobs.value.unshift(data)
    selectedJobId.value = data.id
    startPolling()
  } catch (err: any) {
    error.value = err.response?.data?.error || 'Failed to start evaluation'
  } finally {
    submitting.value = false
  }
}

function handleFile(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => {
    try {
      uploadedDataset.value = JSON.parse(String(reader.result))
      uploadedName.value = file.name
      error.value = ''
    } catch {
      error.value = 'Invalid golden.json file'
      uploadedDataset.value = null
      uploadedName.value = ''
    }
  }
  reader.readAsText(file)
  input.value = ''
}

onMounted(async () => {
  await docStore.fetchKnowledgeBases()
  await fetchJobs()
  if (jobs.value.some((j) => j.status === 'pending' || j.status === 'processing')) {
    startPolling()
  }
})

onBeforeUnmount(stopPolling)

function pct(value: number) {
  return `${Math.round(value * 100)}%`
}

function rankLabel(r: EvalQueryResult) {
  if (r.error) return 'Skipped'
  if (!r.relevant) return 'Miss'
  if (r.reranked_first_relevant_rank) {
    return `Rank ${r.first_relevant_rank} → ${r.reranked_first_relevant_rank}`
  }
  return `Rank ${r.first_relevant_rank} → Miss`
}

function jobTone(status: EvalJob['status']) {
  if (status === 'completed') return 'success'
  if (status === 'failed') return 'danger'
  if (status === 'processing') return 'warning'
  return 'neutral'
}
</script>

<template>
  <div class="max-w-4xl mx-auto px-4 sm:px-6 py-8">
    <div class="flex items-start justify-between gap-4 mb-8">
      <div>
        <h2 class="text-xl font-semibold text-gray-900">Retrieval Evaluation</h2>
        <p class="text-sm text-gray-500 mt-1">
          Run an evaluation as a background job and view metrics when ready
        </p>
      </div>
      <BaseButton :loading="submitting" @click="submit">Run evaluation</BaseButton>
    </div>

    <BaseCard class="p-5 mb-6">
      <div class="grid gap-5 md:grid-cols-2">
        <div>
          <label class="block text-xs font-semibold text-gray-500 uppercase tracking-wider mb-2">
            Knowledge bases (leave empty for all)
          </label>
          <KBSelector v-model="selectedKBs" :knowledge-bases="docStore.knowledgeBases" />
        </div>
        <div>
          <label class="block text-xs font-semibold text-gray-500 uppercase tracking-wider mb-2">
            Golden dataset
          </label>
          <button
            type="button"
            @click="fileInput?.click()"
            class="w-full flex items-center justify-center gap-2 border-2 border-dashed border-border hover:border-primary-400 rounded-lg px-4 py-5 text-sm text-gray-500 hover:text-primary-700 transition-colors"
          >
            <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M7 16a4 4 0 01-.88-7.903A5 5 0 1115.9 6L16 6a5 5 0 011 9.9M15 13l-3-3m0 0l-3 3m3-3v12" />
            </svg>
            {{ uploadedName || 'Upload golden.json (optional)' }}
          </button>
          <input ref="fileInput" type="file" accept=".json,application/json" class="hidden" @change="handleFile" />
        </div>
      </div>
    </BaseCard>

    <div v-if="error" class="mb-6 bg-red-50 border border-red-200 text-red-700 px-4 py-3 rounded-lg text-sm">
      {{ error }}
    </div>

    <div v-if="jobs.length === 0" class="text-center py-16">
      <p class="text-sm font-semibold text-gray-900">No evaluations yet</p>
      <p class="text-sm text-gray-500 mt-1">Select knowledge bases and click "Run evaluation"</p>
    </div>

    <template v-else>
      <BaseCard class="p-4 mb-6">
        <div class="text-xs font-semibold text-gray-500 uppercase tracking-wider mb-3">Evaluations</div>
        <div class="space-y-2">
          <button
            v-for="job in jobs"
            :key="job.id"
            type="button"
            @click="selectedJobId = job.id"
            :class="[
              'w-full flex items-center justify-between gap-3 px-3 py-2.5 rounded-lg text-left transition-colors',
              selectedJobId === job.id ? 'bg-primary-50' : 'hover:bg-surface-secondary',
            ]"
          >
            <div class="min-w-0">
              <div class="text-sm font-medium text-gray-800 truncate">
                {{ new Date(job.created_at).toLocaleString() }}
              </div>
              <div class="text-xs text-gray-400 mt-0.5">{{ job.kb_ids ? `${job.kb_ids.split(',').length} KB(s)` : 'All your knowledge bases' }}</div>
            </div>
            <BaseBadge :tone="jobTone(job.status)">{{ job.status }}</BaseBadge>
          </button>
        </div>
      </BaseCard>

      <div v-if="selectedJob?.status === 'pending' || selectedJob?.status === 'processing'" class="flex flex-col items-center justify-center py-16 gap-3">
        <BaseSpinner size="lg" />
        <p class="text-sm text-gray-500">Evaluation is running…</p>
      </div>

      <div v-else-if="selectedJob?.status === 'failed'" class="bg-red-50 border border-red-200 text-red-700 px-4 py-3 rounded-lg text-sm">
        {{ selectedJob.error }}
      </div>

      <template v-else-if="report">
        <div class="mb-8">
          <h3 class="text-sm font-semibold text-gray-700 mb-3">Retrieval (pre-rerank)</h3>
          <div class="grid grid-cols-2 sm:grid-cols-3 gap-4">
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">MRR</div>
              <div class="text-2xl font-semibold text-gray-900 mt-1">{{ report.retrieval.mrr.toFixed(3) }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">Hit@1</div>
              <div class="text-2xl font-semibold text-gray-900 mt-1">{{ report.retrieval.hit_at_1 }}/{{ report.retrieval.evaluated }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">Hit@5</div>
              <div class="text-2xl font-semibold text-gray-900 mt-1">{{ report.retrieval.hit_at_5 }}/{{ report.retrieval.evaluated }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">Precision@5</div>
              <div class="text-2xl font-semibold text-gray-900 mt-1">{{ pct(report.retrieval.precision_at_5) }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">nDCG@5</div>
              <div class="text-2xl font-semibold text-gray-900 mt-1">{{ report.retrieval.ndcg_at_5.toFixed(3) }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">MAP</div>
              <div class="text-2xl font-semibold text-gray-900 mt-1">{{ report.retrieval.map.toFixed(3) }}</div>
            </BaseCard>
          </div>
        </div>

        <div v-if="report.reranked" class="mb-8">
          <h3 class="text-sm font-semibold text-gray-700 mb-3">After reranking</h3>
          <div class="grid grid-cols-2 sm:grid-cols-3 gap-4">
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">MRR</div>
              <div class="text-2xl font-semibold text-primary-700 mt-1">{{ report.reranked.mrr.toFixed(3) }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">Hit@1</div>
              <div class="text-2xl font-semibold text-primary-700 mt-1">{{ report.reranked.hit_at_1 }}/{{ report.reranked.evaluated }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">Hit@5</div>
              <div class="text-2xl font-semibold text-primary-700 mt-1">{{ report.reranked.hit_at_5 }}/{{ report.reranked.evaluated }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">Precision@5</div>
              <div class="text-2xl font-semibold text-primary-700 mt-1">{{ pct(report.reranked.precision_at_5) }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">nDCG@5</div>
              <div class="text-2xl font-semibold text-primary-700 mt-1">{{ report.reranked.ndcg_at_5.toFixed(3) }}</div>
            </BaseCard>
            <BaseCard class="p-4">
              <div class="text-xs text-gray-500 uppercase tracking-wider font-semibold">MAP</div>
              <div class="text-2xl font-semibold text-primary-700 mt-1">{{ report.reranked.map.toFixed(3) }}</div>
            </BaseCard>
          </div>
        </div>

        <BaseCard class="overflow-hidden">
          <div class="px-5 py-3 border-b border-border bg-surface-secondary text-xs font-semibold text-gray-500 uppercase tracking-wider">
            Queries ({{ report.retrieval.evaluated }} evaluated · {{ report.skipped }} skipped)
          </div>
          <div class="divide-y divide-border">
            <div v-for="(r, i) in report.results" :key="i" class="px-5 py-4">
              <div class="flex items-start justify-between gap-4">
                <div class="min-w-0">
                  <div class="text-sm text-gray-800">{{ r.query }}</div>
                  <div class="text-xs text-gray-400 mt-1">
                    {{ r.retrieved }} retrieved
                    <template v-if="r.error"> · {{ r.error }}</template>
                  </div>
                </div>
                <BaseBadge :tone="r.error ? 'neutral' : r.relevant ? 'success' : 'danger'">
                  {{ rankLabel(r) }}
                </BaseBadge>
              </div>
              <div v-if="r.preview?.length" class="mt-3 space-y-1.5">
                <div
                  v-for="(p, pi) in r.preview"
                  :key="pi"
                  class="bg-surface-secondary border border-border rounded-md px-3 py-2 text-xs text-gray-500"
                >
                  <span class="font-mono text-gray-400">#{{ pi + 1 }}</span> {{ p }}
                </div>
              </div>
            </div>
          </div>
        </BaseCard>
      </template>
    </template>
  </div>
</template>
