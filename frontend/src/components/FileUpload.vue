<script setup lang="ts">
import { ref } from 'vue'
import { ACCEPTED_EXTENSIONS, MAX_FILE_MB } from '../stores/documents'

defineProps<{
  /** Slim one-line variant once the knowledge base already has documents. */
  compact?: boolean
}>()

const emit = defineEmits<{
  upload: [files: File[]]
  rejected: [reasons: string[]]
}>()

const dragDepth = ref(0)
const fileInput = ref<HTMLInputElement | null>(null)

const formats = [
  { label: 'PDF', cls: 'bg-red-50 text-red-600' },
  { label: 'DOCX', cls: 'bg-blue-50 text-blue-600' },
  { label: 'XLSX', cls: 'bg-emerald-50 text-emerald-600' },
  { label: 'CSV', cls: 'bg-teal-50 text-teal-600' },
  { label: 'MD', cls: 'bg-gray-100 text-gray-600' },
  { label: 'TXT', cls: 'bg-gray-100 text-gray-600' },
  { label: 'IMG', cls: 'bg-purple-50 text-purple-600' },
]

function accept(files: File[]) {
  const ok: File[] = []
  const rejected: string[] = []
  for (const f of files) {
    const ext = f.name.slice(f.name.lastIndexOf('.')).toLowerCase()
    if (!ACCEPTED_EXTENSIONS.includes(ext)) rejected.push(`${f.name}: unsupported file type`)
    else if (f.size > MAX_FILE_MB * 1024 * 1024) rejected.push(`${f.name}: larger than ${MAX_FILE_MB} MB`)
    else if (f.size === 0) rejected.push(`${f.name}: file is empty`)
    else ok.push(f)
  }
  if (rejected.length) emit('rejected', rejected)
  if (ok.length) emit('upload', ok)
}

function onDrop(e: DragEvent) {
  dragDepth.value = 0
  if (e.dataTransfer?.files) accept(Array.from(e.dataTransfer.files))
}

function onSelect(e: Event) {
  const target = e.target as HTMLInputElement
  if (target.files) accept(Array.from(target.files))
  target.value = ''
}

defineExpose({ open: () => fileInput.value?.click() })
</script>

<template>
  <div
    role="button"
    tabindex="0"
    @click="fileInput?.click()"
    @keydown.enter.prevent="fileInput?.click()"
    @keydown.space.prevent="fileInput?.click()"
    @dragenter.prevent="dragDepth++"
    @dragover.prevent
    @dragleave.prevent="dragDepth = Math.max(0, dragDepth - 1)"
    @drop.prevent="onDrop"
    :class="[
      'group relative overflow-hidden rounded-2xl border-2 border-dashed cursor-pointer transition-all duration-200 outline-none focus-visible:ring-4 focus-visible:ring-primary-500/20',
      dragDepth > 0
        ? 'border-primary-400 bg-primary-50/70 scale-[1.005]'
        : 'border-border bg-white hover:border-primary-300 hover:bg-surface-secondary',
      compact ? 'px-4 py-3' : 'px-6 py-9',
    ]"
  >
    <input
      ref="fileInput"
      type="file"
      multiple
      :accept="ACCEPTED_EXTENSIONS.join(',')"
      class="hidden"
      @change="onSelect"
    />

    <!-- Compact -->
    <div v-if="compact" class="flex items-center gap-3">
      <span
        :class="[
          'w-9 h-9 rounded-xl flex items-center justify-center transition-colors shrink-0',
          dragDepth > 0 ? 'bg-primary-600 text-white' : 'bg-primary-50 text-primary-600 group-hover:bg-primary-100',
        ]"
      >
        <svg class="w-[18px] h-[18px]" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 16.5V3.75m0 0L7.5 8.25M12 3.75l4.5 4.5M3.75 15v3.75A1.5 1.5 0 005.25 20.25h13.5a1.5 1.5 0 001.5-1.5V15" />
        </svg>
      </span>
      <div class="min-w-0 flex-1">
        <p class="text-sm font-medium text-gray-800">
          {{ dragDepth > 0 ? 'Drop to upload' : 'Add documents' }}
        </p>
        <p class="text-xs text-gray-400 truncate">Drag files here or click to browse · up to {{ MAX_FILE_MB }} MB each</p>
      </div>
      <span class="hidden sm:inline-flex shrink-0 rounded-lg border border-border bg-white px-3 py-1.5 text-xs font-medium text-gray-700 group-hover:border-primary-300">
        Browse files
      </span>
    </div>

    <!-- Full -->
    <div v-else class="flex flex-col items-center text-center">
      <div class="relative mb-4">
        <span
          :class="[
            'w-14 h-14 rounded-2xl flex items-center justify-center transition-all duration-300',
            dragDepth > 0 ? 'bg-primary-600 text-white -translate-y-1 shadow-elevated' : 'bg-primary-50 text-primary-600',
          ]"
        >
          <svg class="w-7 h-7" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.6" d="M12 16.5V9.75m0 0l3 3m-3-3l-3 3M6.75 19.5a4.5 4.5 0 01-1.41-8.775 5.25 5.25 0 0110.233-2.33 3 3 0 013.758 3.848A3.752 3.752 0 0118 19.5H6.75z" />
          </svg>
        </span>
      </div>
      <p class="text-base font-semibold text-gray-900">
        {{ dragDepth > 0 ? 'Drop your files to upload' : 'Drop files here, or browse' }}
      </p>
      <p class="mt-1 text-sm text-gray-500">They'll be parsed, chunked and indexed automatically.</p>
      <div class="mt-4 flex flex-wrap justify-center gap-1.5">
        <span v-for="f in formats" :key="f.label" :class="['rounded-md px-1.5 py-0.5 text-[10px] font-bold tracking-wide', f.cls]">
          {{ f.label }}
        </span>
      </div>
      <p class="mt-3 text-[11px] text-gray-400">Up to {{ MAX_FILE_MB }} MB per file</p>
    </div>
  </div>
</template>
