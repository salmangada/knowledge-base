<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import * as pdfjs from 'pdfjs-dist/legacy/build/pdf.mjs'
import PdfWorker from 'pdfjs-dist/legacy/build/pdf.worker.mjs?worker'
import type { PDFDocumentProxy, RenderTask } from 'pdfjs-dist'
import { bestPage, passageItems, passagePages } from './citation'
import BaseSpinner from './ui/BaseSpinner.vue'

const props = defineProps<{
  documentId: string
  /** Page to open first. */
  page?: number
  /** Text to highlight on the page it is on. */
  passage?: string
}>()

interface TextItem {
  str: string
  transform: number[]
  width: number
  height: number
}

const ASSETS = import.meta.env.DEV ? '/node_modules/pdfjs-dist/' : '/pdfjs/'

const root = ref<HTMLElement | null>(null)
const canvas = ref<HTMLCanvasElement | null>(null)
const pdf = shallowRef<PDFDocumentProxy | null>(null)
const pageNumber = ref(1)
const loading = ref(true)
const error = ref('')
const marks = ref<{ left: number; top: number; width: number; height: number }[]>([])

const port = new PdfWorker()
const task = pdfjs.getDocument({
  url: `/api/v1/documents/${props.documentId}/file`,
  httpHeaders: { Authorization: `Bearer ${localStorage.getItem('token')}` },
  worker: pdfjs.PDFWorker.create({ port }),
  cMapUrl: `${ASSETS}cmaps/`,
  standardFontDataUrl: `${ASSETS}standard_fonts/`,
  wasmUrl: `${ASSETS}wasm/`,
})
let rendering: RenderTask | null = null
let closed = false

async function textItems(n: number): Promise<TextItem[]> {
  const content = await (await pdf.value!.getPage(n)).getTextContent()
  return content.items.filter((i) => 'str' in i) as TextItem[]
}

/** The page that has most of the passage, starting from the cited one. */
async function firstPage(): Promise<number> {
  const last = pdf.value!.numPages
  const cited = Math.min(Math.max(1, props.page ?? 1), last)
  if (!props.page || !props.passage) return cited
  const pages = []
  for (const page of passagePages(cited, props.passage)) {
    if (page > last) continue
    const items = await textItems(page)
    const found = passageItems(items.map((i) => i.str), props.passage)
    pages.push({ page, matched: [...found].reduce((n, i) => n + items[i].str.length, 0) })
  }
  return bestPage(pages)
}

async function show(n: number) {
  pageNumber.value = n
  marks.value = []
  rendering?.cancel()
  const page = await pdf.value!.getPage(n)
  if (closed || pageNumber.value !== n || !canvas.value || !root.value) return

  const scale = root.value.clientWidth / page.getViewport({ scale: 1 }).width
  const viewport = page.getViewport({ scale })
  const density = window.devicePixelRatio || 1
  const el = canvas.value
  el.width = Math.floor(viewport.width * density)
  el.height = Math.floor(viewport.height * density)
  el.style.height = `${viewport.height}px`
  rendering = page.render({ canvas: el, viewport, transform: density === 1 ? undefined : [density, 0, 0, density, 0, 0] })
  try {
    await rendering.promise
  } catch (err) {
    if ((err as Error).name === 'RenderingCancelledException') return
    throw err
  }

  if (!props.passage) return
  const items = await textItems(n)
  if (closed || pageNumber.value !== n) return
  marks.value = [...passageItems(items.map((i) => i.str), props.passage)].map((i) => {
    const { transform: t, width, height } = items[i]
    const [x1, y1] = viewport.convertToViewportPoint(t[4], t[5] - height * 0.2)
    const [x2, y2] = viewport.convertToViewportPoint(t[4] + width, t[5] + height)
    return { left: Math.min(x1, x2), top: Math.min(y1, y2), width: Math.abs(x2 - x1), height: Math.abs(y2 - y1) }
  })
  await nextTick()
  root.value?.querySelector('[data-mark]')?.scrollIntoView({ block: 'center' })
}

function fail(err: unknown) {
  if (closed) return
  console.error('Failed to show the PDF:', err)
  const { name, status } = err as { name?: string; status?: number }
  error.value =
    name === 'PasswordException'
      ? 'This PDF is protected by a password. Its text is in Chunks.'
      : status === 404
        ? 'The original file is no longer stored. Its text is in Chunks.'
        : 'Could not open the original file. Its text is in Chunks.'
}

function goTo(n: number) {
  show(n).catch(fail)
}

onMounted(async () => {
  try {
    pdf.value = await task.promise
    if (closed) return
    const first = await firstPage()
    loading.value = false
    await nextTick() // the page is measured once it is visible
    await show(first)
  } catch (err) {
    fail(err)
  } finally {
    loading.value = false
  }
})

onBeforeUnmount(() => {
  closed = true
  rendering?.cancel()
  void task.destroy().finally(() => port.terminate())
})
</script>

<template>
  <div>
    <div v-if="loading" class="flex flex-col items-center justify-center gap-3 py-24">
      <BaseSpinner size="lg" />
      <p class="text-sm text-gray-500">Opening the original…</p>
    </div>
    <p v-if="error" class="py-24 text-center text-sm text-red-600">{{ error }}</p>
    <div v-show="!loading && !error" ref="root" class="relative">
      <canvas ref="canvas" class="block w-full" />
      <div
        v-for="(m, i) in marks"
        :key="i"
        data-mark
        class="pointer-events-none absolute rounded-sm bg-amber-200 mix-blend-multiply"
        :style="{ left: `${m.left}px`, top: `${m.top}px`, width: `${m.width}px`, height: `${m.height}px` }"
      />
    </div>
    <div
      v-if="pdf && !error"
      class="sticky bottom-0 flex items-center gap-1 border-t border-border bg-white/95 px-4 py-2.5 text-xs text-gray-600"
    >
      <span>Page {{ pageNumber }} of {{ pdf.numPages }}</span>
      <button
        type="button"
        :disabled="pageNumber <= 1"
        @click="goTo(pageNumber - 1)"
        class="ml-auto rounded-md border border-border px-2.5 py-1 hover:bg-surface-tertiary disabled:cursor-not-allowed disabled:opacity-40"
      >
        Previous
      </button>
      <button
        type="button"
        :disabled="pageNumber >= pdf.numPages"
        @click="goTo(pageNumber + 1)"
        class="rounded-md border border-border px-2.5 py-1 hover:bg-surface-tertiary disabled:cursor-not-allowed disabled:opacity-40"
      >
        Next
      </button>
    </div>
  </div>
</template>
