<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import type { TestResult } from '../../api/settings'
import BaseSpinner from '../ui/BaseSpinner.vue'

// One API key with its own Save, Test and Remove. Every outcome is shown
// right here, next to the field, so nothing depends on a bar or toast
// somewhere else on the page.
const props = defineProps<{
  saved: boolean
  keyHint?: string
  docs?: string
  testLabel?: string
  removeNote?: string
  save: (key: string) => Promise<void> // '' removes the key
  test?: (key?: string) => Promise<TestResult>
}>()

const emit = defineEmits<{ dirty: [value: boolean] }>()

const value = ref('')
const show = ref(false)
const replacing = ref(false)
const confirmRemove = ref(false)
const busy = ref<'save' | 'remove' | 'test' | null>(null)
const error = ref('')
const result = ref<TestResult | null>(null)
const justSaved = ref(false)
const input = ref<HTMLInputElement | null>(null)

const btn =
  'inline-flex items-center gap-1.5 rounded-lg border border-border bg-white px-3 py-1.5 text-xs font-medium text-gray-700 transition-colors hover:bg-surface-secondary disabled:cursor-not-allowed disabled:opacity-50'

const editing = computed(() => !props.saved || replacing.value)
const typed = computed(() => value.value.trim())

watch(typed, (t) => emit('dirty', t !== ''))

let flashTimer: ReturnType<typeof setTimeout> | undefined
onBeforeUnmount(() => {
  clearTimeout(flashTimer)
  if (typed.value) emit('dirty', false) // a collapsed card must not block leaving the page
})

function reset() {
  value.value = ''
  show.value = false
  error.value = ''
  result.value = null
}

async function save() {
  if (!typed.value || busy.value) return
  busy.value = 'save'
  error.value = ''
  result.value = null
  try {
    await props.save(typed.value)
    reset()
    replacing.value = false
    justSaved.value = true
    clearTimeout(flashTimer)
    flashTimer = setTimeout(() => (justSaved.value = false), 3000)
  } catch (err: any) {
    error.value = err?.response?.data?.error || 'Could not save the key'
  } finally {
    busy.value = null
  }
}

async function remove() {
  busy.value = 'remove'
  error.value = ''
  try {
    await props.save('')
    confirmRemove.value = false
    reset()
  } catch (err: any) {
    error.value = err?.response?.data?.error || 'Could not remove the key'
  } finally {
    busy.value = null
  }
}

async function runTest() {
  if (!props.test || busy.value) return
  busy.value = 'test'
  error.value = ''
  result.value = null
  try {
    // The typed key while editing, otherwise the saved one.
    result.value = await props.test(editing.value ? typed.value : undefined)
  } catch (err: any) {
    result.value = { ok: false, message: err?.response?.data?.error || 'Test failed' }
  } finally {
    busy.value = null
  }
}

function startReplace() {
  replacing.value = true
  confirmRemove.value = false
  result.value = null
  setTimeout(() => input.value?.focus(), 30)
}

function cancelReplace() {
  replacing.value = false
  reset()
}
</script>

<template>
  <div>
    <!-- Saved: show what is stored and what can be done with it -->
    <div v-if="!editing" class="flex flex-wrap items-center gap-3">
      <div
        :class="[
          'flex min-w-0 flex-1 items-center gap-2.5 rounded-lg border px-3 py-2 transition-colors duration-500',
          justSaved ? 'border-primary-300 bg-primary-50' : 'border-border bg-surface-secondary',
        ]"
      >
        <svg class="w-4 h-4 shrink-0 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15.75 5.25a3 3 0 013 3m3 0a6 6 0 01-7.029 5.912c-.563-.097-1.159.026-1.563.43L10.5 17.25H8.25v2.25H6v2.25H2.25v-2.818c0-.597.237-1.17.659-1.591l6.499-6.499c.404-.404.527-1 .43-1.563A6 6 0 1121.75 8.25z" />
        </svg>
        <span class="truncate font-mono text-[0.8rem] text-gray-700">{{ keyHint || 'Key saved' }}</span>
        <span
          :class="[
            'ml-auto inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium',
            justSaved ? 'bg-primary-600 text-white' : 'bg-primary-50 text-primary-700',
          ]"
        >
          <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
          </svg>
          {{ justSaved ? 'Saved just now' : 'Saved' }}
        </span>
      </div>
      <div v-if="!confirmRemove" class="flex shrink-0 items-center gap-1.5">
        <button v-if="test" type="button" :class="btn" :disabled="!!busy" @click="runTest">
          <BaseSpinner v-if="busy === 'test'" size="sm" />
          {{ testLabel || 'Test' }}
        </button>
        <button type="button" :class="btn" :disabled="!!busy" @click="startReplace">Replace</button>
        <button type="button" :class="[btn, 'hover:!border-red-200 hover:!bg-red-50 hover:!text-red-700']" :disabled="!!busy" @click="confirmRemove = true; result = null">
          Remove
        </button>
      </div>
    </div>

    <!-- Remove confirmation, in place -->
    <div v-if="!editing && confirmRemove" class="mt-3 flex flex-wrap items-center gap-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2.5 animate-msg-in">
      <p class="min-w-0 flex-1 text-sm text-red-800">
        Remove this key?
        <span v-if="removeNote" class="block text-xs text-red-700/80">{{ removeNote }}</span>
      </p>
      <button type="button" :class="btn" :disabled="busy === 'remove'" @click="confirmRemove = false">Cancel</button>
      <button
        type="button"
        class="inline-flex items-center gap-1.5 rounded-lg bg-red-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-red-700 disabled:opacity-60"
        :disabled="busy === 'remove'"
        @click="remove"
      >
        <BaseSpinner v-if="busy === 'remove'" size="sm" class="!text-white" />
        Remove key
      </button>
    </div>

    <!-- Editing: the Save button sits right next to the field -->
    <div v-if="editing">
      <div class="flex flex-wrap items-center gap-2">
        <span class="relative min-w-[14rem] flex-1">
          <input
            ref="input"
            v-model="value"
            :type="show ? 'text' : 'password'"
            :placeholder="replacing ? 'Paste the new key' : 'Paste your API key'"
            autocomplete="off"
            spellcheck="false"
            aria-label="API key"
            class="block w-full rounded-lg border border-border bg-surface-secondary py-2 pl-3 pr-10 font-mono text-[0.8rem] placeholder-gray-400 outline-none transition-all focus:border-primary-500 focus:bg-white focus:ring-2 focus:ring-primary-500/20"
            @keydown.enter.prevent="save"
            @keydown.esc="replacing && cancelReplace()"
          />
          <button
            type="button"
            class="absolute inset-y-0 right-0 flex items-center px-2.5 text-gray-400 hover:text-gray-700"
            :aria-label="show ? 'Hide key' : 'Show key'"
            @click="show = !show"
          >
            <svg v-if="!show" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M2.036 12.322a1.012 1.012 0 010-.639C3.423 7.51 7.36 4.5 12 4.5c4.638 0 8.573 3.007 9.963 7.178.07.207.07.431 0 .639C20.577 16.49 16.64 19.5 12 19.5c-4.638 0-8.573-3.007-9.963-7.178z" />
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
            </svg>
            <svg v-else class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3.98 8.223A10.477 10.477 0 001.934 12C3.226 16.338 7.244 19.5 12 19.5c.993 0 1.953-.138 2.863-.395M6.228 6.228A10.45 10.45 0 0112 4.5c4.756 0 8.773 3.162 10.065 7.498a10.523 10.523 0 01-4.293 5.774M6.228 6.228L3 3m3.228 3.228l3.65 3.65m7.894 7.894L21 21m-3.228-3.228l-3.65-3.65m0 0a3 3 0 10-4.243-4.243m4.242 4.242L9.88 9.88" />
            </svg>
          </button>
        </span>
        <div class="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            :disabled="!typed || !!busy"
            class="inline-flex items-center gap-1.5 rounded-lg bg-primary-600 px-3.5 py-2 text-xs font-medium text-white shadow-sm transition-all hover:bg-primary-700 disabled:cursor-not-allowed disabled:bg-gray-200 disabled:text-gray-400 disabled:shadow-none"
            @click="save"
          >
            <BaseSpinner v-if="busy === 'save'" size="sm" class="!text-white" />
            Save key
          </button>
          <button v-if="test" type="button" :class="[btn, '!py-2']" :disabled="!typed || !!busy" @click="runTest">
            <BaseSpinner v-if="busy === 'test'" size="sm" />
            {{ testLabel || 'Test' }}
          </button>
          <button v-if="replacing" type="button" :class="[btn, '!py-2']" :disabled="!!busy" @click="cancelReplace">Cancel</button>
        </div>
      </div>
      <p v-if="!error && !result" class="mt-1.5 text-xs text-gray-400">
        <template v-if="typed">Press Enter or click <span class="font-medium text-gray-600">Save key</span>. It is stored encrypted.</template>
        <template v-else-if="replacing">The current key stays until you save a new one.</template>
        <template v-else-if="docs">Get a key from {{ docs }}</template>
      </p>
    </div>

    <!-- Outcome of the last action, always next to the field -->
    <p v-if="error" class="mt-1.5 flex items-center gap-1.5 text-xs text-red-600" role="alert">
      <svg class="w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v3.75m0 3.75h.008M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
      </svg>
      {{ error }}
    </p>
    <p v-else-if="result" :class="['mt-1.5 flex items-center gap-1.5 text-xs', result.ok ? 'text-green-700' : 'text-red-600']" role="status">
      <svg v-if="result.ok" class="w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" />
      </svg>
      <svg v-else class="w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v3.75m0 3.75h.008M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
      </svg>
      {{ result.ok ? (editing ? 'This key works. Save it to use it.' : 'Key works') : result.message || 'Test failed' }}
    </p>
  </div>
</template>

