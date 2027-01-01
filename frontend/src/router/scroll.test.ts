import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { RouteLocationNormalized, RouteLocationNormalizedLoaded } from 'vue-router'
import { scrollBehavior } from './scroll'

const at = (path: string, query: Record<string, string> = {}) => ({ path, query }) as unknown as RouteLocationNormalized & RouteLocationNormalizedLoaded
const go = (to: ReturnType<typeof at>, from: ReturnType<typeof at>, top?: number) =>
  Promise.resolve(scrollBehavior.call(undefined as never, to, from, top === undefined ? null : { left: 0, top }))

describe('where a page opens', () => {
  const page = { scrollHeight: 800 }
  beforeEach(() => {
    page.scrollHeight = 800
    vi.useFakeTimers()
    vi.stubGlobal('document', { documentElement: page })
    vi.stubGlobal('window', { innerHeight: 800 })
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('opens a new page, tab or page number at the top', async () => {
    const item = go(at('/graph/things/1'), at('/graph/sections/1'))
    await vi.runAllTimersAsync()
    expect(await item).toMatchObject({ top: 0 })
    expect(await go(at('/s', { page: '2' }), at('/s'))).toMatchObject({ top: 0 })
    expect(await go(at('/s', { tab: 'files' }), at('/s'))).toMatchObject({ top: 0 })
  })
  it('stays in place while filtering or searching', async () => {
    expect(await go(at('/s', { q: 'go' }), at('/s'))).toBe(false)
  })
  it('goes back to where the list was once it is long enough', async () => {
    const back = go(at('/graph/sections/1'), at('/graph/things/1'), 900)
    setTimeout(() => (page.scrollHeight = 2400), 400)
    await vi.advanceTimersByTimeAsync(300)
    await expect(Promise.race([back, Promise.resolve('waiting')])).resolves.toBe('waiting')
    await vi.advanceTimersByTimeAsync(200)
    expect(await back).toMatchObject({ top: 900 })
  })
  it('does not wait for ever', async () => {
    const back = go(at('/graph/sections/1'), at('/graph/things/1'), 900)
    await vi.runAllTimersAsync()
    expect(await back).toMatchObject({ top: 900 })
  })
})
