<script setup lang="ts">
import { useToastStore } from '../../stores/toast'

const store = useToastStore()
</script>

<template>
  <Teleport to="body">
    <div class="fixed bottom-4 right-4 z-[80] flex flex-col items-end gap-2 pointer-events-none">
      <TransitionGroup name="toast">
        <div
          v-for="t in store.toasts"
          :key="t.id"
          class="pointer-events-auto w-80 flex items-start gap-3 rounded-xl border bg-white px-4 py-3 shadow-elevated"
          :class="t.tone === 'error' ? 'border-red-200' : 'border-border'"
          role="status"
        >
          <span
            class="mt-0.5 w-5 h-5 shrink-0 rounded-full flex items-center justify-center"
            :class="
              t.tone === 'success'
                ? 'bg-primary-100 text-primary-700'
                : t.tone === 'error'
                  ? 'bg-red-100 text-red-600'
                  : 'bg-sky-100 text-sky-700'
            "
          >
            <svg v-if="t.tone === 'success'" class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
            </svg>
            <svg v-else-if="t.tone === 'error'" class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M12 8v4m0 4h.01" />
            </svg>
            <svg v-else class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M12 16v-4m0-4h.01" />
            </svg>
          </span>
          <div class="min-w-0 flex-1">
            <p class="text-sm font-medium text-gray-900">{{ t.title }}</p>
            <p v-if="t.body" class="mt-0.5 text-xs text-gray-500 break-words">{{ t.body }}</p>
          </div>
          <button
            type="button"
            class="shrink-0 -mr-1 p-1 rounded text-gray-400 hover:text-gray-700"
            aria-label="Dismiss"
            @click="store.dismiss(t.id)"
          >
            <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>
