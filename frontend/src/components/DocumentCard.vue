<script setup lang="ts">
import { computed } from 'vue'
import type { Document } from '../types'

const props = defineProps<{
  document: Document
}>()

const emit = defineEmits<{
  delete: []
  select: []
}>()

const statusColor = computed(() => {
  switch (props.document.status) {
    case 'ready':
      return 'bg-green-100 text-green-800'
    case 'processing':
      return 'bg-yellow-100 text-yellow-800'
    case 'pending':
      return 'bg-gray-100 text-gray-800'
    case 'failed':
      return 'bg-red-100 text-red-800'
    default:
      return 'bg-gray-100 text-gray-800'
  }
})

const fileIcon = computed(() => {
  switch (props.document.file_type) {
    case 'pdf': return 'PDF'
    case 'docx': return 'DOC'
    case 'xlsx': return 'XLS'
    case 'image': return 'IMG'
    case 'markdown': return 'MD'
    default: return 'TXT'
  }
})

const iconColor = computed(() => {
  switch (props.document.file_type) {
    case 'pdf': return 'bg-red-50 text-red-600'
    case 'docx': return 'bg-blue-50 text-blue-600'
    case 'xlsx': return 'bg-emerald-50 text-emerald-600'
    case 'image': return 'bg-purple-50 text-purple-600'
    case 'markdown': return 'bg-gray-100 text-gray-600'
    default: return 'bg-gray-100 text-gray-600'
  }
})

function formatSize(bytes: number): string {
  if (bytes < 1024) return bytes + ' B'
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB'
  return (bytes / (1024 * 1024)).toFixed(1) + ' MB'
}
</script>

<template>
  <div
    @click="document.status === 'ready' && emit('select')"
    :class="[
      'bg-white border border-border rounded-xl p-4 flex items-center justify-between hover:shadow-card-hover hover:border-gray-300 transition-all group',
      document.status === 'ready' ? 'cursor-pointer' : '',
    ]"
  >
    <div class="flex items-center space-x-3 min-w-0">
      <div :class="['shrink-0 w-9 h-9 rounded-lg flex items-center justify-center text-xs font-bold', iconColor]">
        {{ fileIcon }}
      </div>
      <div class="min-w-0">
        <div class="font-medium text-sm text-gray-900 truncate">{{ document.title }}</div>
        <div class="text-xs text-gray-400 mt-0.5 truncate">
          {{ document.file_name }} &middot; {{ formatSize(document.file_size) }}
          <span v-if="document.chunk_count > 0"> &middot; {{ document.chunk_count }} chunks</span>
        </div>
        <div v-if="document.error_message" class="text-xs text-red-500 mt-0.5 truncate">
          {{ document.error_message }}
        </div>
      </div>
    </div>
    <div class="flex items-center space-x-2.5 shrink-0 ml-3">
      <span
        :class="[
          'text-xs px-2 py-0.5 rounded-full font-medium',
          statusColor,
          document.status === 'processing' ? 'animate-pulse' : '',
        ]"
      >
        {{ document.status }}
      </span>
      <button
        @click.stop="emit('delete')"
        class="opacity-0 group-hover:opacity-100 p-1 text-gray-400 hover:text-red-500 rounded transition-all"
      >
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
        </svg>
      </button>
    </div>
  </div>
</template>
