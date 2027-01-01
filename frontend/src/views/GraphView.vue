<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listEntities } from '../api/graph'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'
import DatabaseNotice from '../components/graph/DatabaseNotice.vue'
import KindIcon from '../components/graph/KindIcon.vue'
import SectionFormModal from '../components/graph/SectionFormModal.vue'
import ThingsList from '../components/graph/ThingsList.vue'
import { useGraphStore } from '../stores/graph'
import { errorMessage } from '../stores/toast'
import type { EntitySummary, GraphSection } from '../types/graph'
import { usePageQuery } from '../components/graph/pageQuery'
import { KIND_DOTS, count, mainKind, sectionCounts } from '../components/graph/words'

const store = useGraphStore()
const router = useRouter()
const { text, set } = usePageQuery()

const loading = ref(true)
const error = ref('')
const creating = ref(false)
const template = ref('') // chosen on the empty page
// What is in more than one section: the first ones, and the list on demand.
const SHOWN = 12
const shared = ref<{ things: EntitySummary[]; total: number }>({ things: [], total: 0 })
const showShared = computed(() => text('shared') === '1')

onMounted(async () => {
  try {
    await store.fetchSections()
    if (store.sections.length > 1) {
      const { data } = await listEntities({ across: true })
      shared.value = { things: data.entities.slice(0, SHOWN), total: data.total }
    } else if (!store.sections.length) {
      await store.fetchTemplates()
    }
  } catch (err) {
    error.value = errorMessage(err, 'Could not load your sections')
  } finally {
    loading.value = false
  }
})

function create(from = '') {
  template.value = from
  creating.value = true
}

function onCreated(section: GraphSection) {
  creating.value = false
  router.push(`/graph/sections/${section.id}`)
}
</script>

<template>
  <div class="mx-auto max-w-6xl space-y-6 px-4 py-8 sm:px-8">
    <header class="flex items-center gap-4">
      <div class="min-w-0 flex-1">
        <h1 class="text-2xl font-semibold tracking-tight text-gray-900">Graph</h1>
        <p class="mt-1 text-sm text-gray-500">The people, companies and topics in your files, and how they connect.</p>
      </div>
      <BaseButton v-if="store.sections.length" @click="create()">New section</BaseButton>
    </header>

    <DatabaseNotice :database="store.database" />
    <p v-if="error" class="rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">{{ error }}</p>

    <div v-if="loading && !store.sections.length" class="flex justify-center py-16"><BaseSpinner size="lg" /></div>

    <section v-else-if="!store.sections.length && !error" class="rounded-2xl border border-border bg-white px-6 py-10 text-center shadow-card">
      <h2 class="text-lg font-semibold text-gray-900">What are your files about?</h2>
      <div class="mx-auto mt-6 grid max-w-3xl gap-4 sm:grid-cols-3">
        <button
          v-for="t in store.templates"
          :key="t.id"
          type="button"
          class="flex flex-col items-start rounded-xl border border-border p-5 text-left transition-all hover:-translate-y-0.5 hover:border-primary-300 hover:shadow-card-hover"
          @click="create(t.id)"
        >
          <KindIcon :kind="mainKind(t.schema)" />
          <span class="mt-3 block text-sm font-semibold text-gray-900">{{ t.schema.name }}</span>
          <span class="mt-1 block text-xs leading-relaxed text-gray-500">{{ t.schema.description }}</span>
        </button>
      </div>
    </section>

    <div v-else class="grid grid-cols-1 gap-5 sm:grid-cols-2 lg:grid-cols-3">
      <router-link
        v-for="s in store.sections"
        :key="s.id"
        :to="`/graph/sections/${s.id}`"
        class="group flex flex-col rounded-2xl border border-border bg-white shadow-card transition-all hover:-translate-y-0.5 hover:border-primary-200 hover:shadow-elevated"
      >
        <span class="flex flex-1 flex-col p-5">
          <span class="flex items-center gap-3">
            <KindIcon :kind="mainKind(s.schema)" />
            <span class="min-w-0 flex-1">
              <span class="block truncate text-base font-semibold text-gray-900 group-hover:text-primary-700">{{ s.name }}</span>
              <span class="block truncate text-xs text-gray-500">{{ s.description || s.schema.description }}</span>
            </span>
          </span>
          <span v-if="sectionCounts(s).length" class="mt-5 grid grid-cols-2 gap-x-4 gap-y-3">
            <span v-for="c in sectionCounts(s).slice(0, 4)" :key="c.type" class="min-w-0">
              <span class="block text-xl font-semibold tabular-nums leading-tight text-gray-900">{{ c.n.toLocaleString() }}</span>
              <span class="flex items-center gap-1.5 text-xs text-gray-500">
                <span :class="['h-1.5 w-1.5 shrink-0 rounded-full', KIND_DOTS[c.kind]]" /><span class="truncate">{{ c.label }}</span>
              </span>
            </span>
          </span>
          <span v-else class="mt-5 flex flex-1 items-center justify-center rounded-xl bg-surface-secondary px-3 py-6 text-sm text-gray-500">
            {{ s.files ? 'Reading the files…' : 'Add your first files' }}
          </span>
        </span>
        <span class="flex items-center gap-2 border-t border-border px-5 py-3 text-xs text-gray-500">
          {{ count(s.files, 'file') }}
          <span v-if="!s.link_across" title="Shares nothing with your other sections">· Separate</span>
          <span v-if="s.reviews" class="ml-auto rounded-full bg-amber-100 px-2 py-0.5 font-medium text-amber-800">{{ s.reviews }} to review</span>
          <svg v-else class="ml-auto h-4 w-4 text-gray-300 transition-all group-hover:translate-x-0.5 group-hover:text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7" />
          </svg>
        </span>
      </router-link>
      <button
        v-if="store.sections.length % 3"
        type="button"
        class="flex min-h-[12rem] flex-col items-center justify-center gap-2 rounded-2xl border-2 border-dashed border-border text-sm font-medium text-gray-500 transition-colors hover:border-primary-300 hover:bg-white hover:text-primary-700"
        @click="create()"
      >
        <svg class="h-6 w-6" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M12 5v14m-7-7h14" />
        </svg>
        New section
      </button>
    </div>

    <section v-if="shared.total" class="rounded-2xl border border-border bg-white p-5 shadow-card">
      <div class="flex items-center justify-between gap-3">
        <h2 class="text-sm font-semibold text-gray-900">In more than one section <span class="ml-1 font-normal tabular-nums text-gray-400">{{ shared.total.toLocaleString() }}</span></h2>
        <button
          v-if="showShared || shared.total > shared.things.length"
          type="button"
          class="text-xs font-medium text-primary-700 hover:underline"
          :aria-expanded="showShared"
          @click="set({ shared: showShared ? undefined : '1', page: undefined, q: undefined })"
        >{{ showShared ? 'Show less' : 'See all' }}</button>
      </div>
      <ThingsList v-if="showShared" class="mt-4" />
      <div v-else class="mt-3 flex flex-wrap gap-2">
        <router-link
          v-for="t in shared.things"
          :key="t.id"
          :to="`/graph/things/${t.id}`"
          class="inline-flex max-w-full items-center gap-2 rounded-full border border-border bg-surface-secondary px-3 py-1.5 text-sm text-gray-800 transition-colors hover:border-primary-300 hover:bg-white"
        >
          <span :class="['h-2 w-2 shrink-0 rounded-full', KIND_DOTS[t.kind]]" /><span class="truncate">{{ t.name }}</span>
        </router-link>
      </div>
    </section>

    <SectionFormModal :open="creating" :template="template" @close="creating = false" @created="onCreated" />
  </div>
</template>
