import type { ConnectionItem, EntityPage, Evidence, ProfilePart, ProfileVersion } from '../../types/graph'

/** One job, degree, project or skill, with what each version says about it. */
export interface Entry {
  key: string
  item: ConnectionItem
  /** Version number -> its sentences, the first one with its dates and details. */
  said: Map<number, Evidence[]>
}

/** An entry as one version, or all of them together, shows it. */
export interface Row {
  entry: Entry
  now: Evidence
  sources: Evidence[]
  /** Not in the version before. */
  isNew: boolean
  /** Versions that give other dates. */
  differs: { no: number; dates: string }[]
  /** In the view of all versions: those that have it, when not all do. */
  only: number[]
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const MONTH_RE = /\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)|(?<!\d)\d{1,2}[/.-](19|20)\d\d|(19|20)\d\d[/.-]\d{1,2}(?!\d)/i

/** Whether the file gives months, not only years. */
const hasMonths = (e: Evidence) => MONTH_RE.test(e.dates ?? '')
const monthOf = (day: string) => Number(day.slice(0, 4)) * 12 + Number(day.slice(5, 7)) - 1

/** "Jan 2020 – Jun 2023", or as written where the dates could not be read. */
export function period(e: Evidence): string {
  const show = (day: string) => (hasMonths(e) ? `${MONTHS[Number(day.slice(5, 7)) - 1]} ${day.slice(0, 4)}` : day.slice(0, 4))
  const from = e.from ? show(e.from) : ''
  const to = e.ongoing ? 'Present' : e.to ? show(e.to) : ''
  if (from && to) return from === to ? from : `${from} – ${to}`
  return from || (e.to ? `Until ${to}` : (e.dates ?? ''))
}

/** First and last month, both included; null when one is not known. */
export function monthsOf(e: Evidence, now = new Date()): [number, number] | null {
  if (!e.from || (!e.to && !e.ongoing)) return null
  const today = now.getFullYear() * 12 + now.getMonth()
  const from = monthOf(e.from)
  let to = e.ongoing ? today : Math.min(monthOf(e.to!), today)
  // "2014 - 2018" is four years, not five.
  if (!hasMonths(e) && !e.ongoing && e.to!.slice(0, 4) !== e.from.slice(0, 4)) to -= 12
  return to < from ? null : [from, to]
}

/** Months covered by the periods; those that overlap count once. */
export function totalMonths(periods: ([number, number] | null)[]): number {
  let total = 0
  let end = -Infinity
  for (const [from, to] of periods.filter((p) => p !== null).sort((a, b) => a[0] - b[0])) {
    total += Math.max(0, to - Math.max(from, end + 1) + 1)
    end = Math.max(end, to)
  }
  return total
}

/** "3 yrs 6 mos" */
export function duration(months: number): string {
  const part = (n: number, one: string) => (n ? `${n} ${one}${n === 1 ? '' : 's'}` : '')
  return [part(Math.floor(months / 12), 'yr'), part(months % 12, 'mo')].filter(Boolean).join(' ')
}

/** Time covered by what is listed; "about 4 yrs" when a file gives only years. */
export function timeOf(said: Evidence[], now = new Date()): string {
  const known = said.filter((e) => monthsOf(e, now))
  const months = totalMonths(known.map((e) => monthsOf(e, now)))
  if (!months || known.every(hasMonths)) return duration(months)
  return `about ${duration(Math.max(1, Math.round(months / 12)) * 12)}`
}

/** How long two had the same thing at once: "1 yr 2 mos", "" when unknown or never. */
export function overlap(sources: Evidence[], now = new Date()): string {
  const people = [...new Set(sources.map((s) => s.subject))]
  const known = sources.filter((s) => monthsOf(s, now))
  const [a, b] = people.map((p) => known.filter((s) => s.subject === p).map((s) => monthsOf(s, now)!))
  if (people.length !== 2 || !a.length || !b.length) return ''
  const shared = a.flatMap(([from, to]) => b.map(([f, t]): [number, number] => [Math.max(from, f), Math.min(to, t)])).filter(([from, to]) => to >= from)
  const months = totalMonths(shared)
  if (!months || known.every(hasMonths)) return duration(months)
  return months < 12 ? 'less than a year' : `about ${duration(Math.round(months / 12) * 12)}`
}

/** Whether two share at least a year, as "2020 - 2023" and "2023 - Present" do. */
export function mayOverlap(sources: Evidence[]): boolean {
  const end = (s: Evidence) => (s.ongoing ? '9999' : (s.to ?? ''))
  return sources.some((a) => sources.some((b) => a.subject !== b.subject && !!a.from && !!b.from && a.from <= end(b) && b.from <= end(a)))
}

/** A detail's values in the versions, each once, the newest first. */
export const valuesOf = (versions: ProfileVersion[], detail: string): string[] =>
  versions.map((v) => v.details[detail]).filter((value, i, all) => value && all.findIndex((v) => plain(v) === plain(value)) === i)

const plain = (s = '') => s.toLowerCase().replace(/\s+/g, ' ').trim()

/** Whether two versions speak of the same job or degree at one place. */
function samePeriod(a: Evidence, b: Evidence, main?: string): boolean {
  if (!(a.from || a.to) || !(b.from || b.to)) return true
  if ((a.from && a.from === b.from) || (a.to && a.to === b.to)) return true
  const [x, y] = [a, b].map((e) => plain(main && e.details?.[main]))
  const overlap = (a.from ?? '') <= (b.ongoing || !b.to ? '9999' : b.to) && (b.from ?? '') <= (a.ongoing || !a.to ? '9999' : a.to)
  return overlap && (x === y || !x || !y)
}

/** Dates that cannot both be right. A job that has ended since is no conflict. */
function conflict(a: Evidence, b: Evidence): boolean {
  const other = (x?: string, y?: string) => !!x && !!y && (hasMonths(a) && hasMonths(b) ? x.slice(0, 7) !== y.slice(0, 7) : x.slice(0, 4) !== y.slice(0, 4))
  return other(a.from, b.from) || other(a.to, b.to)
}

/** Gathers what the versions say about each thing of a part. */
export function entriesOf(page: EntityPage, part: ProfilePart): Entry[] {
  const items = page.connections.find((g) => g.type === part.connection && !g.inverse)?.items ?? []
  const out: Entry[] = []
  for (const v of page.versions ?? []) {
    for (const item of items) {
      for (const s of item.sources) {
        if (s.document_id !== v.document_id) continue
        const entry = out.find((e) =>
          (e.item.entity.id === item.entity.id || plain(e.item.entity.name) === plain(item.entity.name)) &&
          (part.show !== 'timeline' || [...e.said].some(([no, [first]]) => (no === v.no ? first.from === s.from && first.to === s.to : samePeriod(first, s, part.main)))))
        if (!entry) out.push({ key: `${item.entity.id}-${out.length}`, item, said: new Map([[v.no, [s]]]) })
        else entry.said.set(v.no, [...(entry.said.get(v.no) ?? []), s])
      }
    }
  }
  return out
}

/** What one version shows of a part, latest first; no is 0 for all of them. */
export function rowsOf(entries: Entry[], versions: ProfileVersion[], part: ProfilePart, no: number): Row[] {
  const rows = entries.flatMap((entry): Row[] => {
    const shown = no || Math.max(...entry.said.keys())
    const sources = entry.said.get(shown)
    if (!sources) return []
    const now = sources[0]
    return [{
      entry,
      now,
      sources: no ? sources : [...entry.said.values()].flat(),
      isNew: no > 1 && !entry.said.has(no - 1),
      differs: [...entry.said].filter(([other, [s]]) => other !== shown && conflict(now, s)).map(([other, [s]]) => ({ no: other, dates: period(s) })),
      only: no || entry.said.size === versions.length ? [] : [...entry.said.keys()].sort((a, b) => a - b),
    }]
  })
  if (part.show === 'chips') return rows
  const end = (e: Evidence) => (e.ongoing ? '9999' : (e.to ?? e.from ?? ''))
  return rows.sort((a, b) => end(b.now).localeCompare(end(a.now)) || (b.now.from ?? '').localeCompare(a.now.from ?? ''))
}

/** What the version before had and this one leaves out. */
export const droppedIn = (entries: Entry[], no: number) =>
  no > 1 ? entries.filter((e) => e.said.has(no - 1) && !e.said.has(no)) : []

/** "ESP32, MQTT and Grafana" as a list. */
export const listed = (text = '') => text.split(/\s*[,;|•·]\s*|\s+and\s+/).map((s) => s.trim()).filter(Boolean)
