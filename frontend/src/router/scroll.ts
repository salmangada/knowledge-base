import type { RouterScrollBehavior } from 'vue-router'

const LEAVE_MS = 130 // .page-leave-active in style.css, and a little more
const WAIT_MS = 1500 // how long a list may take to load before Back gives up

const wait = (ms: number) => new Promise((done) => setTimeout(done, ms))

/** A new page or tab opens at the top; Back returns to where the list was. */
export const scrollBehavior: RouterScrollBehavior = async (to, from, saved) => {
  const moved = to.path !== from.path
  if (!saved && !moved && to.query.tab === from.query.tab && to.query.page === from.query.page) return false
  if (moved) await wait(LEAVE_MS)
  const top = saved?.top ?? 0
  const end = Date.now() + WAIT_MS
  while (top > 0 && document.documentElement.scrollHeight < top + window.innerHeight && Date.now() < end) await wait(50)
  return { top, behavior: 'instant' }
}
