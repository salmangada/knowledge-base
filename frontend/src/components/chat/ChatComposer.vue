<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import ModelPicker from './ModelPicker.vue'

const props = defineProps<{
  modelValue: string
  streaming: boolean
  placeholder?: string
  provider: string
  model: string
  /** When set, sending is blocked; the reason is the send button's tooltip. */
  blockedReason?: string
  /** Restrict the model picker to the user's own keys. */
  personalOnly?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: string]
  'update:provider': [value: string]
  'update:model': [value: string]
  send: []
  stop: []
}>()

const textarea = ref<HTMLTextAreaElement | null>(null)

function resize() {
  const el = textarea.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = Math.min(el.scrollHeight, 220) + 'px'
}

watch(() => props.modelValue, () => nextTick(resize))

function canSend() {
  return !!props.modelValue.trim() && !props.streaming && !props.blockedReason
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    if (canSend()) emit('send')
  }
}

function focus() {
  textarea.value?.focus()
}

defineExpose({ focus })
</script>

<template>
  <div
    class="rounded-2xl border border-border bg-white shadow-card transition-all focus-within:border-primary-400 focus-within:shadow-card-hover focus-within:ring-4 focus-within:ring-primary-500/10"
  >
    <textarea
      ref="textarea"
      :value="modelValue"
      @input="emit('update:modelValue', ($event.target as HTMLTextAreaElement).value)"
      @keydown="onKeydown"
      :placeholder="placeholder || 'Ask anything…'"
      rows="1"
      class="block w-full resize-none bg-transparent px-4 pt-3.5 pb-1 text-[0.9375rem] leading-relaxed outline-none placeholder:text-gray-400 max-h-[220px] scrollbar-thin"
    />

    <div class="flex items-center gap-1 px-2 pb-2 pt-1">
      <div class="flex min-w-0 flex-1 flex-wrap items-center gap-0.5">
        <slot name="tools" />
        <ModelPicker
          :provider="provider"
          :model="model"
          :personal-only="personalOnly"
          @update:provider="emit('update:provider', $event)"
          @update:model="emit('update:model', $event)"
        />
      </div>

      <button
        v-if="streaming"
        type="button"
        @click="emit('stop')"
        class="shrink-0 inline-flex items-center justify-center w-9 h-9 rounded-xl bg-gray-900 text-white hover:bg-gray-700"
        title="Stop generating"
      >
        <span class="w-3 h-3 rounded-sm bg-white" />
      </button>
      <button
        v-else
        type="button"
        @click="canSend() && emit('send')"
        :disabled="!canSend()"
        class="shrink-0 inline-flex items-center justify-center w-9 h-9 rounded-xl bg-primary-600 text-white hover:bg-primary-700 disabled:bg-gray-200 disabled:text-gray-400 disabled:cursor-not-allowed"
        :title="blockedReason || 'Send (Enter)'"
        :aria-label="blockedReason || 'Send'"
      >
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.25" d="M12 19V5m0 0l-6 6m6-6l6 6" />
        </svg>
      </button>
    </div>
  </div>
</template>
