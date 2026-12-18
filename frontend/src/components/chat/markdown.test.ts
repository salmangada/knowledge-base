import { describe, expect, it } from 'vitest'
import { renderMarkdown } from './markdown'

describe('citations', () => {
  it('renders 3-digit citation as a chip', () => {
    expect(renderMarkdown('See [123].', 150)).toContain('data-cite="123"')
  })
  it('out-of-range citation is marked missing', () => {
    expect(renderMarkdown('[5]', 3)).toContain('cite-missing')
  })
  it('link syntax is not a citation', () => {
    const html = renderMarkdown('[1](https://x)', 3)
    expect(html).toContain('href="https://x"')
    expect(html).not.toContain('data-cite')
  })
})

describe('footnote-style "[n]:"', () => {
  it('mid-sentence "[n]:" is a citation', () => {
    expect(renderMarkdown('Shown in [2]: the data agrees.', 3)).toContain('data-cite="2"')
  })
  it('"[n]:" at the start of a line is not a citation', () => {
    expect(renderMarkdown('[2]: not a cite here', 3)).not.toContain('data-cite')
    expect(renderMarkdown('first line\n[2]: not a cite here', 3)).not.toContain('data-cite')
    expect(renderMarkdown('first line [1]\n  [2]: nor here', 3)).not.toContain('data-cite="2"')
  })
})

describe('noImages', () => {
  const src = 'Look ![tracker](https://evil.example/p.png?leak=1) here'
  it('chat keeps images', () => {
    expect(renderMarkdown(src, 0)).toContain('<img')
  })
  it('renders images as links when noImages is set', () => {
    const html = renderMarkdown(src, 0, { noImages: true })
    expect(html).not.toContain('<img')
    expect(html).toContain('href="https://evil.example/p.png?leak=1"')
    expect(html).toContain('>tracker</a>')
  })
  it('drops unsafe image URLs to plain text', () => {
    const html = renderMarkdown('![x](javascript:alert(1))', 0, { noImages: true })
    expect(html).not.toContain('<img')
    expect(html).not.toContain('javascript:')
  })
})
