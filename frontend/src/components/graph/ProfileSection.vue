<script setup lang="ts">
import { computed, ref } from 'vue'
import ProfileSources from './ProfileSources.vue'
import type { ConnectionItem, Evidence, ProfilePart, ProfileVersion } from '../../types/graph'
import { droppedIn, listed, period, rowsOf, timeOf, type Entry, type Row } from './profile'

const props = defineProps<{ part: ProfilePart; entries: Entry[]; versions: ProfileVersion[]; no: number; busy: string }>()
const emit = defineEmits<{ open: [source: Evidence]; correct: [item: ConnectionItem, action: 'hide' | 'confirm' | 'clear'] }>()

const rows = computed(() => rowsOf(props.entries, props.versions, props.part, props.no))
const dropped = computed(() => droppedIn(props.entries, props.no).map((e) => e.item.entity.name))
const total = computed(() => timeOf(rows.value.filter((r) => !r.entry.item.hidden).map((r) => r.now)))

const openKey = ref('')
const opened = computed(() => rows.value.find((r) => r.entry.key === openKey.value))
const toggle = (r: Row) => (openKey.value = openKey.value === r.entry.key ? '' : r.entry.key)

const main = (r: Row) => (props.part.main && r.now.details?.[props.part.main]) || ''
const name = (r: Row) => r.entry.item.entity.name
const tag = (r: Row) => (r.isNew ? 'New' : r.only.length ? r.only.map((n) => `v${n}`).join(', ') : '')
const struck = (r: Row) => (r.entry.item.hidden ? 'text-gray-400 line-through' : '')
</script>

<template>
  <section v-if="part.off || rows.length || dropped.length" class="rounded-2xl border border-border bg-white p-5 shadow-card">
    <h2 class="flex items-baseline gap-2 text-base font-semibold text-gray-900">
      {{ part.title }} <span v-if="rows.length" class="text-xs font-normal tabular-nums text-gray-400">{{ rows.length }}</span>
      <span v-if="part.total && total" class="ml-auto text-xs font-medium text-primary-700" title="Overlapping time counts once">{{ total }} in total</span>
    </h2>

    <p v-if="part.off" class="mt-3 flex items-center gap-3 rounded-xl border border-dashed border-gray-300 px-4 py-3 text-sm text-gray-500">
      Not read from your files yet.
      <router-link :to="`/graph/sections/${versions[0].section_id}?tab=settings`" class="ml-auto font-medium text-primary-700 hover:underline">Turn on</router-link>
    </p>

    <ol v-if="part.show === 'timeline' && rows.length" class="mt-4 space-y-1 border-l-2 border-primary-100">
      <li v-for="r in rows" :key="r.entry.key" class="relative pl-3">
        <span :class="['absolute -left-[6px] top-4 h-2.5 w-2.5 rounded-full ring-4 ring-white', r.now.ongoing ? 'bg-primary-500' : 'bg-primary-200']" />
        <button type="button" :aria-expanded="openKey === r.entry.key" class="group flex w-full items-start gap-3 rounded-xl px-3 py-2.5 text-left transition-colors hover:bg-surface-secondary" @click="toggle(r)">
          <span class="min-w-0 flex-1">
            <span class="flex flex-wrap items-center gap-2">
              <span :class="['text-sm font-semibold text-gray-900', struck(r)]">{{ main(r) || name(r) }}</span>
              <span v-if="tag(r)" class="rounded-full bg-sky-50 px-2 py-0.5 text-[11px] font-medium text-sky-700">{{ tag(r) }}</span>
            </span>
            <span v-if="main(r)" :class="['block text-sm text-gray-600', struck(r)]">{{ name(r) }}</span>
            <span v-if="period(r.now)" class="mt-0.5 block text-xs text-gray-500">
              {{ period(r.now) }}<template v-if="part.total && timeOf([r.now])"> · {{ timeOf([r.now]) }}</template>
            </span>
            <span v-for="d in r.differs" :key="d.no" class="mt-1 block text-xs text-amber-700">v{{ d.no }} says {{ d.dates }}</span>
          </span>
          <svg :class="['mt-1 h-4 w-4 shrink-0 text-gray-300 chevron-rotate group-hover:text-gray-500', openKey === r.entry.key && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
          </svg>
        </button>
        <Transition name="slide-fade">
          <ProfileSources v-if="openKey === r.entry.key" class="mb-2 ml-3" :row="r" :busy="busy" @open="emit('open', $event)" @correct="(i, a) => emit('correct', i, a)" />
        </Transition>
      </li>
    </ol>

    <ul v-else-if="part.show === 'cards' && rows.length" class="mt-4 grid grid-cols-1 items-start gap-3 sm:grid-cols-2">
      <li v-for="r in rows" :key="r.entry.key" :class="['rounded-xl border transition-all', openKey === r.entry.key ? 'border-primary-200 shadow-card-hover sm:col-span-2' : 'border-border hover:border-primary-300']">
        <button type="button" :aria-expanded="openKey === r.entry.key" class="block w-full p-4 text-left" @click="toggle(r)">
          <span class="flex flex-wrap items-center gap-2">
            <span :class="['text-sm font-semibold text-gray-900', struck(r)]">{{ name(r) }}</span>
            <span v-if="tag(r)" class="rounded-full bg-sky-50 px-2 py-0.5 text-[11px] font-medium text-sky-700">{{ tag(r) }}</span>
          </span>
          <span v-if="main(r) || period(r.now)" class="mt-0.5 block text-xs text-gray-500">{{ [main(r), period(r.now)].filter(Boolean).join(' · ') }}</span>
          <span v-if="r.now.details?.summary" :class="['mt-2 block text-xs leading-relaxed text-gray-600', openKey !== r.entry.key && 'line-clamp-3']">{{ r.now.details.summary }}</span>
          <span v-if="r.now.details?.technologies" class="mt-2.5 flex flex-wrap gap-1">
            <span v-for="t in listed(r.now.details.technologies)" :key="t" class="rounded-full bg-primary-50 px-2 py-0.5 text-[11px] text-primary-700">{{ t }}</span>
          </span>
        </button>
        <ProfileSources v-if="openKey === r.entry.key" class="mx-3 mb-3" :row="r" :busy="busy" @open="emit('open', $event)" @correct="(i, a) => emit('correct', i, a)" />
      </li>
    </ul>

    <template v-else>
      <ul v-if="rows.length" class="mt-3 flex flex-wrap gap-1.5">
        <li v-for="r in rows" :key="r.entry.key">
          <button
            type="button"
            :aria-expanded="openKey === r.entry.key"
            :title="tag(r)"
            :class="[
              'inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-left text-xs font-medium transition-colors',
              openKey === r.entry.key ? 'bg-primary-600 text-white' : 'bg-primary-50 text-primary-800 hover:bg-primary-100',
              struck(r),
            ]"
            @click="toggle(r)"
          ><span v-if="r.isNew" class="h-1.5 w-1.5 shrink-0 rounded-full bg-sky-400" />{{ name(r) }}</button>
        </li>
      </ul>
      <Transition name="slide-fade">
        <ProfileSources v-if="opened" :key="openKey" class="mt-3" :row="opened" :busy="busy" @open="emit('open', $event)" @correct="(i, a) => emit('correct', i, a)" />
      </Transition>
      <p v-if="rows.some((r) => r.isNew)" class="mt-3 flex items-center gap-1.5 text-xs text-gray-400"><span class="h-1.5 w-1.5 rounded-full bg-sky-400" />New since v{{ no - 1 }}</p>
    </template>

    <p v-if="dropped.length" class="mt-3 text-xs text-gray-500">In v{{ no - 1 }} but not here: {{ dropped.join(', ') }}</p>
  </section>
</template>
