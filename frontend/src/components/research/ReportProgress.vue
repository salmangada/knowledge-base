<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import type { ResearchReport } from '../../api/deepResearch'
import { LOAD_FAILED, LOST_CONNECTION } from '../../stores/deepResearch'
import MarkdownContent from '../chat/MarkdownContent.vue'
import CitationPopover from '../chat/CitationPopover.vue'
import { hostname } from '../chat/types'
import BaseButton from '../ui/BaseButton.vue'
import BaseSpinner from '../ui/BaseSpinner.vue'
import ConfirmDialog from '../ui/ConfirmDialog.vue'
import { introDisplay, type LiveReport } from './reportState'
import {
  effectiveLive,
  elapsedLabel,
  formatElapsed,
  isActiveState,
  isReplaying,
  maxSourceId,
  planningLabel,
  safeUrl,
  sectionLabel,
  sourcesLabel,
  statsLine,
  toChatSources,
} from './reportView'

const props = defineProps<{ report: ResearchReport; live: LiveReport }>()
const emit = defineEmits<{ cancel: []; reconnect: []; delete: [] }>()

const view = computed(() => effectiveLive(props.report, props.live))
const lost = computed(() => !view.value.done && view.value.error === LOST_CONNECTION)
const replaying = computed(() => isReplaying(props.report, props.live))
const loadFailed = computed(() => view.value.done && view.value.status === 'completed' && view.value.error === LOAD_FAILED)
const failed = computed(() => view.value.done && view.value.status !== 'completed')
const cancelled = computed(() => view.value.status === 'cancelled')
const banner = computed(() => (cancelled.value ? 'Research was cancelled' : view.value.error || 'Research failed'))
const title = computed(() => view.value.title || props.report.title || props.report.query)
const intro = computed(() => introDisplay(view.value.intro))
const sourceCount = computed(() => maxSourceId(view.value.sources))
const chatSources = computed(() => toChatSources([...view.value.sources.values()].sort((a, b) => a.id - b.id)))

// Elapsed timer: ticks each second until the run ends.
const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | undefined
function stopTimer() {
  if (timer) clearInterval(timer)
  timer = undefined
}
watch(
  () => view.value.done,
  (done) => {
    stopTimer()
    if (!done) {
      now.value = Date.now()
      timer = setInterval(() => (now.value = Date.now()), 1000)
    }
  },
  { immediate: true }
)
onBeforeUnmount(stopTimer)

const elapsed = computed(() => elapsedLabel(props.report, view.value.stats, !view.value.done, now.value))

const confirmDelete = ref(false)
function onConfirmDelete() {
  confirmDelete.value = false
  emit('delete')
}

const expanded = reactive(new Set<number>())
function toggle(index: number) {
  if (expanded.has(index)) expanded.delete(index)
  else expanded.add(index)
}

function chips(ids: number[]) {
  return ids.flatMap((id) => {
    const s = view.value.sources.get(id)
    return s ? [s] : []
  })
}
function host(url?: string) {
  return url ? hostname(url) : ''
}
function hideImg(e: Event) {
  ;(e.target as HTMLElement).style.display = 'none'
}

const popover = ref<InstanceType<typeof CitationPopover> | null>(null)
function onCiteHover(n: number | null, el: HTMLElement | null) {
  if (n === null || !el) popover.value?.hide()
  else popover.value?.show(n, el)
}
function onCite(n: number) {
  const url = safeUrl(view.value.sources.get(n)?.url)
  if (url) window.open(url, '_blank', 'noopener,noreferrer')
}
</script>

<template>
  <div class="max-w-3xl mx-auto px-4 sm:px-6 py-6 sm:py-8 space-y-5">
    <!-- Header -->
    <header class="flex items-start gap-3 animate-msg-in">
      <div class="min-w-0 flex-1">
        <h2 class="text-lg font-semibold text-gray-900 break-words">{{ title }}</h2>
        <p class="mt-1 text-sm text-gray-500">
          <span class="capitalize">{{ report.preset }}</span> · {{ sourcesLabel(report.sources_mode) }}
          <template v-if="elapsed"> · <span class="font-mono tabular-nums">{{ elapsed }}</span> {{ view.done ? 'total' : 'elapsed' }}</template>
        </p>
      </div>
      <BaseButton v-if="!view.done" variant="secondary" size="sm" @click="emit('cancel')">Cancel</BaseButton>
      <BaseButton v-else-if="failed" variant="secondary" size="sm" class="!text-red-600" @click="confirmDelete = true">Delete</BaseButton>
    </header>

    <!-- Failed / cancelled -->
    <div
      v-if="failed"
      role="alert"
      :class="[
        'rounded-xl border px-4 py-3 text-sm animate-msg-in',
        cancelled ? 'border-border bg-surface-secondary text-gray-700' : 'border-red-200 bg-red-50 text-red-700',
      ]"
    >
      {{ banner }}
    </div>

    <!-- Finished, but the final report could not be loaded -->
    <div
      v-if="loadFailed"
      role="alert"
      class="flex items-center gap-3 rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700 animate-msg-in"
    >
      <span class="flex-1">The report finished, but it could not be loaded.</span>
      <BaseButton variant="secondary" size="sm" @click="emit('reconnect')">Retry</BaseButton>
    </div>

    <!-- Lost connection (non-fatal) -->
    <div
      v-if="lost"
      role="status"
      class="flex items-center gap-3 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800 animate-msg-in"
    >
      <span class="flex-1">{{ view.error }}. The run may still be going.</span>
      <BaseButton variant="secondary" size="sm" @click="emit('reconnect')">Reconnect</BaseButton>
    </div>

    <div v-if="replaying" class="flex items-center justify-center gap-2 pt-12 text-sm text-gray-500">
      <BaseSpinner size="sm" /> Loading run…
    </div>

    <!-- Plan -->
    <p v-else-if="view.sections.length" class="text-xs font-medium text-gray-500 animate-msg-in">
      Planned {{ view.sections.length }} section{{ view.sections.length === 1 ? '' : 's' }}
    </p>
    <div v-else-if="!view.done" class="flex items-center gap-2 text-sm text-gray-500">
      <span class="w-1.5 h-1.5 rounded-full bg-primary-600 animate-pulse-ring" />
      <span class="shimmer-text font-medium">{{ planningLabel(view.status) }}</span>
    </div>

    <!-- Sections -->
    <ol v-if="!replaying" class="space-y-2.5">
      <li
        v-for="sec in view.sections"
        :key="sec.index"
        class="animate-source-in rounded-xl border border-border bg-white overflow-hidden"
      >
        <component
          :is="sec.state === 'done' && sec.markdown ? 'button' : 'div'"
          :type="sec.state === 'done' && sec.markdown ? 'button' : undefined"
          :aria-expanded="sec.state === 'done' && sec.markdown ? expanded.has(sec.index) : undefined"
          class="w-full flex items-center gap-3 px-3.5 py-3 text-left"
          :class="sec.state === 'done' && sec.markdown ? 'hover:bg-surface-secondary cursor-pointer' : ''"
          @click="sec.state === 'done' && sec.markdown && toggle(sec.index)"
        >
          <span
            :class="[
              'shrink-0 w-7 h-7 rounded-full flex items-center justify-center text-xs font-bold transition-colors',
              sec.state === 'done' && 'bg-primary-600 text-white',
              sec.state === 'failed' && 'bg-red-100 text-red-600',
              (sec.state === 'queued' || sec.state === 'stopped') && 'bg-surface-tertiary text-gray-400',
              isActiveState(sec.state) && 'bg-primary-50 text-primary-700 animate-pulse-ring',
            ]"
          >
            <svg v-if="sec.state === 'done'" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
            </svg>
            <template v-else>{{ sec.index + 1 }}</template>
          </span>
          <span class="min-w-0 flex-1">
            <span class="block text-sm font-medium text-gray-900 break-words">{{ sec.heading }}</span>
            <span
              :class="[
                'block text-xs mt-0.5',
                isActiveState(sec.state) ? 'shimmer-text font-medium' : sec.state === 'failed' ? 'text-red-600' : 'text-gray-500',
              ]"
            >
              {{ sectionLabel(sec) }}
            </span>
          </span>
          <svg
            v-if="sec.state === 'done' && sec.markdown"
            :class="['w-4 h-4 text-gray-400 shrink-0 chevron-rotate', expanded.has(sec.index) && 'open']"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
          >
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
          </svg>
        </component>

        <!-- Source chips -->
        <div v-if="chips(sec.sourceIds).length" class="flex flex-wrap gap-1.5 px-3.5 pb-3 -mt-0.5 pl-[3.25rem]">
          <component
            :is="safeUrl(s.url) ? 'a' : 'span'"
            v-for="s in chips(sec.sourceIds)"
            :key="s.id"
            :href="safeUrl(s.url)"
            :target="safeUrl(s.url) ? '_blank' : undefined"
            :rel="safeUrl(s.url) ? 'noopener noreferrer' : undefined"
            :title="s.title"
            class="animate-source-in inline-flex items-center gap-1.5 max-w-[11rem] rounded-full border border-border bg-surface-secondary pl-1.5 pr-2.5 py-0.5 text-[11px] text-gray-600 hover:border-primary-300"
          >
            <img
              v-if="s.kind === 'web' && host(s.url)"
              :src="`https://www.google.com/s2/favicons?domain=${encodeURIComponent(host(s.url))}&sz=32`"
              alt=""
              width="14"
              height="14"
              loading="lazy"
              class="w-3.5 h-3.5 rounded-sm shrink-0"
              @error="hideImg"
            />
            <svg v-else class="w-3.5 h-3.5 text-primary-600 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
            </svg>
            <span class="truncate">{{ s.kind === 'web' ? host(s.url) || s.title : s.title || s.kb_name }}</span>
          </component>
        </div>

        <!-- Section preview -->
        <Transition name="slide-fade">
          <div v-if="sec.state === 'done' && sec.markdown && expanded.has(sec.index)" class="border-t border-border px-4 py-3">
            <MarkdownContent
              :content="sec.markdown"
              :source-count="sourceCount"
              no-images
              @cite="onCite"
              @cite-hover="onCiteHover"
            />
          </div>
        </Transition>
      </li>
    </ol>

    <!-- Introduction (streams during assembly) -->
    <section v-if="intro && !replaying" class="rounded-xl border border-primary-200 bg-primary-50/40 px-4 py-3 animate-source-in">
      <h3 class="text-[10px] font-semibold uppercase tracking-wider text-primary-700 mb-1.5">Introduction</h3>
      <MarkdownContent :content="intro" :source-count="sourceCount" :streaming="!view.done" no-images />
    </section>

    <!-- Counters -->
    <footer v-if="!replaying" class="text-xs text-gray-400 tabular-nums pt-1">{{ statsLine(view) }}</footer>

    <CitationPopover ref="popover" :sources="chatSources" />

    <ConfirmDialog
      :open="confirmDelete"
      title="Delete this report?"
      description="The report and its sources will be removed permanently."
      @close="confirmDelete = false"
      @confirm="onConfirmDelete"
    />
  </div>
</template>
