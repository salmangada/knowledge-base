<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseSpinner from '../components/ui/BaseSpinner.vue'
import BaseEmptyState from '../components/ui/BaseEmptyState.vue'
import Breadcrumbs from '../components/graph/Breadcrumbs.vue'
import KindIcon from '../components/graph/KindIcon.vue'
import SearchPanel from '../components/graph/SearchPanel.vue'
import ThingsList from '../components/graph/ThingsList.vue'
import SectionFiles from '../components/graph/SectionFiles.vue'
import ReviewList from '../components/graph/ReviewList.vue'
import SectionSettings from '../components/graph/SectionSettings.vue'
import { useGraphStore } from '../stores/graph'
import { useSettingsStore } from '../stores/settings'
import { errorMessage } from '../stores/toast'
import { usePageQuery } from '../components/graph/pageQuery'
import { mainKind } from '../components/graph/words'

const store = useGraphStore()
const settings = useSettingsStore()
const route = useRoute()
const { query, text, set } = usePageQuery()

const id = String(route.params.id)
const error = ref('')

type Tab = 'things' | 'search' | 'files' | 'review' | 'settings'
const tabs = computed(() => [
  { key: 'things' as Tab, label: 'People & things' },
  { key: 'search' as Tab, label: 'Search' },
  { key: 'files' as Tab, label: 'Files', n: store.section?.files },
  { key: 'review' as Tab, label: 'To review', n: store.section?.reviews, attention: true },
  { key: 'settings' as Tab, label: 'Settings' },
])
// A section without files opens where they are added.
const first = ref<Tab>('things')
const tab = computed<Tab>(() => tabs.value.find((t) => t.key === text('tab'))?.key ?? first.value)

/** Another tab starts without the filter and page of this one. */
function show(next: Tab) {
  if (next === tab.value) return
  set({ tab: next, type: undefined, q: undefined, page: undefined, ask: undefined }, 'push')
}

// A thing's page links back to this list as it is now.
watch(query, () => (store.lastSeen = { sectionId: id, path: route.fullPath }), { immediate: true })

onMounted(async () => {
  settings.fetch()
  try {
    await store.open(id)
    if (!Object.keys(store.section?.counts ?? {}).length) first.value = 'files'
  } catch (err: any) {
    error.value = err?.response?.status === 404 ? 'This section does not exist.' : errorMessage(err, 'Could not load the section')
  }
})
onUnmounted(() => store.close())
</script>

<template>
  <div class="mx-auto max-w-6xl px-4 py-8 sm:px-8">
    <Breadcrumbs :links="[{ label: 'Graph', to: '/graph' }]" :here="store.section?.name ?? ''" />
    <BaseEmptyState v-if="error" :title="error" />
    <div v-else-if="!store.section" class="flex justify-center py-20"><BaseSpinner size="lg" /></div>
    <template v-else>
      <header class="mt-4 flex items-center gap-4">
        <KindIcon :kind="mainKind(store.section.schema)" size="lg" />
        <div class="min-w-0 flex-1">
          <h1 class="truncate text-2xl font-semibold tracking-tight text-gray-900">{{ store.section.name }}</h1>
          <p class="mt-0.5 truncate text-sm text-gray-500">{{ store.section.description || store.section.schema.description }}</p>
        </div>
        <BaseButton v-if="tab !== 'files'" @click="show('files')">Add files</BaseButton>
      </header>
      <nav class="mt-6 flex gap-1 overflow-x-auto border-b border-border" aria-label="Section">
        <button
          v-for="t in tabs"
          :key="t.key"
          type="button"
          :aria-current="tab === t.key ? 'page' : undefined"
          :class="[
            '-mb-px inline-flex shrink-0 items-center gap-1.5 border-b-2 px-3 py-2.5 text-sm font-medium transition-colors',
            tab === t.key ? 'border-primary-600 text-primary-700' : 'border-transparent text-gray-500 hover:text-gray-900',
          ]"
          @click="show(t.key)"
        >
          {{ t.label }}
          <span
            v-if="t.n"
            :class="['rounded-full px-1.5 py-0.5 text-[11px] tabular-nums leading-none', t.attention ? 'bg-amber-100 text-amber-800' : 'bg-surface-tertiary text-gray-500']"
          >{{ t.n.toLocaleString() }}</span>
        </button>
      </nav>
      <div class="pt-5">
        <ThingsList v-if="tab === 'things'" :section="store.section" />
        <SearchPanel v-else-if="tab === 'search'" :section="store.section" />
        <SectionFiles v-else-if="tab === 'files'" />
        <ReviewList v-else-if="tab === 'review'" :section-id="store.section.id" />
        <SectionSettings v-else :section="store.section" />
      </div>
    </template>
  </div>
</template>
