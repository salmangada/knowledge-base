<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { ChatSource } from './types'

const props = defineProps<{
  sources: ChatSource[]
  /** Collapse to a single row of chips; expand to show cards. */
  defaultOpen?: boolean
}>()

const emit = defineEmits<{ open: [source: ChatSource] }>()

const open = ref(!!props.defaultOpen)
const highlighted = ref<number | null>(null)
const root = ref<HTMLElement | null>(null)

const isWeb = computed(() => props.sources[0]?.kind === 'web')
const preview = computed(() => props.sources.slice(0, 4))

function initial(s: ChatSource) {
  return (s.subtitle || s.title || '?').charAt(0).toUpperCase()
}

/** Opens the list and flashes the card for source n (used by citation clicks). */
async function focus(n: number) {
  open.value = true
  highlighted.value = null
  await nextTick()
  highlighted.value = n
  root.value?.querySelector(`[data-source="${n}"]`)?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  setTimeout(() => (highlighted.value = null), 1300)
}

defineExpose({ focus })
</script>

<template>
  <div ref="root" class="mt-3">
    <button
      type="button"
      @click="open = !open"
      class="group inline-flex items-center gap-2 rounded-full border border-border bg-surface-secondary hover:bg-surface-tertiary pl-1.5 pr-3 py-1 text-xs text-gray-600 transition-colors"
    >
      <span class="flex -space-x-1.5">
        <span
          v-for="s in preview"
          :key="s.n"
          class="w-5 h-5 rounded-full ring-2 ring-white flex items-center justify-center text-[10px] font-semibold"
          :class="isWeb ? 'bg-sky-100 text-sky-700' : 'bg-primary-100 text-primary-700'"
        >
          {{ isWeb ? initial(s) : s.n }}
        </span>
      </span>
      <span class="font-medium">{{ sources.length }} source{{ sources.length === 1 ? '' : 's' }}</span>
      <svg :class="['w-3 h-3 chevron-rotate', open && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
      </svg>
    </button>

    <Transition name="slide-fade">
      <div v-if="open" class="mt-2 grid gap-2 sm:grid-cols-2">
        <component
          :is="s.url ? 'a' : s.documentId ? 'button' : 'div'"
          v-for="(s, i) in sources"
          :key="s.n"
          :data-source="s.n"
          :href="s.url"
          :target="s.url ? '_blank' : undefined"
          :rel="s.url ? 'noopener noreferrer' : undefined"
          :type="s.documentId ? 'button' : undefined"
          :title="s.documentId ? 'Open in the document' : undefined"
          @click="s.documentId && emit('open', s)"
          :style="{ animationDelay: `${i * 45}ms` }"
          :class="[
            'animate-source-in group block rounded-xl border bg-white p-3 text-left transition-all',
            s.url || s.documentId ? 'hover:border-primary-300 hover:shadow-card-hover cursor-pointer' : '',
            highlighted === s.n ? 'border-primary-400 flash-highlight' : 'border-border',
          ]"
        >
          <div class="flex items-start gap-2.5">
            <span
              class="shrink-0 w-6 h-6 rounded-lg flex items-center justify-center text-[11px] font-bold"
              :class="s.kind === 'web' ? 'bg-sky-100 text-sky-700' : 'bg-primary-100 text-primary-700'"
            >
              {{ s.n }}
            </span>
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2">
                <div class="text-xs font-semibold text-gray-900 truncate group-hover:text-primary-700">{{ s.title }}</div>
                <span
                  v-if="s.score !== undefined"
                  class="ml-auto shrink-0 text-[10px] font-mono text-gray-400"
                  :title="`Relevance score ${s.score.toFixed(3)}`"
                >
                  {{ s.score.toFixed(2) }}
                </span>
              </div>
              <div v-if="s.subtitle" class="text-[11px] text-gray-400 truncate">{{ s.subtitle }}</div>
              <p class="text-xs text-gray-600 mt-1 line-clamp-3 leading-relaxed">{{ s.snippet }}</p>
            </div>
          </div>
        </component>
      </div>
    </Transition>
  </div>
</template>
