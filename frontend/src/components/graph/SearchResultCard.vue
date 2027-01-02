<script setup lang="ts">
import { computed } from 'vue'
import KindIcon from './KindIcon.vue'
import type { Evidence, SearchForm, SearchReason, SearchResult } from '../../types/graph'
import { mayOverlap, overlap } from './profile'
import { count, place } from './words'

const props = defineProps<{ result: SearchResult; action: SearchForm['action'] }>()
const emit = defineEmits<{ open: [source: Evidence] }>()
/** How long both were there at once. */
function together(r: SearchReason): string {
  const time = overlap(r.sources)
  if (time) return `${time} together`
  const dated = new Set(r.sources.filter((s) => s.from && (s.to || s.ongoing)).map((s) => s.subject))
  if (dated.size < 2) return 'dates not given'
  return mayOverlap(r.sources) ? 'maybe, only years are given' : 'not at the same time'
}
const all = computed(() => props.result.matched === props.result.wanted)
</script>

<template>
  <article class="rounded-2xl border border-border bg-white p-4">
    <header class="flex items-center gap-3">
      <KindIcon :kind="result.entity.kind" :name="result.entity.name" />
      <div class="min-w-0 flex-1">
        <router-link :to="`/graph/things/${result.entity.id}`" class="block truncate text-sm font-semibold text-gray-900 hover:text-primary-700">{{ result.entity.name }}</router-link>
        <p v-if="result.with" class="truncate text-sm text-gray-500">and <router-link :to="`/graph/things/${result.with.id}`" class="font-semibold text-gray-900 hover:text-primary-700">{{ result.with.name }}</router-link></p>
        <p v-else class="truncate text-xs text-gray-500">
          {{ result.entity.related?.length ? result.entity.related.join(', ') : result.entity.label }}<template v-if="!result.wanted && result.entity.files"> · {{ count(result.entity.files, 'file') }}</template><template v-if="result.entity.sections.length > 1"> · {{ result.entity.sections.length }} sections</template>
        </p>
      </div>
      <p v-if="result.wanted > 1 || result.missing?.length" class="shrink-0 text-right text-xs">
        <span :class="['rounded-full px-2 py-0.5 font-medium', all ? 'bg-primary-50 text-primary-700' : 'bg-surface-tertiary text-gray-600']">{{ result.matched }} of {{ result.wanted }}</span>
        <span v-if="result.missing?.length" class="mt-1 block text-[11px] text-gray-500">missing {{ result.missing.join(', ') }}</span>
      </p>
    </header>
    <ul v-if="result.why?.length" class="mt-3 space-y-1.5 border-t border-border pt-3">
      <li v-for="(r, i) in result.why" :key="i" class="grid gap-x-3 gap-y-0.5 text-xs sm:grid-cols-[11rem_1fr]">
        <p class="truncate text-gray-500" :title="`${r.label} ${r.name}`">
          {{ r.label }}
          <router-link v-if="r.entity" :to="`/graph/things/${r.entity.id}`" class="font-semibold text-gray-900 hover:text-primary-700">{{ r.name }}</router-link>
          <b v-else class="font-semibold text-gray-900">{{ r.name }}</b>
          <span v-if="action === 'together'" class="block font-medium text-primary-700">{{ together(r) }}</span>
        </p>
        <div class="min-w-0 space-y-0.5">
          <button v-for="s in r.sources.slice(0, r.entity ? 4 : 1)" :key="s.fact_id || s.chunk_id" type="button" class="flex w-full min-w-0 items-baseline gap-2 text-left text-gray-600 hover:text-gray-900" title="Open the file at this sentence" @click="emit('open', s)">
            <span class="truncate">“{{ s.quote }}”</span>
            <span class="ml-auto max-w-[40%] shrink-0 truncate text-[11px] text-primary-700">{{ place(s) }}</span>
          </button>
        </div>
      </li>
    </ul>
  </article>
</template>
