<script setup lang="ts">
import { computed } from 'vue'
import type { Document } from '../types'

const props = defineProps<{
  document: Document
}>()

const emit = defineEmits<{
  delete: []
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
    case 'pdf':
      return 'PDF'
    case 'docx':
      return 'DOC'
    case 'xlsx':
      return 'XLS'
    case 'image':
      return 'IMG'
    case 'markdown':
      return 'MD'
    default:
      return 'TXT'
  }
})

function formatSize(bytes: number): string {
  if (bytes < 1024) return bytes + ' B'
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB'
  return (bytes / (1024 * 1024)).toFixed(1) + ' MB'
}
</script>

<template>
  <div class="bg-white border rounded-lg p-4 flex items-center justify-between hover:shadow-sm transition-shadow">
    <div class="flex items-center space-x-4">
      <div class="w-10 h-10 rounded bg-blue-100 flex items-center justify-center text-xs font-bold text-blue-700">
        {{ fileIcon }}
      </div>
      <div>
        <div class="font-medium text-sm">{{ document.title }}</div>
        <div class="text-xs text-gray-500 mt-1">
          {{ document.file_name }} &middot; {{ formatSize(document.file_size) }}
          <span v-if="document.chunk_count > 0"> &middot; {{ document.chunk_count }} chunks</span>
        </div>
        <div v-if="document.error_message" class="text-xs text-red-600 mt-1">
          {{ document.error_message }}
        </div>
      </div>
    </div>
    <div class="flex items-center space-x-3">
      <span :class="['text-xs px-2 py-1 rounded-full font-medium', statusColor]">
        {{ document.status }}
      </span>
      <button
        @click.stop="emit('delete')"
        class="text-gray-400 hover:text-red-600 text-sm"
      >
        Delete
      </button>
    </div>
  </div>
</template>
