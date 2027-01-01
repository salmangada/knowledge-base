<script setup lang="ts">
import { computed } from 'vue'
import ProfileSection from './ProfileSection.vue'
import SamePersonQuestion from './SamePersonQuestion.vue'
import type { ConnectionItem, EntityPage, Evidence, ProfileVersion } from '../../types/graph'
import { usePageQuery } from './pageQuery'
import { entriesOf, valuesOf } from './profile'
import { sentence } from './words'

const props = defineProps<{ thing: EntityPage; busy: string }>()
const emit = defineEmits<{
  open: [source: Evidence]
  file: [documentId: string]
  correct: [item: ConnectionItem, action: 'hide' | 'confirm' | 'clear']
  changed: []
}>()

const versions = computed(() => props.thing.versions ?? [])
const latest = computed(() => versions.value[0])

// The open version is kept in the address; 0 is all of them together.
const { text, set } = usePageQuery()
const no = computed(() => {
  const wanted = text('v')
  if (wanted === 'all' && versions.value.length > 1) return 0
  return versions.value.find((v) => String(v.no) === wanted)?.no ?? latest.value.no
})
const shown = computed(() => versions.value.find((v) => v.no === no.value) ?? latest.value)
const choose = (v: string) => set({ v: v === String(latest.value.no) ? undefined : v })

const parts = computed(() => (props.thing.profile?.parts ?? []).map((part) => ({ part, entries: entriesOf(props.thing, part) })))
const wide = computed(() => parts.value.filter((p) => p.part.show !== 'chips'))
const side = computed(() => parts.value.filter((p) => p.part.show === 'chips'))

const headline = computed(() => shown.value.details[props.thing.profile?.headline ?? ''] ?? '')
const LINKS: Record<string, (v: string) => string> = { email: (v) => `mailto:${v}`, phone: (v) => `tel:${v.replace(/[^\d+]/g, '')}` }
const contact = computed(() => {
  const from = no.value ? [shown.value] : versions.value
  return [...new Set(from.flatMap((v) => Object.keys(v.details)))]
    .filter((k) => k !== props.thing.profile?.headline)
    .flatMap((k) => valuesOf(from, k).map((value) => ({ label: sentence(k), value, href: LINKS[k]?.(value) })))
})

const fileName = (v: ProfileVersion) => v.title || v.file_name
const added = (v: ProfileVersion) => new Date(v.added_at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
</script>

<template>
  <div class="space-y-5">
    <SamePersonQuestion v-if="thing.kind === 'person'" :id="thing.id" :section-id="latest.section_id" @changed="emit('changed')" />

    <div v-if="versions.length > 1" class="flex flex-wrap items-stretch gap-2" role="tablist" aria-label="Versions">
      <button
        v-for="v in versions"
        :key="v.document_id"
        type="button"
        role="tab"
        :aria-selected="no === v.no"
        :class="['min-w-0 max-w-56 rounded-xl border px-4 py-2 text-left transition-all', no === v.no ? 'border-primary-500 bg-primary-50 ring-1 ring-primary-500/30' : 'border-border bg-white hover:border-primary-300']"
        @click="choose(String(v.no))"
      >
        <span class="flex items-center gap-2 text-sm font-semibold text-gray-900">v{{ v.no }}<span v-if="v === latest" class="rounded-full bg-primary-600 px-1.5 py-0.5 text-[10px] font-medium text-white">Latest</span></span>
        <span class="block truncate text-xs text-gray-500" :title="`Added ${added(v)}`">{{ fileName(v) }}</span>
      </button>
      <button
        type="button"
        role="tab"
        :aria-selected="no === 0"
        :class="['rounded-xl border px-4 py-2 text-left transition-all', no === 0 ? 'border-primary-500 bg-primary-50 ring-1 ring-primary-500/30' : 'border-border bg-white hover:border-primary-300']"
        @click="choose('all')"
      >
        <span class="block text-sm font-semibold text-gray-900">All</span>
        <span class="block text-xs text-gray-500">Together</span>
      </button>
    </div>

    <section class="flex flex-wrap items-center gap-x-5 gap-y-3 rounded-2xl border border-border bg-white p-5 shadow-card">
      <p v-if="headline" class="w-full text-base font-medium text-gray-900">{{ headline }}</p>
      <template v-for="c in contact" :key="c.label + c.value">
        <a v-if="c.href" :href="c.href" class="rounded-lg bg-surface-secondary px-2.5 py-1.5 text-sm text-gray-700 hover:bg-primary-50 hover:text-primary-700">{{ c.value }}</a>
        <span v-else class="text-sm text-gray-600" :title="c.label">{{ c.value }}</span>
      </template>
      <button v-if="no" type="button" class="ml-auto text-sm font-medium text-primary-700 hover:underline" @click="emit('file', shown.document_id)">Open the file</button>
    </section>

    <div class="grid grid-cols-1 items-start gap-5 lg:grid-cols-3">
      <div v-for="(column, i) in [wide, side]" :key="i" :class="['min-w-0 space-y-5', i === 0 && 'lg:col-span-2']">
        <ProfileSection
          v-for="p in column"
          :key="`${p.part.connection}-${no}`"
          :part="p.part"
          :entries="p.entries"
          :versions="versions"
          :no="no"
          :busy="busy"
          @open="emit('open', $event)"
          @correct="(item, action) => emit('correct', item, action)"
        />
      </div>
    </div>
  </div>
</template>
