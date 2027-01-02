import { describe, expect, it } from 'vitest'
import type { EntityPage, Evidence, ProfilePart, ProfileVersion } from '../../types/graph'
import { droppedIn, duration, entriesOf, listed, monthsOf, mayOverlap, overlap, period, rowsOf, timeOf, totalMonths, valuesOf } from './profile'

const says = (doc: string, over: Partial<Evidence> = {}): Evidence => ({
  fact_id: `${doc}-f`, document_id: doc, title: doc, file_name: doc, chunk_id: 'c', chunk_index: 0, quote: 'q', ...over,
})
const job = (doc: string, title: string, from: string, to: string, dates = 'Jan') =>
  says(doc, { details: { title }, from, dates, ...(to ? { to } : { ongoing: true }) })
const version = (no: number, document_id: string): ProfileVersion => ({ no, document_id, title: '', file_name: '', section_id: 's', added_at: '', details: {} })

function page(items: Record<string, Evidence[]>, type = 'WORKED_AT'): EntityPage {
  return {
    versions: [version(2, 'new'), version(1, 'old')],
    connections: [{
      type, label: '', inverse: false, total: 0,
      items: Object.entries(items).map(([name, sources], i) => ({ entity: { id: `e${i}`, name }, sources, hidden: false, confirmed: false, confidence: 'high' })),
    }],
  } as unknown as EntityPage
}
const jobs: ProfilePart = { connection: 'WORKED_AT', title: 'Experience', show: 'timeline', main: 'title' }
const skills: ProfilePart = { connection: 'WORKED_AT', title: 'Skills', show: 'chips' }
const view = (p: EntityPage, part: ProfilePart, no: number) => rowsOf(entriesOf(p, part), p.versions!, part, no)
const names = (p: EntityPage, part: ProfilePart, no: number) => view(p, part, no).map((r) => `${r.entry.item.entity.name} ${period(r.now)}${r.isNew ? ' new' : ''}`)

describe('a timeline', () => {
  const p = page({
    Acme: [job('new', 'Engineer', '2016-07-01', '2018-12-31'), job('new', 'Lead', '2019-01-01', '2021-03-31'), job('old', 'Engineer', '2016-07-01', '')],
    Globex: [job('new', 'Director', '2021-04-01', '')],
    Initech: [job('old', 'Intern', '2015-01-01', '2015-06-30')],
    Unknown: [says('new')],
  })
  it('has the latest first, each role on its own, and says what is new', () => {
    expect(names(p, jobs, 2)).toEqual(['Globex Apr 2021 – Present new', 'Acme Jan 2019 – Mar 2021 new', 'Acme Jul 2016 – Dec 2018', 'Unknown  new'])
    expect(names(p, jobs, 1)).toEqual(['Acme Jul 2016 – Present', 'Initech Jan 2015 – Jun 2015'])
  })
  it('names what the newer version leaves out', () => {
    expect(droppedIn(entriesOf(p, jobs), 2).map((e) => e.item.entity.name)).toEqual(['Initech'])
    expect(droppedIn(entriesOf(p, jobs), 1)).toEqual([])
  })
  it('shows all versions together with each job once', () => {
    const all = view(p, jobs, 0)
    expect(all.map((r) => r.entry.item.entity.name)).toEqual(['Globex', 'Acme', 'Acme', 'Initech', 'Unknown'])
    expect(all.map((r) => r.only)).toEqual([[2], [2], [], [1], [2]])
    expect(all[2].sources).toHaveLength(2)
  })
  it('points out dates that do not agree, but not a job that has ended since', () => {
    const q = page({ Acme: [job('new', 'Engineer', '2020-03-01', '2022-01-31'), job('old', 'Engineer', '2019-01-01', '2022-01-31')] })
    expect(view(q, jobs, 2)[0].differs).toEqual([{ no: 1, dates: 'Jan 2019 – Jan 2022' }])
    expect(view(p, jobs, 2).flatMap((r) => r.differs)).toEqual([])
    const years = page({ Acme: [job('new', 'Engineer', '2020-03-01', '2022-01-31'), job('old', 'Engineer', '2020-01-01', '2022-12-31', '2020 - 2022')] })
    expect(view(years, jobs, 2)[0].differs).toEqual([])
  })
})

describe('chips', () => {
  it('lists a thing once, also when two files were given their own page for it', () => {
    const p = page({ Kafka: [says('new'), says('new', { quote: 'again' })], 'Chess site': [says('new')], 'Chess Site': [says('old')] })
    expect(names(p, skills, 2)).toEqual(['Kafka  new', 'Chess site '])
    expect(view(p, skills, 2)[0].sources).toHaveLength(2)
  })
})

describe('time', () => {
  const now = new Date(2027, 0, 15)
  it('counts months as people do', () => {
    const length = (e: Evidence) => duration(totalMonths([monthsOf(e, now)]))
    expect(length(job('d', '', '2020-01-01', '2023-06-30'))).toBe('3 yrs 6 mos')
    expect(length(job('d', '', '2014-01-01', '2018-12-31', '2014 - 2018'))).toBe('4 yrs')
    expect(length(job('d', '', '2026-12-01', ''))).toBe('2 mos')
    expect(length(job('d', '', '2021-01-01', '2021-12-31', '2021'))).toBe('1 yr')
    expect(monthsOf(says('d', { from: '2020-01-01' }), now)).toBeNull()
  })
  it('counts overlapping jobs once', () => {
    expect(totalMonths([[0, 11], [6, 17], null, [24, 24], [2, 3]])).toBe(19)
    expect(totalMonths([])).toBe(0)
  })
  it('does not claim more than the file says', () => {
    const exact = job('d', '', '2020-01-01', '2021-03-31')
    const years = job('d', '', '2022-01-01', '', '2022 - Present')
    expect(timeOf([exact], now)).toBe('1 yr 3 mos')
    expect(timeOf([years], now)).toBe('about 5 yrs')
    expect(timeOf([exact, years, says('d')], now)).toBe('about 6 yrs')
    expect(timeOf([says('d')], now)).toBe('')
  })
  it('tells months from years in what is written', () => {
    const e = (dates: string) => period(says('d', { from: '2019-01-01', to: '2021-12-31', dates }))
    expect(e('2019-2021')).toBe('2019 – 2021')
    expect(e('01/2019 - 12/2021')).toBe('Jan 2019 – Dec 2021')
    expect(e('2019-01 to 2021-12')).toBe('Jan 2019 – Dec 2021')
    expect(period(says('d', { dates: 'two summers' }))).toBe('two summers')
    expect(period(says('d', { to: '2021-12-31', dates: 'until 2021' }))).toBe('Until 2021')
  })
})

it('lists each email of the versions once', () => {
  const with_ = (no: number, email?: string) => ({ ...version(no, `${no}`), details: email ? { email } : {} }) as ProfileVersion
  expect(valuesOf([with_(4, 'new@x.com'), with_(3), with_(2, 'old@x.com'), with_(1, 'New@x.com')], 'email')).toEqual(['new@x.com', 'old@x.com'])
})

it('tells how long two were there together', () => {
  const said = (subject: string, from: string, to: string, dates: string) => ({ ...job('d', '', from, to, dates), subject })
  const now = new Date(2024, 11, 15)
  const a = said('a', '2020-01-01', '2023-06-30', 'Jan 2020 - Jun 2023')
  expect(overlap([a, said('b', '2022-03-01', '', 'Mar 2022 - Present')], now)).toBe('1 yr 4 mos')
  expect(overlap([a, a, said('b', '2022-03-01', '', 'Mar 2022 - Present')], now)).toBe('1 yr 4 mos') // two resumes say so
  expect(overlap([a, said('b', '2023-07-01', '', 'Jul 2023 - Present')], now)).toBe('')
  expect(overlap([a, said('b', '2021-01-01', '2023-12-31', '2021 - 2023')], now)).toBe('about 2 yrs')
  expect(overlap([a], now)).toBe('')
  const years = [said('a', '2020-01-01', '2023-12-31', '2020 - 2023'), said('b', '2023-01-01', '', '2023 - Present')]
  expect(overlap(years, now)).toBe('')
  expect(mayOverlap(years)).toBe(true)
  expect(mayOverlap([a, said('b', '2023-07-01', '', 'Jul 2023 - Present')])).toBe(false)
})

it('splits technologies', () => {
  expect(listed('ESP32, MQTT and Grafana')).toEqual(['ESP32', 'MQTT', 'Grafana'])
  expect(listed()).toEqual([])
})
