import type { Evidence, GraphKind, GraphSchema, GraphSection } from '../../types/graph'

/** "1 file", "3 files". */
export function count(n: number, one: string, many = `${one}s`): string {
  return `${n.toLocaleString('en-US')} ${n === 1 ? one : many}`
}

/** What a section holds: what its files are about, then the most first. */
export function sectionCounts(section: Pick<GraphSection, 'counts' | 'schema'>): { type: string; n: number; label: string; kind: GraphKind }[] {
  const subject = section.schema.document_subject
  return Object.entries(section.counts ?? {})
    .filter(([, n]) => n > 0)
    .map(([type, n]) => {
      const t = section.schema.entity_types[type]
      const one = t?.label ?? sentence(type)
      return { type, n, label: n === 1 ? one : t?.plural || one, kind: t?.kind ?? 'other' }
    })
    .sort((a, b) => Number(b.type === subject) - Number(a.type === subject) || b.n - a.n || a.label.localeCompare(b.label))
}

/** An id such as "start_date" as "Start date". */
export function sentence(id: string): string {
  const text = id.replace(/_/g, ' ').trim()
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export const KIND_LABELS: Record<GraphKind, string> = {
  person: 'Person',
  organization: 'Organization',
  place: 'Place',
  product: 'Product',
  topic: 'Topic or skill',
  work: 'Document',
  event: 'Event',
  other: 'Other',
}

/** Colours of each kind: a tile, and the dot before a name or count. */
export const KIND_STYLES: Record<GraphKind, string> = {
  person: 'bg-sky-50 text-sky-700 ring-sky-100',
  organization: 'bg-violet-50 text-violet-700 ring-violet-100',
  place: 'bg-teal-50 text-teal-700 ring-teal-100',
  product: 'bg-rose-50 text-rose-700 ring-rose-100',
  topic: 'bg-primary-50 text-primary-700 ring-primary-100',
  work: 'bg-amber-50 text-amber-700 ring-amber-100',
  event: 'bg-orange-50 text-orange-700 ring-orange-100',
  other: 'bg-gray-100 text-gray-600 ring-gray-200',
}
export const KIND_DOTS: Record<GraphKind, string> = {
  person: 'bg-sky-400',
  organization: 'bg-violet-400',
  place: 'bg-teal-400',
  product: 'bg-rose-400',
  topic: 'bg-primary-400',
  work: 'bg-amber-400',
  event: 'bg-orange-400',
  other: 'bg-gray-400',
}

/** What a section is mainly about: gives it its icon and colour. */
export function mainKind(schema: GraphSchema): GraphKind {
  return (schema.entity_types[schema.document_subject ?? ''] ?? Object.values(schema.entity_types)[0])?.kind ?? 'other'
}

export const CONFIDENCE: Record<string, { label: string; tone: 'success' | 'warning' | 'neutral'; hint: string }> = {
  high: { label: 'High', tone: 'success', hint: 'The sentence names both, or several files say so' },
  medium: { label: 'Medium', tone: 'neutral', hint: 'The sentence names only one of the two' },
  low: { label: 'Low', tone: 'warning', hint: 'Worth checking in the file' },
}

/** Why a file was matched to a page. */
export const MATCHED_BY: Record<string, string> = {
  new: '',
  key: 'same email, phone, website or DOI',
  name: 'same name',
  shared: 'same name and a shared connection',
  model: 'judged to be the same by the model',
  user: 'decided by you',
}

/** Where a sentence is: "resume.pdf, page 2". */
export function place(source: Pick<Evidence, 'file_name' | 'page'>): string {
  return source.page ? `${source.file_name}, page ${source.page}` : source.file_name
}

/** A connection's dates and details in one line: "Senior Engineer · Jan 2020 – Jun 2023". */
export function facts(sources: Evidence[]): string {
  const parts: string[] = []
  for (const s of sources) {
    for (const v of [...Object.values(s.details ?? {}), s.dates]) {
      if (v && !parts.some((p) => p.toLowerCase() === v.toLowerCase())) parts.push(v)
    }
  }
  return parts.slice(0, 4).join(' · ')
}
