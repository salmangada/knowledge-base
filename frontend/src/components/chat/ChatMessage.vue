<script setup lang="ts">
import { computed, ref } from 'vue'
import MarkdownContent from './MarkdownContent.vue'
import ThinkingSteps from './ThinkingSteps.vue'
import SourceList from './SourceList.vue'
import { splitFollowups } from './markdown'
import type { ChatSource, UIMessage } from './types'

const props = defineProps<{
  message: UIMessage
  streaming?: boolean
  /** Only the latest answer offers follow-up suggestions. */
  isLast?: boolean
}>()

const emit = defineEmits<{ followup: [text: string] }>()

const isUser = computed(() => props.message.role === 'user')
const split = computed(() => splitFollowups(props.message.content))
const sources = computed(() => props.message.sources ?? [])
const copied = ref(false)
const sourceList = ref<InstanceType<typeof SourceList> | null>(null)

const showSkeleton = computed(
  () => props.streaming && !props.message.content && !(props.message.steps?.length)
)

// Citation hover preview
const hover = ref<{ source: ChatSource; top: number; left: number } | null>(null)
function onCiteHover(n: number | null, el: HTMLElement | null) {
  if (n === null || !el) {
    hover.value = null
    return
  }
  const source = sources.value.find((s) => s.n === n)
  if (!source) return
  const rect = el.getBoundingClientRect()
  const width = 320
  const left = Math.min(Math.max(8, rect.left + rect.width / 2 - width / 2), window.innerWidth - width - 8)
  hover.value = { source, top: rect.bottom + 8, left }
}

function onCite(n: number) {
  const source = sources.value.find((s) => s.n === n)
  if (source?.url) {
    window.open(source.url, '_blank', 'noopener,noreferrer')
    return
  }
  sourceList.value?.focus(n)
}

async function copyAnswer() {
  try {
    await navigator.clipboard.writeText(split.value.body)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch {
    // clipboard unavailable
  }
}
</script>

<template>
  <!-- User message -->
  <div v-if="isUser" class="flex justify-end animate-msg-in">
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

      <SourceList v-if="sources.length && (message.content || !streaming)" ref="sourceList" :sources="sources" />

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

      <!-- Actions -->
      <div v-if="!streaming && split.body" class="mt-2 flex items-center gap-1 text-gray-400">
        <button
          type="button"
          @click="copyAnswer"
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
      </div>
    </div>

    <!-- Citation preview -->
    <Teleport to="body">
      <Transition name="pop">
        <div
          v-if="hover"
          class="fixed z-[60] w-80 rounded-xl border border-border bg-white p-3 shadow-elevated pointer-events-none"
          :style="{ top: `${hover.top}px`, left: `${hover.left}px` }"
        >
          <div class="flex items-center gap-2">
            <span
              class="w-5 h-5 rounded-md flex items-center justify-center text-[10px] font-bold shrink-0"
              :class="hover.source.kind === 'web' ? 'bg-sky-100 text-sky-700' : 'bg-primary-100 text-primary-700'"
            >
              {{ hover.source.n }}
            </span>
            <span class="text-xs font-semibold text-gray-900 truncate">{{ hover.source.title }}</span>
          </div>
          <div v-if="hover.source.subtitle" class="text-[11px] text-gray-400 mt-0.5 truncate">{{ hover.source.subtitle }}</div>
          <p class="text-xs text-gray-600 mt-1.5 line-clamp-4 leading-relaxed">{{ hover.source.snippet }}</p>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
