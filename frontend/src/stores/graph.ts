import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as graphApi from '../api/graph'
import { deleteDocument } from '../api/documents'
import { errorMessage } from './toast'
import type { UploadItem } from './documents'
import type { GraphDatabase, GraphSchema, GraphSection, GraphTemplate, SearchAnswer, SectionFile } from '../types/graph'

export const FILES_PER_PAGE = 50
// While files are being read the list refreshes this often, slower over time.
const POLL_MIN_MS = 2500
const POLL_MAX_MS = 15000

const isActive = (f: SectionFile) => f.status === 'pending' || f.status === 'processing'

let uploadSeq = 0

export const useGraphStore = defineStore('graph', () => {
  const sections = ref<GraphSection[]>([])
  const database = ref<GraphDatabase | null>(null)
  const templates = ref<GraphTemplate[]>([])

  // ---- Sections ----
  async function fetchSections() {
    const { data } = await graphApi.listSections()
    sections.value = data.sections ?? []
    database.value = data.database
  }

  async function fetchTemplates() {
    if (templates.value.length) return
    const { data } = await graphApi.listTemplates()
    templates.value = data.templates
  }

  /** Puts a section's latest version in the list. */
  function keep(section: GraphSection): GraphSection {
    const i = sections.value.findIndex((s) => s.id === section.id)
    if (i === -1) sections.value.push(section)
    else sections.value[i] = section
    return section
  }

  const createSection = async (data: Parameters<typeof graphApi.createSection>[0]) =>
    keep((await graphApi.createSection(data)).data)
  const updateSection = async (id: string, data: Parameters<typeof graphApi.updateSection>[1]) =>
    keep((await graphApi.updateSection(id, data)).data)
  const saveSchema = async (id: string, schema: GraphSchema) =>
    keep((await graphApi.updateSchema(id, schema)).data)
  const refreshSection = async (id: string) => keep((await graphApi.getSection(id)).data)

  async function deleteSection(id: string) {
    await graphApi.deleteSection(id)
    if (openId.value === id) close()
    sections.value = sections.value.filter((s) => s.id !== id)
  }

  // ---- The open section and its files ----
  const openId = ref('')
  const section = computed(() => sections.value.find((s) => s.id === openId.value) ?? null)
  const files = ref<SectionFile[]>([])
  const totalFiles = ref(0)
  const page = ref(1)
  const uploads = ref<UploadItem[]>([])
  // The section page as last seen, with its filter and page: links go back to it.
  const lastSeen = ref({ sectionId: '', path: '' })
  // The last answer of each section's search, so that Back does not ask again.
  const searches = ref<Record<string, { query: string; everywhere: boolean; answer: SearchAnswer }>>({})
  const hasActiveFiles = computed(() => files.value.some(isActive))

  async function open(id: string) {
    close()
    openId.value = id
    await Promise.all([refreshSection(id), fetchFiles()])
  }

  function close() {
    stopPolling()
    openId.value = ''
    files.value = []
    totalFiles.value = 0
    page.value = 1
    uploads.value = []
  }

  async function fetchFiles(toPage = page.value) {
    const id = openId.value
    if (!id) return
    const { data } = await graphApi.listFiles(id, toPage, FILES_PER_PAGE)
    if (openId.value !== id) return // another section was opened meanwhile
    files.value = data.documents ?? []
    totalFiles.value = data.total
    page.value = toPage
    if (hasActiveFiles.value) startPolling()
  }

  // One timer at a time; each round refreshes the files and the counts.
  let timer: ReturnType<typeof setTimeout> | undefined
  let delay = POLL_MIN_MS
  let polling = false
  let loop = 0 // a round that was under way when polling stopped must not go on

  function startPolling() {
    if (polling) return
    polling = true
    delay = POLL_MIN_MS
    const mine = ++loop
    timer = setTimeout(() => tick(mine), delay)
  }

  async function tick(mine: number) {
    await Promise.all([fetchFiles(), refreshSection(openId.value)]).catch(() => {})
    if (!polling || mine !== loop) return
    if (!hasActiveFiles.value) return stopPolling()
    delay = Math.min(Math.round(delay * 1.5), POLL_MAX_MS)
    timer = setTimeout(() => tick(mine), delay)
  }

  function stopPolling() {
    polling = false
    clearTimeout(timer)
  }

  async function uploadFiles(list: File[]) {
    const id = openId.value
    const items = list.map((f) => {
      uploads.value.push({ id: ++uploadSeq, name: f.name, size: f.size, progress: 0, status: 'uploading' })
      return uploads.value[uploads.value.length - 1]
    })
    for (const [i, file] of list.entries()) {
      const item = items[i]
      try {
        await graphApi.uploadFile(id, file, (p) => (item.progress = p))
        item.progress = 1
        item.status = 'done'
        setTimeout(() => dismissUpload(item.id), 1800)
      } catch (err) {
        item.status = 'error'
        item.error = errorMessage(err, 'Upload failed')
      }
    }
    if (openId.value === id) await refresh()
  }

  function dismissUpload(id: number) {
    uploads.value = uploads.value.filter((u) => u.id !== id)
  }

  async function addText(title: string, text: string) {
    await graphApi.addText(openId.value, title, text)
    await refresh()
  }

  async function removeFile(id: string) {
    await deleteDocument(id)
    if (files.value.length === 1 && page.value > 1) page.value--
    await refresh()
  }

  async function readAgain(): Promise<number> {
    const { data } = await graphApi.extractAgain(openId.value)
    await refresh()
    return data.started
  }

  /** Loads the open section's files and counts again. A failure leaves them as they are. */
  async function refresh() {
    if (!openId.value) return
    await Promise.all([fetchFiles(), refreshSection(openId.value)]).catch((err) =>
      console.error('Failed to refresh the section:', err)
    )
  }

  function reset() {
    close()
    sections.value = []
    database.value = null
    templates.value = []
    lastSeen.value = { sectionId: '', path: '' }
    searches.value = {}
  }

  return {
    sections, database, templates, section, files, totalFiles, page, uploads, lastSeen, searches, hasActiveFiles,
    fetchSections, fetchTemplates, createSection, updateSection, saveSchema, refreshSection, deleteSection,
    open, close, fetchFiles, uploadFiles, dismissUpload, addText, removeFile, readAgain, refresh, reset,
  }
})
