<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import BaseSpinner from '../ui/BaseSpinner.vue'
import type { ResearchReport } from '../../api/deepResearch'
import { useDeepResearchStore } from '../../stores/deepResearch'
import { errorMessage, useToastStore } from '../../stores/toast'
import type { LiveReport } from './reportState'
import ReportProgress from './ReportProgress.vue'
import ReportView from './ReportView.vue'

const props = defineProps<{ report: ResearchReport | null; live: LiveReport }>()

const store = useDeepResearchStore()
const toast = useToastStore()
const router = useRouter()

// The reader needs the finished markdown; until it's loaded the progress view stays.
const showReader = computed(() => props.report?.status === 'completed' && !!props.report.report_md)

async function remove() {
  if (!props.report) return
  try {
    await store.remove(props.report.id)
    router.push('/research')
  } catch (err) {
    toast.error('Could not delete the report', errorMessage(err))
  }
}
</script>

<template>
  <div v-if="!report" class="flex flex-col items-center justify-center pt-24 gap-3">
    <BaseSpinner size="lg" />
    <p class="text-sm text-gray-500">Loading report…</p>
  </div>
  <ReportView v-else-if="showReader" :key="report.id" :report="report" @delete="remove" />
  <ReportProgress
    v-else
    :key="report.id"
    :report="report"
    :live="live"
    @cancel="store.cancel()"
    @reconnect="store.open(report.id)"
    @delete="remove"
  />
</template>
