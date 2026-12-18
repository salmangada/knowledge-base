<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from 'vue'
import type { ChatSource } from '../chat/types'

defineProps<{ sources: ChatSource[] }>()

const root = ref<HTMLElement | null>(null)
const highlighted = ref<number | null>(null)
let timer: ReturnType<typeof setTimeout> | undefined

/** Scrolls to source n and flashes its card (used by citation clicks). */
async function focus(n: number) {
  highlighted.value = null
  await nextTick()
  highlighted.value = n
  root.value?.querySelector(`[data-source="${n}"]`)?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  clearTimeout(timer)
  timer = setTimeout(() => (highlighted.value = null), 1300)
}

onBeforeUnmount(() => clearTimeout(timer))
defineExpose({ focus })
</script>

<template>
  <div ref="root">
    <h2 class="text-[10px] font-semibold uppercase tracking-wider text-gray-400 px-1 mb-2">Sources · {{ sources.length }}</h2>
    <ol class="space-y-2">
      <li
        v-for="s in sources"
        :key="s.n"
        :data-source="s.n"
        :class="[
          'rounded-xl border bg-white p-2.5 transition-colors',
          highlighted === s.n ? 'border-primary-400 flash-highlight' : 'border-border',
        ]"
      >
        <div class="flex items-start gap-2">
          <span
            class="shrink-0 w-5 h-5 rounded-md flex items-center justify-center text-[10px] font-bold"
            :class="s.kind === 'web' ? 'bg-sky-100 text-sky-700' : 'bg-primary-100 text-primary-700'"
          >
            {{ s.n }}
          </span>
          <div class="min-w-0 flex-1">
            <a
              v-if="s.url"
              :href="s.url"
              target="_blank"
              rel="noopener noreferrer"
              class="block text-xs font-semibold text-gray-900 hover:text-primary-700 line-clamp-2 break-words"
            >
              {{ s.title }}
            </a>
            <div v-else class="text-xs font-semibold text-gray-900 line-clamp-2 break-words">{{ s.title }}</div>
            <div v-if="s.subtitle" class="text-[11px] text-gray-400 truncate">{{ s.subtitle }}</div>
            <p v-if="s.snippet" class="text-[11px] text-gray-500 mt-1 line-clamp-3 leading-relaxed">{{ s.snippet }}</p>
          </div>
        </div>
      </li>
    </ol>
  </div>
</template>
