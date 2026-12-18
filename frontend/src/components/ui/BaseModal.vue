<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'

const props = defineProps<{
  open: boolean
  title: string
  description?: string
  size?: 'sm' | 'md' | 'lg'
}>()

const emit = defineEmits<{ close: [] }>()

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape') emit('close')
}

watch(
  () => props.open,
  (open) => {
    if (open) document.addEventListener('keydown', onKey)
    else document.removeEventListener('keydown', onKey)
  },
  { immediate: true }
)
onBeforeUnmount(() => document.removeEventListener('keydown', onKey))
</script>

<template>
  <Teleport to="body">
    <Transition name="pop">
      <div v-if="open" class="fixed inset-0 z-[60] flex items-start justify-center p-4 sm:items-center">
        <div class="absolute inset-0 bg-gray-900/30 backdrop-blur-sm" @click="emit('close')" />
        <div
          role="dialog"
          aria-modal="true"
          :class="[
            'relative w-full max-h-[90vh] overflow-y-auto bg-white rounded-2xl shadow-elevated border border-border',
            size === 'sm' ? 'max-w-sm' : size === 'lg' ? 'max-w-2xl' : 'max-w-lg',
          ]"
        >
          <div class="flex items-start justify-between px-6 pt-5 pb-4">
            <div class="min-w-0 flex items-start gap-3">
              <slot name="icon" />
              <div class="min-w-0">
                <h3 class="text-base font-semibold text-gray-900">{{ title }}</h3>
                <p v-if="description" class="text-sm text-gray-500 mt-0.5">{{ description }}</p>
              </div>
            </div>
            <button
              type="button"
              class="shrink-0 ml-4 p-1.5 text-gray-400 hover:text-gray-600 hover:bg-surface-secondary rounded-lg transition-colors"
              aria-label="Close"
              @click="emit('close')"
            >
              <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
              </svg>
            </button>
          </div>
          <div v-if="$slots.default" class="px-6 pb-5">
            <slot />
          </div>
          <div v-if="$slots.footer" class="px-6 py-4 bg-surface-secondary rounded-b-2xl border-t border-border">
            <slot name="footer" />
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>
