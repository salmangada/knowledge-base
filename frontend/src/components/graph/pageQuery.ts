import { ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQuery } from 'vue-router'

/**
 * What the page shows (tab, filter, page) kept in its address, so that Back
 * and a reload bring it back. It stays as it was while the page is left.
 */
export function usePageQuery() {
  const route = useRoute()
  const router = useRouter()
  const path = route.path
  const query = ref<LocationQuery>(route.query)
  watch(() => route.fullPath, () => {
    if (route.path === path) query.value = route.query
  })
  const text = (key: string) => String(query.value[key] ?? '')
  /** push adds a step for Back, replace does not. */
  function set(changes: Record<string, string | undefined>, how: 'push' | 'replace' = 'replace') {
    if (route.path === path) router[how]({ path, query: { ...query.value, ...changes } })
  }
  return { query, text, set }
}
