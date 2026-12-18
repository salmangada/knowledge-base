import { describe, expect, it } from 'vitest'
import { initialLiveReport } from './reportState'
import {
  canDeleteReport,
  effectiveLive,
  planningLabel,
  elapsedLabel,
  isReplaying,
  pluralSources,
  stripReportHeader,
  formatElapsed,
  maxSourceId,
  sectionLabel,
  slugFromTitle,
  sourcesLabel,
  statsLine,
  toChatSources,
} from './reportView'

describe('toChatSources', () => {
  it('maps id to n, kb to document, and subtitle to host or kb name', () => {
    const out = toChatSources([
      { id: 1, kind: 'web', title: 'A', url: 'https://www.example.com/x', snippet: 's', section: 0 },
      { id: 2, kind: 'kb', title: 'B', kb_name: 'Handbook', snippet: 't', section: 1 },
      { id: 3, kind: 'web', title: 'C', url: 'javascript:alert(1)', snippet: '', section: 1 },
    ])
    expect(out[0]).toMatchObject({ n: 1, kind: 'web', subtitle: 'example.com', url: 'https://www.example.com/x' })
    expect(out[1]).toMatchObject({ n: 2, kind: 'document', subtitle: 'Handbook' })
    expect(out[1].url).toBeUndefined()
    expect(out[2].url).toBeUndefined()
  })
})

describe('sectionLabel', () => {
  const base = { detail: '', sourceIds: [1, 2] }
  it('maps states', () => {
    expect(sectionLabel({ ...base, state: 'queued' })).toBe('Queued')
    expect(sectionLabel({ ...base, state: 'searching' })).toBe('Searching…')
    expect(sectionLabel({ ...base, state: 'reading', detail: 'Reading 4 pages' })).toBe('Reading 4 pages…')
    expect(sectionLabel({ ...base, state: 'noting' })).toBe('Taking notes…')
    expect(sectionLabel({ ...base, state: 'checking' })).toBe('Checking for gaps')
    expect(sectionLabel({ ...base, state: 'deepening' })).toBe('Digging deeper…')
    expect(sectionLabel({ ...base, state: 'writing' })).toBe('Writing…')
    expect(sectionLabel({ ...base, state: 'done', detail: '7 notes' })).toBe('✓ 7 notes · 2 sources')
    expect(sectionLabel({ ...base, state: 'done' })).toBe('✓ 2 sources')
    expect(sectionLabel({ ...base, state: 'failed' })).toBe('Failed')
  })
})

describe('formatElapsed', () => {
  it('formats mm:ss', () => {
    expect(formatElapsed(0)).toBe('00:00')
    expect(formatElapsed(65_900)).toBe('01:05')
    expect(formatElapsed(3_725_000)).toBe('62:05')
    expect(formatElapsed(-5)).toBe('00:00')
  })
})

describe('stripReportHeader', () => {
  it('removes the title and metadata blockquote only', () => {
    const md = '# T\n\n> q  ·  deep · Web · 2026\n\n## Alpha\n\ntext\n'
    expect(stripReportHeader(md)).toBe('## Alpha\n\ntext\n')
    expect(stripReportHeader('## Alpha\n\n> keep')).toBe('## Alpha\n\n> keep')
  })
})

describe('pluralSources', () => {
  it('singular and plural', () => {
    expect(pluralSources(1)).toBe('1 source')
    expect(pluralSources(0)).toBe('0 sources')
    expect(sectionLabel({ state: 'done', detail: '1 note', sourceIds: [1] })).toBe('✓ 1 note · 1 source')
    expect(statsLine({ sources: new Map([[1, {} as any]]), stats: {} })).toBe('1 source · 0 pages read · 0 searches')
  })
})

describe('slugFromTitle', () => {
  it('follows the backend rule', () => {
    expect(slugFromTitle('Hello, World! Go 1.22')).toBe('hello-world-go-1-22')
    expect(slugFromTitle('  ***  ')).toBe('research-report')
    expect(slugFromTitle('a'.repeat(80)).length).toBe(60)
  })
})

describe('labels and stats', () => {
  it('sourcesLabel', () => {
    expect(sourcesLabel('web')).toBe('Web')
    expect(sourcesLabel('kb')).toBe('Knowledge bases')
    expect(sourcesLabel('both')).toBe('Web + knowledge bases')
  })
  it('maxSourceId and statsLine', () => {
    const sources = new Map<number, any>([[2, {}], [5, {}]])
    expect(maxSourceId(sources)).toBe(5)
    expect(maxSourceId(new Map())).toBe(0)
    expect(statsLine({ sources, stats: { pages_read: 3, web_searches: 2, kb_searches: 1 } })).toBe(
      '2 sources · 3 pages read · 3 searches'
    )
  })
})


describe('effectiveLive', () => {
  const report: any = {
    id: 'r', status: 'failed', error: 'boom', title: '', stats: { pages_read: 2 },
    outline: { title: 'Plan', sections: [{ index: 0, heading: 'A', goal: '' }, { index: 1, heading: 'B', goal: '' }] },
    sources: [{ id: 1, kind: 'web', title: 't', snippet: '', section: 0 }],
  }
  it('rebuilds a finished report from the persisted outline', () => {
    const finished = initialLiveReport()
    finished.done = true
    const l = effectiveLive(report, finished)
    expect(l.done).toBe(true)
    expect(l.error).toBe('boom')
    expect(l.sections.map((s) => s.state)).toEqual(['done', 'queued'])
    expect(l.sections[0].sourceIds).toEqual([1])
    expect(l.sources.size).toBe(1)
  })
  it('keeps live state while running', () => {
    const live = initialLiveReport()
    const l = effectiveLive({ ...report, status: 'running' }, live)
    expect(l.done).toBe(false)
    expect(l.sections).toEqual([])
  })
})

describe('effectiveLive cut-off runs', () => {
  const rep: any = { id: 'r', status: 'failed', error: 'Interrupted by a server restart', stats: {}, outline: null, sources: [] }
  it('marks active sections failed once done, and prefers the report status', () => {
    const live = initialLiveReport()
    live.done = true
    live.status = 'running'
    live.sections = [
      { index: 0, heading: 'A', goal: '', state: 'done', detail: '', sourceIds: [], markdown: '' },
      { index: 1, heading: 'B', goal: '', state: 'writing', detail: '', sourceIds: [], markdown: '' },
      { index: 2, heading: 'C', goal: '', state: 'queued', detail: '', sourceIds: [], markdown: '' },
    ]
    const l = effectiveLive(rep, live)
    expect(l.sections.map((s) => s.state)).toEqual(['done', 'failed', 'queued'])
    expect(l.status).toBe('failed')
  })
  it('leaves active sections alone while replaying', () => {
    const live = initialLiveReport()
    live.sections = [{ index: 0, heading: 'A', goal: '', state: 'writing', detail: '', sourceIds: [], markdown: '' }]
    expect(effectiveLive({ ...rep, status: 'cancelled' }, live).sections[0].state).toBe('writing')
    expect(effectiveLive({ ...rep, status: 'cancelled' }, live).status).toBe('cancelled')
  })
  it('does not rebuild from the outline while the replay is in progress', () => {
    const r = { ...rep, outline: { title: 'P', sections: [{ index: 0, heading: 'A', goal: '' }] }, sources: [{ id: 1, kind: 'web', title: 't', snippet: '', section: 0 }] }
    const replaying = effectiveLive(r, initialLiveReport())
    expect(replaying.sections).toEqual([])
    expect(replaying.sources.size).toBe(0)
    const finished = initialLiveReport()
    finished.done = true
    expect(effectiveLive(r, finished).sections).toHaveLength(1)
  })
  it('isReplaying only for an ended report with nothing replayed yet', () => {
    expect(isReplaying(rep, initialLiveReport())).toBe(true)
    expect(isReplaying({ ...rep, status: 'running' }, initialLiveReport())).toBe(false)
    const done = initialLiveReport()
    done.done = true
    expect(isReplaying(rep, done)).toBe(false)
  })
})

describe('elapsedLabel', () => {
  const r = { created_at: '2026-12-18T10:00:00Z', completed_at: null as string | null }
  const t0 = new Date(r.created_at).getTime()
  it('ticks from created_at while running', () => {
    expect(elapsedLabel(r, {}, true, t0 + 65_000)).toBe('01:05')
  })
  it('prefers duration_ms for ended reports', () => {
    expect(elapsedLabel(r, { duration_ms: 125_000 }, false, t0 + 999_999)).toBe('02:05')
  })
  it('falls back to completed_at - created_at', () => {
    expect(elapsedLabel({ ...r, completed_at: '2026-12-18T10:03:00Z' }, { duration_ms: 0 }, false, t0)).toBe('03:00')
    expect(elapsedLabel({ ...r, completed_at: '2026-12-18T10:03:00Z' }, undefined, false, t0)).toBe('03:00')
  })
  it('is hidden for ended reports with no timing', () => {
    expect(elapsedLabel(r, {}, false, t0 + 5000)).toBeNull()
    expect(elapsedLabel(r, { duration_ms: 0 }, false, t0 + 5000)).toBeNull()
  })
})

describe('cancelled vs failed sections', () => {
  const base = { detail: '', sourceIds: [] as number[] }
  const sec = (state: any) => ({ index: 0, heading: 'H', goal: 'g', state, markdown: '', ...base })
  const report = (status: string, outline = false): any => ({
    status, created_at: '2026-12-18T10:00:00Z', sources: [], stats: {}, error: '', title: 't',
    outline: outline ? { title: 't', sections: [{ index: 0, heading: 'H', goal: 'g' }] } : null,
  })
  it('labels stopped neutrally', () => {
    expect(sectionLabel({ ...base, state: 'stopped' })).toBe('Stopped')
  })
  it('cancelled report: unfinished sections become stopped, done stay done', () => {
    const live = { ...initialLiveReport(), done: true, status: 'cancelled' as const, sections: [sec('writing'), { ...sec('done'), index: 1 }, { ...sec('queued'), index: 2 }] }
    const out = effectiveLive(report('cancelled'), live)
    expect(out.sections.map((s) => s.state)).toEqual(['stopped', 'done', 'stopped'])
  })
  it('failed report: unfinished sections become failed', () => {
    const live = { ...initialLiveReport(), done: true, status: 'failed' as const, sections: [sec('writing'), { ...sec('queued'), index: 1 }] }
    const out = effectiveLive(report('failed'), live)
    expect(out.sections.map((s) => s.state)).toEqual(['failed', 'queued'])
  })
  it('rebuilt-from-outline cancelled report shows stopped', () => {
    const live = { ...initialLiveReport(), done: true }
    expect(effectiveLive(report('cancelled', true), live).sections[0].state).toBe('stopped')
  })
})

describe('planningLabel', () => {
  it('a queued run waits for a slot; a running one plans', () => {
    expect(planningLabel('queued')).toBe('Waiting for a free slot…')
    expect(planningLabel('running')).toBe('Planning the report…')
  })
})

describe('canDeleteReport', () => {
  it('only reports that are not queued or running can be deleted', () => {
    expect(canDeleteReport('queued')).toBe(false)
    expect(canDeleteReport('running')).toBe(false)
    for (const s of ['completed', 'failed', 'cancelled'] as const) expect(canDeleteReport(s)).toBe(true)
  })
})
