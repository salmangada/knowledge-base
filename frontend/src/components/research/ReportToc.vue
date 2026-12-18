<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'

const props = defineProps<{ markdown: string; container: HTMLElement | null }>()

const headings = ref<string[]>([])
const active = ref(0)

let observer: IntersectionObserver | null = null
let els: HTMLElement[] = []
let generation = 0
let unmounted = false

/** The rendered `##` headings, minus the reference list. */
function renderedHeadings(): HTMLElement[] {
  if (!props.container) return []
  return Array.from(props.container.querySelectorAll<HTMLElement>('h2')).filter(
    (h) => (h.textContent ?? '').trim().toLowerCase() !== 'references'
  )
}

async function observe() {
  const gen = ++generation
  observer?.disconnect()
  observer = null
  await nextTick()
  if (unmounted || gen !== generation) return
  els = renderedHeadings()
  headings.value = els.map((h) => (h.textContent ?? '').trim())
  active.value = 0
  if (els.length === 0) return
  observer = new IntersectionObserver(
    (entries) => {
      const visible = entries.filter((e) => e.isIntersecting).sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)
      if (visible[0]) active.value = els.indexOf(visible[0].target as HTMLElement)
    },
    { rootMargin: '-80px 0px -55% 0px' }
  )
  els.forEach((el) => observer!.observe(el))
}

watch(() => [props.container, props.markdown], observe, { immediate: true })
onBeforeUnmount(() => {
  unmounted = true
  generation++
  observer?.disconnect()
  observer = null
})

function go(i: number) {
  active.value = i
  els[i]?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}
</script>

<template>
  <nav aria-label="Report contents">
    <h2 class="text-[10px] font-semibold uppercase tracking-wider text-gray-400 px-2.5 mb-2">Contents</h2>
    <ul class="space-y-0.5">
      <li v-for="(h, i) in headings" :key="i">
        <button
          type="button"
          @click="go(i)"
          :class="[
            'relative w-full text-left rounded-lg px-2.5 py-1.5 text-[13px] leading-snug transition-colors',
            active === i ? 'bg-primary-50 text-primary-800 font-medium' : 'text-gray-600 hover:bg-surface-secondary hover:text-gray-900',
          ]"
        >
          <span
            v-if="active === i"
            class="absolute left-0 top-1/2 -translate-y-1/2 h-4 w-1 rounded-r-full bg-primary-600"
          />
          {{ h }}
        </button>
      </li>
    </ul>
  </nav>
</template>
