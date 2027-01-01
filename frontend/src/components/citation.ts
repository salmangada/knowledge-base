// Where a citation points inside a document, and how to find it there.

export interface CitedPassage {
  chunkId?: string
  chunkIndex: number
  /** Page of the original file, when the parser knew it. */
  page?: number
  /** Start of the passage, for when its chunk no longer exists. */
  text: string
  /** The sentence to highlight, when only part of the chunk is cited. */
  quote?: string
  /** The source is the document's summary, not a passage. */
  summary?: boolean
}

export type DrawerView = 'overview' | 'processing' | 'document' | 'chunks' | 'original'

export function isPdf(fileName: string): boolean {
  return /\.pdf$/i.test(fileName)
}

/** The drawer view that shows a citation best. */
export function openingView(fileName: string, cited: CitedPassage | null | undefined): DrawerView {
  if (!cited || cited.summary) return 'overview'
  return cited.page && isPdf(fileName) ? 'original' : 'chunks'
}

const PAGE_MARKER = /<!-- PAGE (\d+) -->/g

/** The pages a passage touches: its first one and any that start inside it. */
export function passagePages(page: number, passage: string): number[] {
  const later = [...passage.matchAll(PAGE_MARKER)].map((m) => Number(m[1]))
  return [...new Set([page, ...later])]
}

/** The page with most of the passage; the first one when none has any. */
export function bestPage(pages: { page: number; matched: number }[]): number {
  return pages.reduce((best, p) => (p.matched > best.matched ? p : best)).page
}

/** A chunk's text without the table header repeated in front of it. */
export function ownText(content: string, metadata?: string): string {
  try {
    const { header_chars: header } = JSON.parse(metadata || '{}')
    return header > 0 ? [...content].slice(header).join('') : content
  } catch {
    return content
  }
}

/** Letters and digits only, so markup, spacing and hyphens cannot differ. */
function letters(text: string): string {
  return text.normalize('NFKC').toLowerCase().replace(/[^\p{L}\p{N}]/gu, '')
}

// A shorter line or sentence is too likely to match somewhere else.
const MIN_PIECE = 12

/** Indexes of the page's text items that hold the passage, or its lines and sentences. */
export function passageItems(items: string[], passage: string): Set<number> {
  let page = ''
  const itemAt: number[] = []
  items.forEach((item, i) => {
    const text = letters(item)
    page += text
    for (let k = 0; k < text.length; k++) itemAt.push(i)
  })

  const found = new Set<number>()
  const mark = (piece: string, from: number): number => {
    let at = page.indexOf(piece, from)
    if (at === -1) at = page.indexOf(piece)
    if (at === -1) return from
    for (let k = at; k < at + piece.length; k++) found.add(itemAt[k])
    return at + piece.length
  }

  const plain = passage.replace(/\]\([^)\s]*\)/g, ' ').replace(/<!--[\s\S]*?-->/g, '\n')
  const whole = letters(plain)
  if (!whole) return found
  mark(whole, 0)
  if (found.size) return found

  let from = 0
  for (const piece of plain.split(/[\n|]+|(?<=[.!?。！？])\s*/).map(letters)) {
    if (piece.length >= MIN_PIECE) from = mark(piece, from)
  }
  return new Set([...found].sort((a, b) => a - b))
}
