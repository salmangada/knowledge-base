<script setup lang="ts">
import { nextTick, ref } from 'vue'
import type { Rating } from './types'

/** The buttons under an answer: copy, try again and thumbs up or down. */
const props = defineProps<{
  /** Text to copy; nothing to copy or rate when empty. */
  text: string
  rating?: Rating
  canRate?: boolean
  canRetry?: boolean
}>()

const emit = defineEmits<{ retry: []; rate: [rating: Rating | undefined, reason?: string] }>()

const REASONS = ['Not correct', 'Something is missing', 'Wrong document']

const copied = ref(false)
const asking = ref(false) // what was wrong with the answer
const reason = ref('')
const reasonInput = ref<HTMLInputElement | null>(null)

async function copy() {
  try {
    await navigator.clipboard.writeText(props.text)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch {
    // clipboard unavailable
  }
}

/** Pressing the chosen thumb again takes the rating back. */
async function rate(rating: Rating) {
  const next = props.rating === rating ? undefined : rating
  emit('rate', next)
  asking.value = next === 'down'
  reason.value = ''
  if (asking.value) {
    await nextTick()
    reasonInput.value?.focus({ preventScroll: true })
  }
}

function sendReason(text: string) {
  if (text.trim()) emit('rate', 'down', text.trim())
  asking.value = false
}
</script>

<template>
  <div class="mt-2">
    <div class="flex items-center gap-1 text-gray-400">
      <button
        v-if="text"
        type="button"
        @click="copy"
        class="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs hover:bg-surface-tertiary hover:text-gray-700"
        :title="copied ? 'Copied' : 'Copy answer'"
      >
        <svg v-if="!copied" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <rect x="9" y="9" width="11" height="11" rx="2" stroke-width="2" />
          <path stroke-width="2" d="M5 15V5a2 2 0 012-2h10" />
        </svg>
        <svg v-else class="w-3.5 h-3.5 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" />
        </svg>
        {{ copied ? 'Copied' : 'Copy' }}
      </button>

      <button
        v-if="canRetry"
        type="button"
        @click="emit('retry')"
        class="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs hover:bg-surface-tertiary hover:text-gray-700"
        title="Replace this answer with a new one"
      >
        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h5M20 20v-5h-5M5.5 9A7.5 7.5 0 0119 8M18.5 15A7.5 7.5 0 015 16" />
        </svg>
        Try again
      </button>

      <template v-if="canRate && text">
        <button
          v-for="r in (['up', 'down'] as const)"
          :key="r"
          type="button"
          @click="rate(r)"
          :aria-pressed="rating === r"
          :aria-label="r === 'up' ? 'Good answer' : 'Bad answer'"
          :title="r === 'up' ? 'Good answer' : 'Bad answer'"
          :class="[
            'rounded-lg p-1.5 hover:bg-surface-tertiary',
            rating === r ? (r === 'up' ? 'text-primary-600' : 'text-red-600') : 'hover:text-gray-700',
          ]"
        >
          <svg
            :class="['w-3.5 h-3.5', r === 'down' && 'rotate-180']"
            :fill="rating === r ? 'currentColor' : 'none'"
            viewBox="0 0 24 24"
            stroke="currentColor"
          >
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M7 11v9H4a1 1 0 01-1-1v-7a1 1 0 011-1h3zm0 0l4-8a2.5 2.5 0 012.5 2.5V9H19a2 2 0 012 2.3l-1.2 7A2 2 0 0117.8 20H7" />
          </svg>
        </button>
      </template>
    </div>

    <form
      v-if="asking && rating === 'down'"
      class="mt-2 max-w-md rounded-xl border border-border bg-white p-3 shadow-card"
      @submit.prevent="sendReason(reason)"
      @keydown.esc.stop="asking = false"
    >
      <p class="text-xs font-medium text-gray-700">What was wrong? <span class="font-normal text-gray-400">Optional</span></p>
      <div class="mt-2 flex flex-wrap gap-1.5">
        <button
          v-for="r in REASONS"
          :key="r"
          type="button"
          @click="sendReason(r)"
          class="rounded-full border border-border px-2.5 py-1 text-xs text-gray-600 hover:border-primary-300 hover:bg-primary-50 hover:text-primary-800"
        >
          {{ r }}
        </button>
      </div>
      <div class="mt-2 flex gap-2">
        <input
          ref="reasonInput"
          v-model="reason"
          type="text"
          maxlength="2000"
          placeholder="Or say it in your own words"
          aria-label="What was wrong with the answer"
          class="min-w-0 flex-1 rounded-lg border border-border bg-surface-secondary px-2.5 py-1.5 text-xs outline-none focus:border-primary-500 focus:bg-white"
        />
        <button type="submit" class="rounded-lg px-2.5 py-1.5 text-xs font-medium text-primary-700 hover:bg-primary-50">
          {{ reason.trim() ? 'Send' : 'Close' }}
        </button>
      </div>
    </form>
  </div>
</template>
