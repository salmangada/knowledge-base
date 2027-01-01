<script setup lang="ts">
import BaseSpinner from './ui/BaseSpinner.vue'
import type { UploadItem } from '../stores/documents'

defineProps<{ uploads: UploadItem[] }>()
const emit = defineEmits<{ dismiss: [id: number] }>()
</script>

<template>
  <TransitionGroup name="list-stagger" tag="div" class="space-y-2">
    <div
      v-for="u in uploads"
      :key="u.id"
      :class="['flex items-center gap-3 rounded-xl border bg-white px-4 py-2.5', u.status === 'error' ? 'border-red-200' : 'border-border']"
    >
      <span
        :class="[
          'w-7 h-7 shrink-0 rounded-lg flex items-center justify-center',
          u.status === 'error' ? 'bg-red-50 text-red-600' : u.status === 'done' ? 'bg-primary-100 text-primary-700' : 'bg-sky-50 text-sky-600',
        ]"
      >
        <svg v-if="u.status === 'done'" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
        </svg>
        <svg v-else-if="u.status === 'error'" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M12 8v4m0 4h.01" />
        </svg>
        <BaseSpinner v-else size="sm" />
      </span>
      <div class="min-w-0 flex-1">
        <div class="flex items-center justify-between gap-2 text-sm">
          <span class="truncate text-gray-800">{{ u.name }}</span>
          <span class="shrink-0 text-xs text-gray-400 tabular-nums">
            {{ u.status === 'error' ? 'Failed' : u.status === 'done' ? 'Uploaded' : `${Math.round(u.progress * 100)}%` }}
          </span>
        </div>
        <p v-if="u.error" class="text-xs text-red-600">{{ u.error }}</p>
        <div v-else class="mt-1.5 h-1 overflow-hidden rounded-full bg-surface-tertiary">
          <div class="h-full rounded-full bg-primary-500 transition-all duration-300" :style="{ width: `${u.progress * 100}%` }" />
        </div>
      </div>
      <button
        v-if="u.status === 'error'"
        type="button"
        @click="emit('dismiss', u.id)"
        class="shrink-0 rounded p-1 text-gray-400 hover:text-gray-700"
        aria-label="Dismiss"
      >
        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
        </svg>
      </button>
    </div>
  </TransitionGroup>
</template>
