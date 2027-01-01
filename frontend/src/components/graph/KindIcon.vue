<script setup lang="ts">
import { computed } from 'vue'
import type { GraphKind } from '../../types/graph'
import { KIND_STYLES } from './words'

const props = defineProps<{
  kind: GraphKind
  /** A person shows their initials instead of the icon. */
  name?: string
  size?: 'sm' | 'md' | 'lg'
}>()

const PATHS: Record<GraphKind, string> = {
  person: 'M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z',
  organization: 'M19 21V5a2 2 0 00-2-2H7a2 2 0 00-2 2v16m14 0h2m-2 0h-5m-9 0H3m2 0h5M9 7h1m-1 4h1m4-4h1m-1 4h1m-5 10v-5a1 1 0 011-1h2a1 1 0 011 1v5m-4 0h4',
  place: 'M17.657 16.657L13.414 20.9a2 2 0 01-2.827 0l-4.244-4.243a8 8 0 1111.314 0zM15 11a3 3 0 11-6 0 3 3 0 016 0z',
  product: 'M20 7l-8-4-8 4m16 0l-8 4m8-4v10l-8 4m0-10L4 7m8 4v10M4 7v10l8 4',
  topic: 'M7 7h.01M7 3h5a2 2 0 011.414.586l7 7a2 2 0 010 2.828l-7 7a2 2 0 01-2.828 0l-7-7A2 2 0 013 12V7a4 4 0 014-4z',
  work: 'M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z',
  event: 'M8 7V3m8 4V3m-9 8h10M5 21h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z',
  other: 'M8 12h.01M12 12h.01M16 12h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z',
}
const SIZES = {
  sm: { tile: 'h-7 w-7 rounded-lg text-[11px]', icon: 'h-4 w-4' },
  md: { tile: 'h-10 w-10 rounded-xl text-sm', icon: 'h-5 w-5' },
  lg: { tile: 'h-14 w-14 rounded-2xl text-lg', icon: 'h-7 w-7' },
}
const size = computed(() => SIZES[props.size ?? 'md'])
const initials = computed(() => {
  if (props.kind !== 'person' || !props.name) return ''
  const words = props.name.split(/\s+/).filter((w) => /^\p{L}/u.test(w))
  return [words[0], words.length > 1 ? words[words.length - 1] : ''].map((w) => w?.charAt(0) ?? '').join('').toUpperCase()
})
</script>

<template>
  <span :class="['inline-flex shrink-0 items-center justify-center font-semibold ring-1 ring-inset', size.tile, KIND_STYLES[kind]]" aria-hidden="true">
    <template v-if="initials">{{ initials }}</template>
    <svg v-else :class="size.icon" fill="none" viewBox="0 0 24 24" stroke="currentColor">
      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.7" :d="PATHS[kind]" />
    </svg>
  </span>
</template>
