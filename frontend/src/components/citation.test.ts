import { describe, expect, it } from 'vitest'
import { bestPage, isPdf, openingView, ownText, passageItems, passagePages } from './citation'

const cited = { chunkId: 'c1', chunkIndex: 7, page: 3, text: '' }

describe('openingView', () => {
  it('opens a PDF citation on its page, other files at the passage', () => {
    expect(openingView('Kafka.PDF', cited)).toBe('original')
    expect(openingView('kafka.md', cited)).toBe('chunks')
    expect(openingView('scan.pdf', { ...cited, page: undefined })).toBe('chunks')
  })

  it('opens a summary, and a document without a citation, on the overview', () => {
    expect(openingView('Kafka.pdf', { ...cited, summary: true })).toBe('overview')
    expect(openingView('Kafka.pdf', null)).toBe('overview')
  })

  it('knows a PDF by its extension only', () => {
    expect(isPdf('a.pdf')).toBe(true)
    expect(isPdf('pdf')).toBe(false)
    expect(isPdf('a.pdf.html')).toBe(false)
  })
})

describe('passageItems', () => {
  it('finds a passage across text items, whatever the markup and spacing', () => {
    const items = ['Retention', '', 'Topics keep ', 'messages for sev', 'en days.', 'Next section']
    const passage = '## **Retention**\n\nTopics keep messages for seven\ndays.'
    expect([...passageItems(items, passage)]).toEqual([0, 2, 3, 4])
  })

  it('does not stop at a hyphen or a ligature', () => {
    const items = ['The con-', 'ﬁguration is loaded once at start-up']
    expect([...passageItems(items, 'The configuration is loaded once at start-up')]).toEqual([0, 1])
  })

  it('finds the part of a passage that is on this page', () => {
    const items = ['Orders are released in waves every hour.', 'Page 4', 'Footer text']
    const passage = 'A sentence from the page before this one.\n\n<!-- PAGE 4 -->\n\nOrders are released in waves every hour.'
    expect([...passageItems(items, passage)]).toEqual([0])
  })

  it('finds the rows of a table', () => {
    const items = ['Plan', 'Limit', 'Enterprise plan', '500 requests', 'Free plan', '10 requests']
    expect([...passageItems(items, '| Enterprise plan | 500 requests |\n|---|---|')]).toEqual([2, 3])
  })

  it('highlights nothing when the passage is not there', () => {
    expect(passageItems(['Something else entirely'], 'Topics keep messages for seven days.').size).toBe(0)
    expect(passageItems(['a', 'b'], '## \n\n').size).toBe(0)
    expect(passageItems([], 'Topics keep messages').size).toBe(0)
  })

  it('reads text in any script', () => {
    expect([...passageItems(['前の段落', 'メッセージは七日間保存されます。'], 'メッセージは七日間保存されます。')]).toEqual([1])
  })
})

describe('the page of a passage that crosses a page break', () => {
  const text = 'end.\n\n<!-- PAGE 4 -->\n\nOrders are released in waves every hour.'

  it('may be any page it touches', () => {
    expect(passagePages(3, text)).toEqual([3, 4])
    expect(passagePages(4, text)).toEqual([4])
    expect(passagePages(3, 'no break')).toEqual([3])
  })

  it('is the page with most of its text, else the cited page', () => {
    expect(bestPage([{ page: 3, matched: 4 }, { page: 4, matched: 33 }])).toBe(4)
    expect(bestPage([{ page: 3, matched: 0 }, { page: 4, matched: 0 }])).toBe(3)
  })
})

describe('ownText', () => {
  const header = '| Größe 😀 | B |\n| --- | --- |\n'

  it('leaves out the table header repeated in front of a later part', () => {
    const metadata = JSON.stringify({ start: 90, end: 99, header_chars: [...header].length })
    expect(ownText(header + '| 1 | 2 |', metadata)).toBe('| 1 | 2 |')
  })

  it('is the whole text of any other chunk', () => {
    expect(ownText('Some text', '{"start":0,"end":9}')).toBe('Some text')
    expect(ownText('Some text', '')).toBe('Some text')
    expect(ownText('Some text', 'not json')).toBe('Some text')
  })
})
