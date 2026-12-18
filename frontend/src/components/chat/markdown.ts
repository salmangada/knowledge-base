import { Marked, type Token, type Tokens } from 'marked'

/** Must match FollowupsMarker in internal/service/chatutil.go. */
export const FOLLOWUPS_MARKER = ':::followups'

export interface SplitContent {
  body: string
  followups: string[]
}

/**
 * Separates the answer from the trailing follow-up suggestions block the
 * prompts ask for. While streaming, a half-written marker line is hidden so it
 * never flashes on screen.
 */
export function splitFollowups(content: string): SplitContent {
  const idx = content.indexOf(FOLLOWUPS_MARKER)
  if (idx === -1) {
    const lastNl = content.lastIndexOf('\n')
    const tail = content.slice(lastNl + 1)
    if (tail.length > 0 && tail.startsWith(':') && FOLLOWUPS_MARKER.startsWith(tail.trim())) {
      return { body: content.slice(0, lastNl + 1), followups: [] }
    }
    return { body: content, followups: [] }
  }
  const followups = content
    .slice(idx + FOLLOWUPS_MARKER.length)
    .split('\n')
    .map((l) => l.replace(/^\s*(?:[-*•]|\d+[.)])\s*/, '').trim())
    .filter((l) => l.length > 3)
    .slice(0, 4)
  return { body: content.slice(0, idx).trimEnd(), followups }
}

function escapeHtml(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function safeHref(href: string): string | null {
  const trimmed = href.trim()
  if (/^(https?:|mailto:|#|\/)/i.test(trimmed)) return trimmed
  if (!/^[a-z][a-z0-9+.-]*:/i.test(trimmed)) return trimmed // relative
  return null // javascript:, data:, etc.
}

const COPY_ICON =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg>'

export interface RenderOptions {
  /** Render images as plain links (no request is made to the image URL). */
  noImages?: boolean
}

/** True when only spaces/tabs follow the last line break in the inline tokens before. */
function atLineStart(tokens: Token[]): boolean {
  return /(^|\n)[ \t]*$/.test(tokens.map((t) => t.raw).join(''))
}

/** One configured parser per source count and options, so citation chips know their range. */
function createParser(sourceCount: number, opts: RenderOptions) {
  const marked = new Marked({ gfm: true, breaks: true })

  marked.use({
    extensions: [
      {
        name: 'citation',
        level: 'inline',
        start(src: string) {
          const m = src.match(/\[\d/)
          return m?.index
        },
        tokenizer(src: string, tokens: Token[]) {
          const m = /^\[(\d{1,3}(?:\s*[,–-]\s*\d{1,3})*)\](?!\()/.exec(src)
          if (!m) return undefined
          // "[n]:" opening a line is a footnote/reference definition, not a citation
          // (the backend applies the same rule when renumbering).
          if (src[m[0].length] === ':' && atLineStart(tokens)) return undefined
          const nums = m[1].split(/\s*,\s*/).flatMap((part) => {
            const range = part.split(/\s*[–-]\s*/).map(Number)
            if (range.length === 2 && range[1] >= range[0] && range[1] - range[0] < 10) {
              return Array.from({ length: range[1] - range[0] + 1 }, (_, i) => range[0] + i)
            }
            return range
          })
          return { type: 'citation', raw: m[0], nums }
        },
        renderer(token) {
          return (token.nums as number[])
            .map((n) =>
              sourceCount === 0 || n > sourceCount
                ? `<span class="cite cite-missing">${n}</span>`
                : `<button type="button" class="cite" data-cite="${n}">${n}</button>`
            )
            .join('')
        },
      },
    ],
    renderer: {
      // The model's output is untrusted: show raw HTML as text instead of rendering it.
      html(token: Tokens.HTML | Tokens.Tag) {
        return escapeHtml(token.text)
      },
      link(this: any, token: Tokens.Link) {
        const text = this.parser.parseInline(token.tokens)
        const href = safeHref(token.href)
        if (!href) return text
        const title = token.title ? ` title="${escapeHtml(token.title)}"` : ''
        return `<a href="${escapeHtml(href)}"${title} target="_blank" rel="noopener noreferrer">${text}</a>`
      },
      image(token: Tokens.Image) {
        const href = safeHref(token.href)
        if (!href) return escapeHtml(token.text)
        if (opts.noImages) {
          const label = escapeHtml(token.text || href)
          return `<a href="${escapeHtml(href)}" target="_blank" rel="noopener noreferrer">${label}</a>`
        }
        return `<img src="${escapeHtml(href)}" alt="${escapeHtml(token.text)}" loading="lazy" />`
      },
      code(token: Tokens.Code) {
        const lang = (token.lang || '').split(/\s/)[0]
        return (
          `<div class="md-code"><div class="md-code-head"><span>${escapeHtml(lang || 'code')}</span>` +
          `<button type="button" class="md-copy" data-copy>${COPY_ICON}<span>Copy</span></button></div>` +
          `<pre><code>${escapeHtml(token.text)}</code></pre></div>`
        )
      },
      table(this: any, token: Tokens.Table) {
        const cell = (c: Tokens.TableCell, tag: 'th' | 'td') => {
          const align = c.align ? ` style="text-align:${c.align}"` : ''
          return `<${tag}${align}>${this.parser.parseInline(c.tokens)}</${tag}>`
        }
        const head = `<tr>${token.header.map((c) => cell(c, 'th')).join('')}</tr>`
        const body = token.rows.map((r) => `<tr>${r.map((c) => cell(c, 'td')).join('')}</tr>`).join('')
        return `<div class="md-table"><table><thead>${head}</thead><tbody>${body}</tbody></table></div>`
      },
    },
  })
  return marked
}

const parsers = new Map<string, Marked>()

export function renderMarkdown(src: string, sourceCount = 0, opts: RenderOptions = {}): string {
  const key = `${sourceCount}:${opts.noImages ? 1 : 0}`
  let parser = parsers.get(key)
  if (!parser) {
    parser = createParser(sourceCount, opts)
    parsers.set(key, parser)
  }
  try {
    return parser.parse(src, { async: false }) as string
  } catch {
    return `<p>${escapeHtml(src)}</p>`
  }
}
