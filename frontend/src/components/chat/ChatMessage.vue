<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import MarkdownContent from './MarkdownContent.vue'
import ThinkingSteps from './ThinkingSteps.vue'
import SourceList from './SourceList.vue'
import ToolUse from './ToolUse.vue'
import CitationPopover from './CitationPopover.vue'
import AnswerActions from './AnswerActions.vue'
import BaseButton from '../ui/BaseButton.vue'
import { splitFollowups } from './markdown'
import type { ChatSource, Rating, UIMessage } from './types'

const props = defineProps<{
  message: UIMessage
  streaming?: boolean
  /** Only the latest answer offers follow-up suggestions. */
  isLast?: boolean
  /** The last question can be edited, and its answer tried again. */
  canAskAgain?: boolean
}>()

const emit = defineEmits<{
  followup: [text: string]
  openSource: [source: ChatSource]
  /** Ask the last question again: as edited, or unchanged without text. */
  askAgain: [text?: string]
  rate: [rating: Rating | undefined, reason?: string]
}>()

const isUser = computed(() => props.message.role === 'user')
const split = computed(() => splitFollowups(props.message.content))
const sources = computed(() => props.message.sources ?? [])
const sourceList = ref<InstanceType<typeof SourceList> | null>(null)

const showSkeleton = computed(
  () => props.streaming && !props.message.content && !(props.message.steps?.length)
)

// "Not used" is only certain once the answer is finished.
const showToolUse = computed(() => {
  const calls = props.message.toolCalls
  return !!calls && !!props.message.content && (calls.length > 0 || !props.streaming)
})

// Citation hover preview
const popover = ref<InstanceType<typeof CitationPopover> | null>(null)
function onCiteHover(n: number | null, el: HTMLElement | null) {
  if (n === null || !el) popover.value?.hide()
  else popover.value?.show(n, el)
}

function onCite(n: number) {
  const source = sources.value.find((s) => s.n === n)
  if (source?.url) {
    window.open(source.url, '_blank', 'noopener,noreferrer')
    return
  }
  if (source?.documentId) {
    popover.value?.hide()
    emit('openSource', source)
    return
  }
  sourceList.value?.focus(n)
}

// Editing the question
const editing = ref(false)
const edited = ref('')
const editor = ref<HTMLTextAreaElement | null>(null)

async function edit() {
  edited.value = props.message.content
  editing.value = true
  await nextTick()
  editor.value?.focus()
}

function submitEdit() {
  const text = edited.value.trim()
  if (!text || !props.canAskAgain) return
  editing.value = false
  emit('askAgain', text)
}

function onEditorKey(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.stopPropagation()
    editing.value = false
  } else if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    submitEdit()
  }
}
</script>

<template>
  <!-- User message -->
  <div v-if="isUser && editing" class="flex justify-end">
    <div class="w-full sm:max-w-[75%] rounded-2xl border border-primary-300 bg-white p-3 shadow-card">
      <textarea
        ref="editor"
        v-model="edited"
        rows="3"
        aria-label="Edit your question"
        class="block w-full resize-y bg-transparent text-[0.9375rem] leading-relaxed text-gray-900 outline-none"
        @keydown="onEditorKey"
      />
      <div class="mt-2 flex items-center justify-end gap-2">
        <span class="mr-auto text-[11px] text-gray-400">Replaces this question and its answer</span>
        <BaseButton variant="ghost" size="sm" @click="editing = false">Cancel</BaseButton>
        <BaseButton size="sm" :disabled="!edited.trim() || !canAskAgain" @click="submitEdit">Ask</BaseButton>
      </div>
    </div>
  </div>

  <div v-else-if="isUser" class="flex items-end justify-end gap-1 animate-msg-in">
    <button
      v-if="canAskAgain"
      type="button"
      @click="edit"
      class="mb-1 shrink-0 rounded-lg p-1.5 text-gray-400 hover:bg-surface-tertiary hover:text-gray-700"
      title="Edit question"
      aria-label="Edit question"
    >
      <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M16.9 4.1a2.1 2.1 0 013 3L8 19l-4 1 1-4L16.9 4.1z" />
      </svg>
    </button>
    <div
      class="max-w-[85%] sm:max-w-[75%] rounded-2xl rounded-br-md bg-primary-600 text-white px-4 py-2.5 text-[0.9375rem] leading-relaxed whitespace-pre-wrap shadow-card"
    >
      {{ message.content }}
    </div>
  </div>

  <!-- Assistant message -->
  <div v-else class="flex gap-3 animate-msg-in">
    <div
      :class="[
        'shrink-0 w-8 h-8 rounded-xl flex items-center justify-center mt-0.5 shadow-card',
        'bg-gradient-to-br from-primary-500 to-primary-700 text-white',
        streaming && !message.content && 'animate-pulse-ring',
      ]"
    >
      <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9.813 15.904L9 18.75l-.813-2.846a4.5 4.5 0 00-3.09-3.09L2.25 12l2.846-.813a4.5 4.5 0 003.09-3.09L9 5.25l.813 2.846a4.5 4.5 0 003.09 3.09L15.75 12l-2.846.813a4.5 4.5 0 00-3.09 3.09zM18.259 8.715L18 9.75l-.259-1.035a3.375 3.375 0 00-2.455-2.456L14.25 6l1.036-.259a3.375 3.375 0 002.455-2.456L18 2.25l.259 1.035a3.375 3.375 0 002.456 2.456L21.75 6l-1.035.259a3.375 3.375 0 00-2.456 2.456z" />
      </svg>
    </div>

    <div class="min-w-0 flex-1 pt-0.5">
      <ThinkingSteps v-if="message.steps?.length" :steps="message.steps" :answering="!!message.content || !streaming" />

      <!-- Sources arrive before the answer: show them early so the wait feels purposeful -->
      <SourceList
        v-if="sources.length && !message.content && streaming"
        :sources="sources"
        class="!mt-0 mb-3"
        @open="emit('openSource', $event)"
      />

      <div v-if="showSkeleton" class="space-y-2.5 py-1.5">
        <div class="skeleton-line h-3 w-11/12" />
        <div class="skeleton-line h-3 w-4/5" />
        <div class="skeleton-line h-3 w-3/5" />
      </div>

      <MarkdownContent
        v-if="split.body"
        :content="split.body"
        :source-count="sources.length"
        :streaming="streaming"
        @cite="onCite"
        @cite-hover="onCiteHover"
      />

      <div
        v-if="message.error"
        class="mt-2 flex items-start gap-2 rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700"
      >
        <svg class="w-4 h-4 mt-0.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v3.75m9-.75a9 9 0 11-18 0 9 9 0 0118 0zm-9 3.75h.008v.008H12v-.008z" />
        </svg>
        <span>{{ message.error }}</span>
      </div>

      <p v-if="message.stopped && !streaming" class="mt-2 text-xs text-gray-400">Stopped before it finished.</p>

      <SourceList v-if="sources.length && (message.content || !streaming)" ref="sourceList" :sources="sources" @open="emit('openSource', $event)" />

      <ToolUse v-if="showToolUse" :calls="message.toolCalls!" />

      <!-- Follow-up suggestions -->
      <TransitionGroup
        v-if="isLast && !streaming && split.followups.length"
        tag="div"
        name="list-stagger"
        appear
        class="mt-4 flex flex-col items-start gap-1.5"
      >
        <button
          v-for="(q, i) in split.followups"
          :key="q"
          type="button"
          :style="{ transitionDelay: `${i * 60}ms` }"
          @click="emit('followup', q)"
          class="group inline-flex items-center gap-2 rounded-xl border border-border bg-white px-3 py-1.5 text-left text-sm text-gray-700 hover:border-primary-300 hover:bg-primary-50 hover:text-primary-800 transition-colors"
        >
          <svg class="w-3.5 h-3.5 text-primary-500 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 7l5 5m0 0l-5 5m5-5H6" />
          </svg>
          {{ q }}
        </button>
      </TransitionGroup>

      <AnswerActions
        v-if="!streaming && (split.body || canAskAgain)"
        :text="split.body"
        :rating="message.rating"
        :can-rate="!!message.savedId"
        :can-retry="canAskAgain"
        @retry="emit('askAgain')"
        @rate="(rating, reason) => emit('rate', rating, reason)"
      />
    </div>

    <CitationPopover ref="popover" :sources="sources" />
  </div>
</template>
