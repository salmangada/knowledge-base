<script setup lang="ts">
import { ref } from 'vue'
import type { ChatSource } from './types'

const props = defineProps<{ sources: ChatSource[] }>()

const hover = ref<{ source: ChatSource; top: number; left: number } | null>(null)

function show(n: number, el: HTMLElement) {
  const source = props.sources.find((s) => s.n === n)
  if (!source) return
  const rect = el.getBoundingClientRect()
  const width = 320
  const left = Math.min(Math.max(8, rect.left + rect.width / 2 - width / 2), window.innerWidth - width - 8)
  hover.value = { source, top: rect.bottom + 8, left }
}

function hide() {
  hover.value = null
}

defineExpose({ show, hide })
</script>

<template>
  <Teleport to="body">
    <Transition name="pop">
      <div
        v-if="hover"
        class="fixed z-[60] w-80 rounded-xl border border-border bg-white p-3 shadow-elevated pointer-events-none"
        :style="{ top: `${hover.top}px`, left: `${hover.left}px` }"
      >
        <div class="flex items-center gap-2">
          <span
            class="w-5 h-5 rounded-md flex items-center justify-center text-[10px] font-bold shrink-0"
            :class="hover.source.kind === 'web' ? 'bg-sky-100 text-sky-700' : 'bg-primary-100 text-primary-700'"
          >
            {{ hover.source.n }}
          </span>
          <span class="text-xs font-semibold text-gray-900 truncate">{{ hover.source.title }}</span>
        </div>
        <div v-if="hover.source.subtitle" class="text-[11px] text-gray-400 mt-0.5 truncate">{{ hover.source.subtitle }}</div>
        <p class="text-xs text-gray-600 mt-1.5 line-clamp-4 leading-relaxed">{{ hover.source.snippet }}</p>
      </div>
    </Transition>
  </Teleport>
</template>
