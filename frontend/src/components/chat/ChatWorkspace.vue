<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import SessionSidebar from './SessionSidebar.vue'
import ChatMessage from './ChatMessage.vue'
import ChatComposer from './ChatComposer.vue'
import BaseSpinner from '../ui/BaseSpinner.vue'
import type { ChatSessionItem, ChatSource, Rating, UIMessage } from './types'

/**
 * The common chat surface: session sidebar, message thread and composer.
 * Views (knowledge base chat, web research) supply data and handle the events.
 */
const props = defineProps<{
  heading: string
  sessions: ChatSessionItem[]
  currentId?: string | null
  title?: string
  messages: UIMessage[]
  streaming: boolean
  loading?: boolean
  placeholder?: string
  blockedReason?: string
  provider: string
  model: string
  personalOnly?: boolean
  /** The last question can be edited and asked again. */
  replaceable?: boolean
}>()

const emit = defineEmits<{
  new: []
  select: [id: string]
  rename: [id: string, title: string]
  delete: [id: string]
  send: [text: string]
  stop: []
  openSource: [source: ChatSource]
  /** Ask text in place of the last question. */
  askAgain: [text: string]
  rate: [message: UIMessage, rating: Rating | undefined, reason?: string]
  'update:provider': [value: string]
  'update:model': [value: string]
}>()

const draft = ref('')
const sidebarOpen = ref(false)
const scroller = ref<HTMLElement | null>(null)
const composer = ref<InstanceType<typeof ChatComposer> | null>(null)
const stickToBottom = ref(true)

function send(text?: string) {
  const q = (text ?? draft.value).trim()
  if (!q || props.streaming || props.blockedReason) return
  if (text === undefined) draft.value = ''
  stickToBottom.value = true
  emit('send', q)
}

const lastQuestion = computed(() => props.messages.map((m) => m.role).lastIndexOf('user'))
const canAskAgain = computed(() => !!props.replaceable && !props.streaming && !props.blockedReason && lastQuestion.value !== -1)

function askAgain(text = props.messages[lastQuestion.value]?.content) {
  if (!canAskAgain.value || !text) return
  stickToBottom.value = true
  emit('askAgain', text)
}

function onScroll() {
  const el = scroller.value
  if (!el) return
  stickToBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight < 120
}

function scrollToBottom(smooth = false) {
  const el = scroller.value
  if (!el) return
  el.scrollTo({ top: el.scrollHeight, behavior: smooth ? 'smooth' : 'auto' })
}

const lastContent = computed(() => {
  const m = props.messages[props.messages.length - 1]
  // Includes `streaming` so the follow-ups/actions revealed at the end scroll into view.
  return m ? `${m.content.length}:${m.steps?.length ?? 0}:${m.sources?.length ?? 0}:${props.streaming}` : ''
})

watch(
  () => props.messages.length,
  async () => {
    stickToBottom.value = true
    await nextTick()
    scrollToBottom()
  }
)
watch(lastContent, async () => {
  if (!stickToBottom.value) return
  await nextTick()
  scrollToBottom()
})
watch(
  () => props.currentId,
  async () => {
    draft.value = ''
    stickToBottom.value = true
    await nextTick()
    scrollToBottom()
    composer.value?.focus()
  }
)

defineExpose({ focus: () => composer.value?.focus(), setDraft: (t: string) => (draft.value = t) })
</script>

<template>
  <div class="flex h-[calc(100dvh-3.5rem)] bg-white">
    <SessionSidebar
      :sessions="sessions"
      :current-id="currentId"
      :heading="heading"
      :open="sidebarOpen"
      @new="emit('new'); sidebarOpen = false"
      @select="emit('select', $event)"
      @rename="(id, t) => emit('rename', id, t)"
      @delete="emit('delete', $event)"
      @close="sidebarOpen = false"
    >
      <template v-if="$slots['sidebar-top']" #top><slot name="sidebar-top" :close="() => (sidebarOpen = false)" /></template>
    </SessionSidebar>

    <section class="flex-1 flex flex-col min-w-0 bg-gradient-to-b from-surface-secondary/60 to-white">
      <!-- Header -->
      <header class="h-12 shrink-0 flex items-center gap-2 px-3 sm:px-5 border-b border-border bg-white/80 backdrop-blur">
        <button
          type="button"
          @click="sidebarOpen = true"
          class="lg:hidden p-1.5 -ml-1 rounded-lg text-gray-500 hover:text-gray-800 hover:bg-surface-tertiary"
          aria-label="Open conversations"
        >
          <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h10M4 18h16" />
          </svg>
        </button>
        <Transition name="fade" mode="out-in">
          <h1 :key="title" class="text-sm font-semibold text-gray-900 truncate">{{ title || 'New chat' }}</h1>
        </Transition>
        <div class="ml-auto flex items-center gap-2 shrink-0">
          <slot name="header-extra" />
        </div>
      </header>

      <div v-if="$slots.main" class="relative flex-1 min-h-0 overflow-y-auto scrollbar-thin">
        <slot name="main" />
      </div>

      <!-- Thread -->
      <div v-else ref="scroller" @scroll.passive="onScroll" class="relative flex-1 overflow-y-auto scrollbar-thin">
        <div class="max-w-3xl mx-auto px-4 sm:px-6 py-8 space-y-8">
          <div v-if="loading" class="flex flex-col items-center justify-center pt-24 gap-3">
            <BaseSpinner size="lg" />
            <p class="text-sm text-gray-500">Loading conversation…</p>
          </div>

          <slot v-else-if="messages.length === 0" name="empty" :ask="send" />

          <template v-else>
            <ChatMessage
              v-for="(msg, idx) in messages"
              :key="msg.id"
              :message="msg"
              :streaming="streaming && idx === messages.length - 1 && msg.role === 'assistant'"
              :is-last="idx === messages.length - 1"
              :can-ask-again="canAskAgain && idx >= lastQuestion"
              @followup="send"
              @ask-again="askAgain"
              @rate="(rating, reason) => emit('rate', msg, rating, reason)"
              @open-source="emit('openSource', $event)"
            />
          </template>
        </div>
      </div>

      <!-- Composer (in normal flow, so it never covers the thread) -->
      <div v-if="!$slots.main" class="relative shrink-0 px-4 sm:px-6 pb-4 pt-2">
        <Transition name="pop">
          <button
            v-if="!stickToBottom && messages.length > 0"
            type="button"
            @click="scrollToBottom(true)"
            class="absolute -top-11 left-1/2 -translate-x-1/2 inline-flex items-center gap-1 rounded-full border border-border bg-white px-3 py-1.5 text-xs text-gray-600 shadow-elevated hover:text-gray-900"
          >
            <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 14l-7 7m0 0l-7-7m7 7V3" />
            </svg>
            Latest
          </button>
        </Transition>
        <div class="max-w-3xl mx-auto">
          <ChatComposer
            ref="composer"
            v-model="draft"
            :streaming="streaming"
            :placeholder="placeholder"
            :blocked-reason="blockedReason"
            :provider="provider"
            :model="model"
            :personal-only="personalOnly"
            @update:provider="emit('update:provider', $event)"
            @update:model="emit('update:model', $event)"
            @send="send()"
            @stop="emit('stop')"
          >
            <template #tools><slot name="tools" /></template>
          </ChatComposer>
          <p class="mt-1.5 text-center text-[11px] text-gray-400">
            <kbd class="px-1 py-0.5 bg-surface-tertiary rounded text-[10px] font-mono">Enter</kbd> to send ·
            <kbd class="px-1 py-0.5 bg-surface-tertiary rounded text-[10px] font-mono">Shift + Enter</kbd> for a new line
          </p>
        </div>
      </div>
    </section>
  </div>
</template>
