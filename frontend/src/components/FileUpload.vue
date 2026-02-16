<script setup lang="ts">
import { ref } from 'vue'

const emit = defineEmits<{
  upload: [files: File[]]
}>()

const isDragging = ref(false)
const fileInput = ref<HTMLInputElement | null>(null)

function handleDrop(e: DragEvent) {
  isDragging.value = false
  if (e.dataTransfer?.files) {
    const files = Array.from(e.dataTransfer.files)
    emit('upload', files)
  }
}

function handleFileSelect(e: Event) {
  const target = e.target as HTMLInputElement
  if (target.files) {
    const files = Array.from(target.files)
    emit('upload', files)
    target.value = ''
  }
}

function openFilePicker() {
  fileInput.value?.click()
}
</script>

<template>
  <div
    @dragover.prevent="isDragging = true"
    @dragleave="isDragging = false"
    @drop.prevent="handleDrop"
    @click="openFilePicker"
    :class="[
      'relative border-2 border-dashed rounded-xl p-6 text-center cursor-pointer transition-all duration-200',
      isDragging
        ? 'border-primary-400 bg-primary-50/50 scale-[1.01]'
        : 'border-border hover:border-gray-300 hover:bg-surface-secondary bg-white',
    ]"
  >
    <input
      ref="fileInput"
      type="file"
      multiple
      accept=".pdf,.docx,.doc,.xlsx,.xls,.txt,.md,.csv,.png,.jpg,.jpeg"
      class="hidden"
      @change="handleFileSelect"
    />
    <div class="flex flex-col items-center">
      <div
        :class="[
          'w-10 h-10 rounded-xl flex items-center justify-center mb-3 transition-colors',
          isDragging ? 'bg-primary-100 text-primary-600' : 'bg-gray-100 text-gray-400',
        ]"
      >
        <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M7 16a4 4 0 01-.88-7.903A5 5 0 1115.9 6L16 6a5 5 0 011 9.9M15 13l-3-3m0 0l-3 3m3-3v12" />
        </svg>
      </div>
      <p class="text-sm font-medium" :class="isDragging ? 'text-primary-700' : 'text-gray-700'">
        {{ isDragging ? 'Drop files here' : 'Drag & drop files or click to browse' }}
      </p>
      <p class="text-xs text-gray-400 mt-1">
        PDF, DOCX, XLSX, TXT, MD, CSV, Images
      </p>
    </div>
  </div>
</template>
