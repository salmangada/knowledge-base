<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { getEvalReport, runUploadedEval } from '../api/eval'
import type { EvalReport, EvalDataset, EvalQueryResult } from '../api/eval'
import { useDocumentStore } from '../stores/documents'
import KBSelector from '../components/KBSelector.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'

const docStore = useDocumentStore()
const report = ref<EvalReport | null>(null)
const loading = ref(false)
const error = ref('')
const selectedKBs = ref<string[]>([])
const fileInput = ref<HTMLInputElement | null>(null)
const uploadedDataset = ref<EvalDataset | null>(null)
const uploadedName = ref('')

async function run(useUploaded = false) {
  loading.value = true
  error.value = ''
  try {
    const { data } = useUploaded && uploadedDataset.value
      ? await runUploadedEval(uploadedDataset.value, selectedKBs.value)
      : await getEvalReport(selectedKBs.value)
    report.value = data
  } catch (err: any) {
    error.value = err.response?.data?.error || 'Failed to run evaluation'
  } finally {
    loading.value = false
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
  await run(false)
})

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
</script>

<template>
  <div class="max-w-4xl mx-auto px-4 sm:px-6 py-8">
    <div class="flex items-start justify-between gap-4 mb-8">
      <div>
        <h2 class="text-xl font-semibold text-gray-900">Retrieval Evaluation</h2>
        <p class="text-sm text-gray-500 mt-1">
          Measure recall against a golden dataset
        </p>
      </div>
      <BaseButton :loading="loading" @click="run(!!uploadedDataset)">
        {{ uploadedDataset ? 'Run uploaded' : 'Run evaluation' }}
      </BaseButton>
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

    <div v-if="loading && !report" class="flex justify-center py-20">
      <BaseSpinner size="lg" />
    </div>

    <template v-else-if="report">
      <div class="mb-8">
        <h3 class="text-sm font-semibold text-gray-700 mb-3">Retrieval (pre-rerank)</h3>
        <div class="grid grid-cols-2 sm:grid-cols-4 gap-4">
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
        </div>
      </div>

      <div v-if="report.reranked" class="mb-8">
        <h3 class="text-sm font-semibold text-gray-700 mb-3">After reranking</h3>
        <div class="grid grid-cols-2 sm:grid-cols-4 gap-4">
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
  </div>
</template>
