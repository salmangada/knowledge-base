<script setup lang="ts">
import { computed } from 'vue'
import type { Document } from '../types'
import { relativeTime } from './relativeTime'

const props = defineProps<{ document: Document; embeddingReady?: boolean; busy?: boolean }>()

const emit = defineEmits<{ open: []; delete: []; process: []; pause: [] }>()

const FILE_STYLES: Record<string, { label: string; cls: string }> = {
  pdf: { label: 'PDF', cls: 'bg-red-50 text-red-600 ring-red-100' },
  docx: { label: 'DOC', cls: 'bg-blue-50 text-blue-600 ring-blue-100' },
  xlsx: { label: 'XLS', cls: 'bg-emerald-50 text-emerald-600 ring-emerald-100' },
  csv: { label: 'CSV', cls: 'bg-teal-50 text-teal-600 ring-teal-100' },
  image: { label: 'IMG', cls: 'bg-purple-50 text-purple-600 ring-purple-100' },
  markdown: { label: 'MD', cls: 'bg-gray-100 text-gray-600 ring-gray-200' },
}

const file = computed(() => FILE_STYLES[props.document.file_type] ?? { label: 'TXT', cls: 'bg-gray-100 text-gray-600 ring-gray-200' })
const active = computed(() => props.document.status === 'pending' || props.document.status === 'processing')
const ready = computed(() => props.document.status === 'ready')

const waiting = computed(() => props.document.status === 'awaiting_key')
const paused = computed(() => props.document.status === 'paused')
// A queued document whose last attempt failed and will be tried again.
const retrying = computed(() => props.document.status === 'pending' && !!props.document.error_message)

// What processing is doing now: the step after the last finished stage.
const STAGE_STEP: Record<string, string> = {
  '': 'Parsing',
  parsed: 'Generating questions',
  enriched: 'Embedding',
  embedded: 'Summarizing',
  summarized: 'Finishing',
}

const statusLabel = computed(() => {
  switch (props.document.status) {
    case 'awaiting_key':
      return 'Waiting for embedding key'
    case 'pending':
      return retrying.value ? 'Retrying soon' : 'Queued'
    case 'processing':
      return STAGE_STEP[props.document.stage ?? ''] ?? 'Indexing'
    case 'ready':
      return 'Ready'
    case 'paused':
      return 'Paused'
    case 'failed':
      return 'Failed'
    default:
      return props.document.status
  }
})

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
</script>

<template>
  <div
    :class="[
      'group relative flex items-center gap-3 rounded-xl border bg-white px-4 py-3 transition-all',
      'cursor-pointer hover:border-primary-200 hover:shadow-card-hover',
      document.status === 'failed' ? 'border-red-200' : 'border-border',
    ]"
    tabindex="0"
    @click="emit('open')"
    @keydown.enter="emit('open')"
  >
    <span :class="['shrink-0 w-10 h-10 rounded-xl ring-1 ring-inset flex items-center justify-center text-[10px] font-bold tracking-wide', file.cls]">
      {{ file.label }}
    </span>

    <div class="min-w-0 flex-1">
      <div class="flex items-center gap-2">
        <span class="truncate text-sm font-medium text-gray-900 group-hover:text-primary-800">{{ document.title }}</span>
      </div>
      <div class="mt-0.5 flex items-center gap-1.5 text-xs text-gray-400 min-w-0">
        <span class="truncate">{{ document.file_name }}</span>
        <span class="shrink-0">·</span>
        <span class="shrink-0">{{ formatSize(document.file_size) }}</span>
        <template v-if="document.chunk_count > 0">
          <span class="shrink-0">·</span>
          <span class="shrink-0">{{ document.chunk_count }} chunk{{ document.chunk_count === 1 ? '' : 's' }}</span>
        </template>
        <template v-if="(document.llm_calls ?? 0) > 0">
          <span class="hidden sm:inline shrink-0">·</span>
          <span
            class="hidden sm:inline shrink-0"
            title="Model calls made while processing this document (questions, summary, profile), retries included"
          >{{ document.llm_calls }} model call{{ document.llm_calls === 1 ? '' : 's' }}</span>
        </template>
        <span class="hidden sm:inline shrink-0">·</span>
        <span class="hidden sm:inline shrink-0" :title="new Date(document.created_at).toLocaleString()">{{ relativeTime(document.created_at) }}</span>
      </div>
      <p
        v-if="document.error_message"
        :class="['mt-1 text-xs line-clamp-2', retrying || paused || document.status === 'ready' ? 'text-amber-700' : 'text-red-600']"
      >{{ document.error_message }}</p>
      <!-- Indeterminate bar while indexing -->
      <div v-if="active" class="mt-2 h-1 w-full max-w-xs overflow-hidden rounded-full bg-amber-100">
        <div class="h-full w-2/5 rounded-full bg-amber-400 progress-indeterminate" />
      </div>
    </div>

    <span
      :class="[
        'shrink-0 inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-medium',
        ready
          ? 'bg-primary-50 text-primary-700'
          : document.status === 'failed'
            ? 'bg-red-50 text-red-700'
            : 'bg-amber-50 text-amber-700',
      ]"
    >
      <span
        :class="[
          'w-1.5 h-1.5 rounded-full',
          ready ? 'bg-primary-500' : document.status === 'failed' ? 'bg-red-500' : waiting || paused ? 'bg-amber-500' : 'bg-amber-500 animate-pulse',
        ]"
      />
      {{ statusLabel }}
    </span>

    <button
      v-if="waiting || paused || document.status === 'failed'"
      type="button"
      :disabled="busy || (waiting && !embeddingReady)"
      :title="waiting && !embeddingReady ? 'Add your embedding key in Settings' : 'Continues where it stopped; finished work is kept'"
      @click.stop="emit('process')"
      class="shrink-0 rounded-lg border border-border bg-white px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-surface-secondary disabled:cursor-not-allowed disabled:opacity-50"
    >
      {{ waiting ? 'Process' : paused ? 'Resume' : 'Retry' }}
    </button>
    <button
      v-else-if="active"
      type="button"
      :disabled="busy"
      title="Stop until you resume it; finished work is kept"
      @click.stop="emit('pause')"
      class="shrink-0 rounded-lg border border-border bg-white px-2.5 py-1 text-xs font-medium text-gray-700 hover:bg-surface-secondary disabled:cursor-not-allowed disabled:opacity-50"
    >
      Pause
    </button>

    <div class="shrink-0 flex items-center gap-0.5 sm:opacity-0 sm:group-hover:opacity-100 sm:group-focus-within:opacity-100 transition-opacity">
      <button
        type="button"
        @click.stop="emit('open')"
        class="p-1.5 rounded-lg text-gray-400 hover:text-primary-700 hover:bg-primary-50"
        :title="ready ? 'View content' : 'View progress'"
      >
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M2.036 12.322a1.012 1.012 0 010-.639C3.423 7.51 7.36 4.5 12 4.5c4.638 0 8.573 3.007 9.963 7.178.07.207.07.431 0 .639C20.577 16.49 16.64 19.5 12 19.5c-4.638 0-8.573-3.007-9.963-7.178z" />
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
        </svg>
      </button>
      <button
        type="button"
        @click.stop="emit('delete')"
        class="p-1.5 rounded-lg text-gray-400 hover:text-red-600 hover:bg-red-50"
        title="Delete document"
      >
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
        </svg>
      </button>
    </div>
  </div>
</template>
