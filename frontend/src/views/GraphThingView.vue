<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import * as graphApi from '../api/graph'
import { getDocument } from '../api/documents'
import BaseSpinner from '../components/ui/BaseSpinner.vue'
import BaseEmptyState from '../components/ui/BaseEmptyState.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import ConfirmDialog from '../components/ui/ConfirmDialog.vue'
import DocumentDrawer from '../components/DocumentDrawer.vue'
import Breadcrumbs from '../components/graph/Breadcrumbs.vue'
import ConnectionGroup from '../components/graph/ConnectionGroup.vue'
import KindIcon from '../components/graph/KindIcon.vue'
import MergeDialog from '../components/graph/MergeDialog.vue'
import ProfileView from '../components/graph/ProfileView.vue'
import { useGraphStore } from '../stores/graph'
import { errorMessage, useToastStore } from '../stores/toast'
import type { CitedPassage } from '../components/citation'
import type { Document } from '../types'
import type { ConnectionItem, EntityPage, Evidence, MentionedIn } from '../types/graph'
import { MATCHED_BY, count, sentence } from '../components/graph/words'

const route = useRoute()
const router = useRouter()
const toast = useToastStore()
const store = useGraphStore()

const id = String(route.params.id)
const thing = ref<EntityPage | null>(null)
const error = ref('')
const busy = ref('')

async function load() {
  try {
    const { data } = await graphApi.getEntity(id)
    thing.value = data
  } catch (err: any) {
    error.value = err?.response?.status === 404 ? 'This page is gone' : errorMessage(err, 'Could not load the page')
  }
}
onMounted(load)

// One row per file, though a file can name it in several ways.
const files = computed(() => {
  const rows = new Map<string, MentionedIn & { names: string[] }>()
  for (const d of thing.value?.documents ?? []) {
    const row = rows.get(d.document_id)
    if (!row) rows.set(d.document_id, { ...d, names: [d.name] })
    else if (!row.names.includes(d.name)) row.names.push(d.name)
  }
  return [...rows.values()]
})
// What the profile does not show: other connections, and what only files about
// something else say.
const others = computed(() => {
  const page = thing.value
  if (!page?.profile) return page?.connections ?? []
  const own = new Set(page.versions?.map((v) => v.document_id))
  const shown = new Set(page.profile.parts.map((p) => p.connection))
  return page.connections.flatMap((g) => {
    if (g.inverse || !shown.has(g.type)) return [g]
    const items = g.items.filter((i) => !i.sources.some((s) => own.has(s.document_id)))
    return items.length ? [{ ...g, items, total: items.length }] : []
  })
})
// Back to the section it was opened from, with its filter and page.
const links = computed(() => {
  const from = thing.value?.appears_in.find((s) => s.section_id === store.lastSeen.sectionId)
  const section = from ?? thing.value?.appears_in[0]
  return [
    { label: 'Graph', to: '/graph' },
    ...(section ? [{ label: section.name, to: from ? store.lastSeen.path : `/graph/sections/${section.section_id}` }] : []),
  ]
})
const sectionName = (sectionId: string) => thing.value?.appears_in.find((s) => s.section_id === sectionId)?.name ?? ''

// ---- Reading a source ----
const opened = ref<{ document: Document; cited?: CitedPassage } | null>(null)
let openRequest = 0

async function open(documentId: string, cited?: CitedPassage) {
  const mine = ++openRequest
  try {
    const { data } = await getDocument(documentId)
    if (mine === openRequest) opened.value = { document: data, cited }
  } catch (err) {
    toast.error('Could not open the file', errorMessage(err))
  }
}
const openSource = (s: Evidence) =>
  open(s.document_id, { chunkId: s.chunk_id, chunkIndex: s.chunk_index, page: s.page, text: s.quote, quote: s.quote })

// ---- Corrections ----
async function correct(item: ConnectionItem, action: 'hide' | 'confirm' | 'clear') {
  if (busy.value) return
  busy.value = item.entity.id
  try {
    await graphApi.correctFact(item.sources[0].fact_id, action)
    await load()
  } catch (err) {
    toast.error('Could not save', errorMessage(err))
  } finally {
    busy.value = ''
  }
}

const merging = ref(false)
async function onMerged() {
  merging.value = false
  await load()
}

const separating = ref<MentionedIn | null>(null)
const saving = ref(false)
async function separate() {
  const file = separating.value
  if (!file) return
  saving.value = true
  try {
    const { data } = await graphApi.separateFile(id, file.document_id)
    separating.value = null
    toast.success('Now on its own page')
    router.push(`/graph/things/${data.entity_id}`)
  } catch (err) {
    toast.error('Could not separate the file', errorMessage(err))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div :class="['mx-auto px-4', thing && !thing.profile ? 'max-w-4xl' : 'max-w-6xl', 'py-8 sm:px-8']">
    <Breadcrumbs :links="links" :here="thing?.name ?? ''" />
    <BaseEmptyState v-if="error" :title="error" description="It may have been joined with another page, or the files that mention it were deleted." />
    <div v-else-if="!thing" class="flex justify-center py-20"><BaseSpinner size="lg" /></div>
    <div v-else class="mt-4 space-y-8">
      <header class="flex items-start gap-4">
        <KindIcon :kind="thing.kind" :name="thing.name" size="lg" />
        <div class="min-w-0 flex-1">
          <h1 class="break-words text-2xl font-semibold tracking-tight text-gray-900">{{ thing.name }}</h1>
          <p class="mt-0.5 text-sm text-gray-500">
            {{ thing.label }}<template v-if="thing.aliases.length"> · also written {{ thing.aliases.map((a) => `“${a}”`).join(', ') }}</template>
          </p>
          <dl v-if="!thing.profile && Object.keys(thing.details).length" class="mt-3 flex flex-wrap gap-x-5 gap-y-1 text-sm">
            <div v-for="(values, key) in thing.details" :key="key">
              <dt class="inline text-gray-400">{{ sentence(String(key)) }}</dt> <dd class="inline text-gray-800">{{ values.join(', ') }}</dd>
            </div>
          </dl>
          <p class="mt-3 flex flex-wrap items-center gap-1.5 text-xs text-gray-500">
            Appears in
            <router-link
              v-for="s in thing.appears_in"
              :key="s.section_id"
              :to="`/graph/sections/${s.section_id}`"
              class="rounded-full bg-surface-tertiary px-2.5 py-1 font-medium text-gray-700 hover:bg-primary-50 hover:text-primary-700"
            >{{ s.name }} <span class="text-gray-400">{{ count(s.files, 'file') }}</span></router-link>
          </p>
        </div>
        <BaseButton size="sm" variant="secondary" title="Join it with another name for the same thing" @click="merging = true">Merge</BaseButton>
      </header>

      <ProfileView
        v-if="thing.profile"
        :thing="thing"
        :busy="busy"
        @open="openSource"
        @file="open($event)"
        @correct="correct"
        @changed="load"
      />
      <p v-else-if="!thing.connections.length" class="rounded-xl border border-border bg-white px-4 py-8 text-center text-sm text-gray-500">
        The files mention {{ thing.name }} but do not say how it connects to anything.
      </p>
      <ConnectionGroup
        v-for="g in others"
        :key="`${g.label}-${g.inverse}`"
        :group="g"
        :busy="busy"
        @open="openSource"
        @correct="correct"
      />

      <section>
        <h2 class="flex items-baseline gap-2 text-sm font-semibold text-gray-900">Files <span class="text-xs font-normal text-gray-400">{{ files.length }}</span></h2>
        <ul class="mt-2 divide-y divide-border rounded-xl border border-border bg-white">
          <li v-for="f in files" :key="f.document_id" class="flex items-center gap-3 px-4 py-2.5">
            <button type="button" class="min-w-0 flex-1 text-left" @click="open(f.document_id)">
              <span class="block truncate text-sm font-medium text-gray-900 hover:text-primary-700">{{ f.title || f.file_name }}</span>
              <span class="block truncate text-xs text-gray-400">
                {{ sectionName(f.section_id) }} · written “{{ f.names.join('”, “') }}”<template v-if="MATCHED_BY[f.matched_by]"> · {{ MATCHED_BY[f.matched_by] }}</template>
              </span>
            </button>
            <button v-if="files.length > 1" type="button" class="shrink-0 text-xs text-gray-500 hover:text-red-600 hover:underline" @click="separating = f">
              {{ thing.kind === 'person' ? 'This is someone else' : 'This is another one' }}
            </button>
          </li>
        </ul>
      </section>
    </div>

    <MergeDialog v-if="thing" :open="merging" :things="[thing]" @close="merging = false" @merged="onMerged" />
    <DocumentDrawer :document="opened?.document ?? null" :cited="opened?.cited" in-section @close="opened = null" />
    <ConfirmDialog
      :open="!!separating"
      title="Separate this file?"
      :description="separating && thing ? `What “${separating.title || separating.file_name}” says moves to its own page, and the two are kept apart. You can undo this on the section's To review tab.` : ''"
      confirm-label="Separate"
      :loading="saving"
      @close="separating = null"
      @confirm="separate"
    />
  </div>
</template>
