import { describe, expect, it } from 'vitest'
import { applyEvent, initialLiveReport, introDisplay, type LiveReport } from './reportState'

const plan = (seq = 1) => ({
  seq,
  type: 'plan',
  data: {
    title: 'T',
    sections: [
      { index: 0, heading: 'A', goal: 'ga' },
      { index: 1, heading: 'B', goal: 'gb' },
    ],
  },
})

function withPlan(): LiveReport {
  const s = initialLiveReport()
  applyEvent(s, plan())
  return s
}

describe('applyEvent', () => {
  it('plan creates queued sections', () => {
    const s = withPlan()
    expect(s.title).toBe('T')
    expect(s.sections.map((x) => [x.heading, x.state])).toEqual([
      ['A', 'queued'],
      ['B', 'queued'],
    ])
    expect(s.lastSeq).toBe(1)
  })

  it('section event updates state and detail', () => {
    const s = withPlan()
    applyEvent(s, { seq: 2, type: 'section', data: { index: 1, state: 'searching', detail: 'q1' } })
    expect(s.sections[1].state).toBe('searching')
    expect(s.sections[1].detail).toBe('q1')
    applyEvent(s, { seq: 3, type: 'section', data: { index: 1, state: 'failed' } })
    expect(s.sections[1].state).toBe('failed')
    expect(s.sections[1].detail).toBe('')
  })

  it('section_done stores markdown', () => {
    const s = withPlan()
    applyEvent(s, { seq: 2, type: 'section_done', data: { index: 0, markdown: '## A\n\nx' } })
    expect(s.sections[0].markdown).toBe('## A\n\nx')
  })

  it('source event records id under its section', () => {
    const s = withPlan()
    const src = { id: 4, kind: 'web', title: 'W', url: 'http://x', snippet: 's', section: 1 }
    applyEvent(s, { seq: 2, type: 'source', data: src })
    applyEvent(s, { seq: 3, type: 'source', data: src })
    expect(s.sources.get(4)?.title).toBe('W')
    expect(s.sections[1].sourceIds).toEqual([4])
  })

  it('stats event stores stats including capped', () => {
    const s = withPlan()
    applyEvent(s, { seq: 2, type: 'stats', data: { web_searches: 2, capped: true } })
    expect(s.stats.web_searches).toBe(2)
    expect(s.stats.capped).toBe(true)
  })

  it('applyEvent ignores seq already applied', () => {
    const s = withPlan()
    applyEvent(s, { seq: 2, type: 'section', data: { index: 0, state: 'searching' } })
    applyEvent(s, { seq: 3, type: 'section', data: { index: 0, state: 'reading' } })
    applyEvent(s, { seq: 2, type: 'section', data: { index: 0, state: 'failed' } })
    expect(s.sections[0].state).toBe('reading')
    expect(s.lastSeq).toBe(3)
  })

  it('unknown types are ignored but advance lastSeq', () => {
    const s = withPlan()
    applyEvent(s, { seq: 2, type: 'mystery', data: {} })
    expect(s.lastSeq).toBe(2)
  })

  it('delta appends to intro without touching lastSeq', () => {
    const s = withPlan()
    applyEvent(s, { seq: 0, type: 'delta', data: { content: 'Hel' } })
    applyEvent(s, { seq: 0, type: 'delta', data: { content: 'lo' } })
    expect(s.intro).toBe('Hello')
    expect(s.lastSeq).toBe(1)
  })

  it('complete sets done', () => {
    const s = withPlan()
    applyEvent(s, { seq: 2, type: 'complete', data: { report_id: 'r' } })
    expect(s.done).toBe(true)
    expect(s.status).toBe('completed')
  })

  it('error sets error and done', () => {
    const s = withPlan()
    applyEvent(s, { seq: 2, type: 'error', data: { message: 'boom' } })
    expect(s.error).toBe('boom')
    expect(s.done).toBe(true)
    expect(s.status).toBe('failed')
  })

  it('status cancelled sets done; running does not', () => {
    const s = withPlan()
    applyEvent(s, { seq: 2, type: 'status', data: { status: 'running' } })
    expect(s.done).toBe(false)
    expect(s.status).toBe('running')
    applyEvent(s, { seq: 3, type: 'status', data: { status: 'cancelled' } })
    expect(s.done).toBe(true)
    expect(s.status).toBe('cancelled')
  })
})

describe('introDisplay', () => {
  it('turns the conclusion marker into a paragraph break', () => {
    const out = introDisplay('Intro text.\n:::conclusion\nEnd.')
    expect(out).not.toContain(':::conclusion')
    expect(out).toBe('Intro text.\n\nEnd.')
  })
  it('hides a partially streamed marker', () => {
    expect(introDisplay('Intro.\n:::conc')).toBe('Intro.')
    expect(introDisplay('Intro.\n:::')).toBe('Intro.')
  })
  it('leaves normal text alone', () => {
    expect(introDisplay('Plain: text')).toBe('Plain: text')
  })
})
