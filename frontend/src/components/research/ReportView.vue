<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref } from 'vue'
import { downloadReport, type ResearchReport } from '../../api/deepResearch'
import { errorMessage, useToastStore } from '../../stores/toast'
import MarkdownContent from '../chat/MarkdownContent.vue'
import CitationPopover from '../chat/CitationPopover.vue'
import BaseButton from '../ui/BaseButton.vue'
import ConfirmDialog from '../ui/ConfirmDialog.vue'
import ReportToc from './ReportToc.vue'
import ReportSources from './ReportSources.vue'
import { pluralSources, slugFromTitle, sourcesLabel, stripReportHeader, toChatSources, wordCount } from './reportView'

const props = defineProps<{ report: ResearchReport }>()
const emit = defineEmits<{ delete: [] }>()

const toast = useToastStore()
const fullMarkdown = computed(() => props.report.report_md ?? '')
// The reader shows its own header, so the body drops the leading title and metadata line.
const markdown = computed(() => stripReportHeader(fullMarkdown.value))
const sources = computed(() => toChatSources(props.report.sources))
const title = computed(() => props.report.title || props.report.query)
const words = computed(() => props.report.stats.words ?? wordCount(fullMarkdown.value))
const date = computed(() => new Date(props.report.completed_at || props.report.created_at).toLocaleDateString())

const body = ref<HTMLElement | null>(null)
const sourcesPanel = ref<InstanceType<typeof ReportSources> | null>(null)
const drawerSources = ref<InstanceType<typeof ReportSources> | null>(null)
const popover = ref<InstanceType<typeof CitationPopover> | null>(null)
const drawer = ref<'toc' | 'sources' | null>(null)
const confirmDelete = ref(false)
const copied = ref(false)
let copyTimer: ReturnType<typeof setTimeout> | undefined
onBeforeUnmount(() => clearTimeout(copyTimer))

function onCiteHover(n: number | null, el: HTMLElement | null) {
  if (n === null || !el) popover.value?.hide()
  else popover.value?.show(n, el)
}

async function onCite(n: number) {
  popover.value?.hide()
  // Below lg the sources column lives in a drawer.
  if (window.matchMedia('(min-width: 1024px)').matches) {
    sourcesPanel.value?.focus(n)
    return
  }
  drawer.value = 'sources'
  await nextTick()
  drawerSources.value?.focus(n)
}

async function download() {
  try {
    await downloadReport(props.report.id, `${slugFromTitle(title.value)}.md`)
  } catch (err) {
    toast.error('Download failed', errorMessage(err))
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(fullMarkdown.value)
    copied.value = true
    toast.success('Copied')
    clearTimeout(copyTimer)
    copyTimer = setTimeout(() => (copied.value = false), 1500)
  } catch {
    toast.error('Could not copy', 'Clipboard is unavailable')
  }
}

function onConfirmDelete() {
  confirmDelete.value = false
  emit('delete')
}
</script>

<template>
  <div class="max-w-7xl mx-auto px-4 sm:px-6 py-6 sm:py-8 lg:grid lg:grid-cols-[minmax(0,1fr)_16rem] lg:gap-8 2xl:grid-cols-[13rem_minmax(0,1fr)_17rem]">
    <!-- TOC (lg+) -->
    <aside class="hidden 2xl:block">
      <div class="sticky top-6 max-h-[calc(100dvh-7rem)] overflow-y-auto scrollbar-thin">
        <ReportToc :markdown="markdown" :container="body" />
      </div>
    </aside>

    <article class="min-w-0 max-w-3xl animate-msg-in">
      <header class="pb-4 border-b border-border">
        <h1 class="text-2xl font-semibold text-gray-900 break-words">{{ title }}</h1>
        <p class="mt-1.5 text-sm text-gray-500">
          {{ words.toLocaleString() }} words · {{ pluralSources(report.sources.length) }} ·
          {{ date }} · {{ sourcesLabel(report.sources_mode) }}
        </p>
        <p v-if="report.stats.capped" class="mt-2 inline-flex rounded-full bg-amber-50 border border-amber-200 px-2.5 py-0.5 text-xs text-amber-800">
          Stopped early at a safety limit
        </p>
        <div class="mt-3 flex flex-wrap items-center gap-2">
          <BaseButton variant="secondary" size="sm" @click="download">Download .md</BaseButton>
          <BaseButton variant="secondary" size="sm" @click="copy">{{ copied ? 'Copied' : 'Copy' }}</BaseButton>
          <BaseButton variant="secondary" size="sm" class="!text-red-600" @click="confirmDelete = true">Delete</BaseButton>
          <span class="flex-1" />
          <BaseButton variant="ghost" size="sm" class="2xl:hidden" @click="drawer = 'toc'">Contents</BaseButton>
          <BaseButton variant="ghost" size="sm" class="lg:hidden" @click="drawer = 'sources'">Sources</BaseButton>
        </div>
      </header>

      <div ref="body" class="pt-5">
        <MarkdownContent :content="markdown" :source-count="sources.length" no-images @cite="onCite" @cite-hover="onCiteHover" />
      </div>
    </article>

    <!-- Sources (lg+) -->
    <aside class="hidden lg:block">
      <div class="sticky top-6 max-h-[calc(100dvh-7rem)] overflow-y-auto scrollbar-thin pr-1">
        <ReportSources ref="sourcesPanel" :sources="sources" />
      </div>
    </aside>

    <!-- Drawers (below lg) -->
    <Teleport to="body">
      <Transition name="fade">
        <div v-if="drawer" class="2xl:hidden fixed inset-0 z-40 bg-black/20 backdrop-blur-sm" @click="drawer = null" />
      </Transition>
      <Transition name="drawer">
        <div
          v-if="drawer"
          class="2xl:hidden fixed inset-y-0 right-0 z-50 w-[min(20rem,90vw)] bg-white border-l border-border shadow-elevated flex flex-col pt-14"
        >
          <div class="flex items-center justify-between px-4 py-2 border-b border-border">
            <span class="text-sm font-semibold text-gray-900">{{ drawer === 'toc' ? 'Contents' : 'Sources' }}</span>
            <button
              type="button"
              class="p-1.5 rounded-lg text-gray-500 hover:text-gray-800 hover:bg-surface-tertiary"
              aria-label="Close"
              @click="drawer = null"
            >
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
              </svg>
            </button>
          </div>
          <div class="flex-1 overflow-y-auto scrollbar-thin p-3" @click="drawer === 'toc' && (drawer = null)">
            <ReportToc v-if="drawer === 'toc'" :markdown="markdown" :container="body" />
            <ReportSources v-else ref="drawerSources" :sources="sources" />
          </div>
        </div>
      </Transition>
    </Teleport>

    <CitationPopover ref="popover" :sources="sources" />

    <ConfirmDialog
      :open="confirmDelete"
      title="Delete this report?"
      description="The report and its sources will be removed permanently."
      @close="confirmDelete = false"
      @confirm="onConfirmDelete"
    />
  </div>
</template>
