import { defineStore } from 'pinia'
import { ref, watch } from 'vue'
import {
  ApiBusyError,
  cancelReport,
  createReport,
  deleteReport,
  getReport,
  listReports,
  isTerminalEvent,
  streamReportEvents,
  type Preset,
  type ResearchReport,
  type SourcesMode,
} from '../api/deepResearch'
import { applyEvent, initialLiveReport, type LiveReport } from '../components/research/reportState'
import { errorMessage, useToastStore } from './toast'

export const LOAD_FAILED = 'Could not load the finished report'
export const LOST_CONNECTION = 'Lost connection to the research run'
const KEY_MODE = 'kb.research.mode'
const KEY_PRESET = 'kb.research.preset'
const KEY_SOURCES = 'kb.research.sourcesMode'
const KEY_KBS = 'kb.research.kbIds'
const POLL_MS = 10_000
const isActiveStatus = (s: string) => s === 'queued' || s === 'running'

function read<T>(key: string, fallback: T, valid: (v: unknown) => boolean): T {
  try {
    const raw = localStorage.getItem(key)
    if (raw === null) return fallback
    const v = JSON.parse(raw)
    return valid(v) ? (v as T) : fallback
  } catch {
    return fallback
  }
}

export const useDeepResearchStore = defineStore('deepResearch', () => {
  const reports = ref<ResearchReport[]>([])
  const current = ref<ResearchReport | null>(null)
  const live = ref<LiveReport>(initialLiveReport())
  const loading = ref(false)
  const mode = ref<'quick' | 'deep'>(read(KEY_MODE, 'quick', (v) => v === 'quick' || v === 'deep'))
  const preset = ref<Preset>(read(KEY_PRESET, 'standard', (v) => v === 'quick' || v === 'standard' || v === 'deep'))
  const sourcesMode = ref<SourcesMode>(read(KEY_SOURCES, 'web', (v) => v === 'web' || v === 'kb' || v === 'both'))
  const kbIds = ref<string[]>(read(KEY_KBS, [], (v) => Array.isArray(v) && v.every((x) => typeof x === 'string')))

  watch(mode, (v) => localStorage.setItem(KEY_MODE, JSON.stringify(v)))
  watch(preset, (v) => localStorage.setItem(KEY_PRESET, JSON.stringify(v)))
  // The user's own choice while no engine forces 'kb'; a forced value is never saved.
  let forcedFrom: SourcesMode | null = null
  watch(sourcesMode, (v) => {
    if (forcedFrom === null) localStorage.setItem(KEY_SOURCES, JSON.stringify(v))
  })

  /** Without a web engine only 'kb' works; the user's choice comes back once one is available. */
  function setWebAvailable(ok: boolean) {
    if (!ok && sourcesMode.value !== 'kb') {
      forcedFrom = sourcesMode.value
      sourcesMode.value = 'kb'
    } else if (ok && forcedFrom !== null) {
      const choice = forcedFrom
      forcedFrom = null
      sourcesMode.value = choice
    }
  }
  watch(kbIds, (v) => localStorage.setItem(KEY_KBS, JSON.stringify(v)), { deep: true })

  let stream: { close: () => void } | null = null
  let streamTok = 0 // identifies the live stream; callbacks from older streams are ignored
  let openSeq = 0 // identifies the latest open() call

  async function fetchReports(quiet = false) {
    try {
      reports.value = await listReports()
    } catch (err) {
      if (!quiet) useToastStore().error('Could not load research reports', errorMessage(err))
    }
    syncPolling()
  }

  // While the reports list is on screen, refresh it every 10s as long as any
  // listed report is queued or running, so its status dot settles.
  let polling = false
  let pollTimer: ReturnType<typeof setInterval> | undefined
  function syncPolling() {
    const want = polling && reports.value.some((r) => isActiveStatus(r.status))
    if (want && !pollTimer) {
      pollTimer = setInterval(() => void fetchReports(true), POLL_MS)
    } else if (!want && pollTimer) {
      clearInterval(pollTimer)
      pollTimer = undefined
    }
  }
  function startPolling() {
    polling = true
    syncPolling()
  }
  function stopPolling() {
    polling = false
    syncPolling()
  }

  /** Forgets selected knowledge bases that no longer exist (they'd fail validation). */
  function pruneKbIds(known: string[]) {
    const ids = new Set(known)
    const next = kbIds.value.filter((id) => ids.has(id))
    if (next.length !== kbIds.value.length) kbIds.value = next
  }

  function closeStream() {
    streamTok++
    stream?.close()
    stream = null
  }

  /** Stops the live stream and cancels any open() still in flight. */
  function close() {
    openSeq++
    loading.value = false
    closeStream()
  }

  async function start(query: string, provider: string, model: string, searchProvider: string): Promise<string> {
    try {
      const rep = await createReport({
        query,
        preset: preset.value,
        sources_mode: sourcesMode.value,
        kb_ids: kbIds.value,
        search_provider: searchProvider,
        provider,
        model,
      })
      await fetchReports()
      return rep.id
    } catch (err) {
      if (err instanceof ApiBusyError) {
        useToastStore().info('A deep research run is already in progress')
        return err.reportId
      }
      throw err
    }
  }

  async function open(id: string) {
    const seq = ++openSeq
    closeStream()
    loading.value = true
    try {
      const rep = await getReport(id)
      if (seq !== openSeq) return
      closeStream()
      current.value = rep
      live.value = initialLiveReport()
      live.value.status = rep.status
      if (rep.status === 'failed' || rep.status === 'cancelled') {
        // Finished without a report_md: replay the event log once to rebuild the
        // partial sections. Its end is never "lost connection" (a run cut off by a
        // restart has no terminal event).
        const tok = streamTok
        stream = streamReportEvents(
          rep.id,
          () => live.value.lastSeq,
          (e) => {
            if (tok === streamTok) applyEvent(live.value, e)
          },
          () => {
            if (tok !== streamTok) return
            live.value.status = rep.status
            live.value.done = true
            if (rep.error && !live.value.error) live.value.error = rep.error
          },
          { replayOnly: true }
        )
      } else if (rep.status === 'queued' || rep.status === 'running') {
        const tok = streamTok
        // The stream replays from seq 1, rebuilding the same state a live viewer has.
        stream = streamReportEvents(
          rep.id,
          () => live.value.lastSeq,
          (e) => {
            if (tok !== streamTok) return
            applyEvent(live.value, e)
            if (isTerminalEvent(e)) void refreshAfterTerminal(rep.id, tok)
          },
          () => {
            if (tok !== streamTok || live.value.done) return
            void refreshAfterTerminal(rep.id, tok, true)
          }
        )
      }
    } finally {
      if (seq === openSeq) loading.value = false
    }
  }

  /** Re-fetches the finished report (for report_md) and refreshes the sidebar. */
  async function refreshAfterTerminal(id: string, tok: number, gaveUp = false) {
    try {
      const rep = await getReport(id)
      if (tok === streamTok && current.value?.id === id) {
        current.value = rep
        live.value.status = rep.status
        if (rep.status !== 'queued' && rep.status !== 'running') live.value.done = true
        if (rep.error && !live.value.error) live.value.error = rep.error
        if (gaveUp && !live.value.done) live.value.error = LOST_CONNECTION
      }
    } catch {
      if (tok === streamTok) {
        if (gaveUp && !live.value.done) live.value.error = LOST_CONNECTION
        else if (live.value.status === 'completed' && !live.value.error) live.value.error = LOAD_FAILED
      }
    }
    await fetchReports()
  }

  async function cancel() {
    if (!current.value) return
    try {
      await cancelReport(current.value.id)
    } catch (err) {
      useToastStore().error('Could not cancel', errorMessage(err))
    }
  }

  async function remove(id: string) {
    await deleteReport(id)
    if (current.value?.id === id) {
      close()
      current.value = null
      live.value = initialLiveReport()
    }
    await fetchReports()
  }

  /** Forgets the signed-out user's reports: closes streams and stops polling. */
  function reset() {
    close()
    stopPolling()
    reports.value = []
    current.value = null
    live.value = initialLiveReport()
  }

  return {
    reports,
    current,
    live,
    loading,
    mode,
    preset,
    sourcesMode,
    kbIds,
    fetchReports,
    startPolling,
    stopPolling,
    pruneKbIds,
    setWebAvailable,
    start,
    open,
    close,
    cancel,
    remove,
    reset,
  }
})
