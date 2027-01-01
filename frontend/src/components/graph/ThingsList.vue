<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { listEntities } from '../../api/graph'
import BaseButton from '../ui/BaseButton.vue'
import BaseSpinner from '../ui/BaseSpinner.vue'
import KindIcon from './KindIcon.vue'
import MergeDialog from './MergeDialog.vue'
import Pager from './Pager.vue'
import { errorMessage } from '../../stores/toast'
import { useGraphStore } from '../../stores/graph'
import type { EntitySummary, GraphSection } from '../../types/graph'
import { usePageQuery } from './pageQuery'
import { KIND_DOTS, count, sectionCounts } from './words'

const props = defineProps<{
  /** Lists one section, or without it what is in more than one. */
  section?: GraphSection
}>()

const PAGE_SIZE = 50
const ALL = 'all'
const store = useGraphStore()
const { query, text, set } = usePageQuery()

// A section opens on what its files are about, such as the candidates.
const main = computed(() => {
  const subject = props.section?.schema.document_subject ?? ''
  return props.section?.counts?.[subject] ? subject : ALL
})
const type = computed(() => text('type') || main.value)
const page = computed(() => Math.max(1, Number(text('page')) || 1))
const name = ref(text('q'))

const things = ref<EntitySummary[]>([])
const total = ref(0)
const loading = ref(false)
const error = ref('')
let request = 0
let timer: ReturnType<typeof setTimeout> | undefined

async function load() {
  const mine = ++request
  loading.value = true
  try {
    const { data } = await listEntities({
      section: props.section?.id,
      across: props.section ? undefined : true,
      type: type.value === ALL ? undefined : type.value,
      q: text('q') || undefined,
      page: page.value,
    })
    if (mine !== request) return
    if (!data.entities.length && page.value > 1) return set({ page: String(page.value - 1) }) // the last page is gone
    things.value = data.entities
    total.value = data.total
    error.value = ''
  } catch (err) {
    if (mine === request) error.value = errorMessage(err, 'Could not load the list')
  } finally {
    if (mine === request) loading.value = false
  }
}

// Reading a file changes the counts: show what was found in it.
watch([() => [type.value, text('q'), page.value].join('\n'), () => JSON.stringify(props.section?.counts)], load, { immediate: true })
watch(name, (value) => {
  clearTimeout(timer)
  timer = setTimeout(() => set({ q: value.trim() || undefined, page: undefined }), 300)
})
watch(() => query.value.q, () => {
  if (text('q') !== name.value.trim()) name.value = text('q') // Back to an earlier search
})
onBeforeUnmount(() => clearTimeout(timer))

// ---- Merging: what is picked stays picked while searching on ----
const picking = ref(false)
const picked = ref<EntitySummary[]>([])
const merging = ref(false)
const isPicked = (t: EntitySummary) => picked.value.some((p) => p.id === t.id)
const canPick = (t: EntitySummary) => !picked.value.length || picked.value[0].kind === t.kind

function toggle(t: EntitySummary) {
  if (isPicked(t)) picked.value = picked.value.filter((p) => p.id !== t.id)
  else if (canPick(t)) picked.value.push(t)
}
function stopPicking() {
  picking.value = false
  picked.value = []
}
async function onMerged() {
  merging.value = false
  stopPicking()
  await Promise.all([load(), store.refresh()])
}
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-col gap-3 lg:flex-row lg:items-center">
      <div v-if="section" class="flex flex-wrap gap-1.5">
        <button
          v-for="t in [...sectionCounts(section), { type: ALL, n: 0, label: 'Everything', kind: null }]"
          :key="t.type"
          type="button"
          :aria-pressed="type === t.type"
          :class="[
            'inline-flex items-center gap-1.5 rounded-full border px-3 py-1.5 text-xs font-medium transition-colors',
            type === t.type ? 'border-primary-600 bg-primary-600 text-white' : 'border-border bg-white text-gray-600 hover:border-gray-300 hover:text-gray-900',
          ]"
          @click="set({ type: t.type === main ? undefined : t.type, page: undefined })"
        >
          <span v-if="t.kind" :class="['h-1.5 w-1.5 rounded-full', type === t.type ? 'bg-white' : KIND_DOTS[t.kind]]" />
          {{ t.label }} <span v-if="t.n" class="tabular-nums opacity-60">{{ t.n.toLocaleString() }}</span>
        </button>
      </div>
      <div class="flex gap-2 lg:ml-auto">
        <label class="relative min-w-0 flex-1 lg:w-60">
          <svg class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-5-5m2-6a8 8 0 11-16 0 8 8 0 0116 0z" />
          </svg>
          <input
            v-model="name"
            placeholder="Search by name"
            aria-label="Search by name"
            class="w-full rounded-lg border border-border bg-white py-2 pl-9 pr-3 text-sm outline-none focus:border-primary-400 focus:ring-2 focus:ring-primary-500/10"
          />
        </label>
        <BaseButton v-if="!picking && total > 1" size="sm" variant="secondary" title="Join names that mean the same, such as AWS and Amazon Web Services" @click="picking = true">Merge duplicates</BaseButton>
      </div>
    </div>

    <p v-if="error" class="rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">{{ error }}</p>
    <div v-else-if="loading && !things.length" class="flex justify-center py-12"><BaseSpinner /></div>
    <p v-else-if="!things.length" class="rounded-2xl border border-dashed border-border py-14 text-center text-sm text-gray-500">
      {{ text('q') || text('type') ? 'Nothing matches.' : 'Nothing here yet.' }}
    </p>
    <ul v-else :class="['grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3', loading && 'opacity-60']">
      <li v-for="t in things" :key="t.id">
        <component
          :is="picking ? 'button' : RouterLink"
          v-bind="picking ? { type: 'button', disabled: !canPick(t), 'aria-pressed': isPicked(t) } : { to: `/graph/things/${t.id}` }"
          :class="[
            'flex h-full w-full items-start gap-3 rounded-xl border bg-white p-3.5 text-left transition-all disabled:cursor-not-allowed disabled:opacity-40',
            isPicked(t) ? 'border-primary-500 ring-2 ring-primary-500/20' : 'border-border hover:border-primary-200 hover:shadow-card-hover',
          ]"
          @click="picking && toggle(t)"
        >
          <KindIcon :kind="t.kind" :name="t.name" />
          <span class="min-w-0 flex-1">
            <span class="block truncate text-sm font-medium text-gray-900" :title="t.name">{{ t.name }}</span>
            <span v-if="t.related?.length" class="block truncate text-xs text-gray-500">{{ t.related.join(', ') }}</span>
            <span class="mt-0.5 block truncate text-[11px] text-gray-400">
              {{ count(t.files, 'file') }}<template v-if="type === ALL"> · {{ t.label }}</template><template v-if="t.sections.length > 1"> · {{ t.sections.length }} sections</template>
            </span>
          </span>
          <span
            v-if="picking"
            :class="['mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border', isPicked(t) ? 'border-primary-600 bg-primary-600 text-white' : 'border-gray-300']"
          >
            <svg v-if="isPicked(t)" class="h-3 w-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" /></svg>
          </span>
        </component>
      </li>
    </ul>
    <Pager :page="page" :total="total" :page-size="PAGE_SIZE" @go="(p) => set({ page: p > 1 ? String(p) : undefined }, 'push')" />

    <Transition name="pop">
      <div v-if="picking" class="sticky bottom-4 z-30 mx-auto flex max-w-3xl items-center gap-3 rounded-2xl border border-border bg-white px-4 py-3 shadow-elevated">
        <p v-if="!picked.length" class="flex-1 text-sm text-gray-600">Pick the ones that are the same.</p>
        <div v-else class="flex min-w-0 flex-1 flex-wrap gap-1.5">
          <button
            v-for="p in picked"
            :key="p.id"
            type="button"
            class="inline-flex max-w-[16rem] items-center gap-1.5 rounded-full bg-primary-50 px-2.5 py-1 text-xs font-medium text-primary-800 hover:bg-primary-100"
            :aria-label="`Remove ${p.name}`"
            @click="toggle(p)"
          ><span class="truncate">{{ p.name }}</span> <span aria-hidden="true">×</span></button>
        </div>
        <BaseButton size="sm" variant="secondary" @click="stopPicking">Cancel</BaseButton>
        <BaseButton size="sm" :disabled="picked.length < 2" @click="merging = true">Merge{{ picked.length > 1 ? ` ${picked.length}` : '' }}</BaseButton>
      </div>
    </Transition>
    <MergeDialog :open="merging" :things="picked" @close="merging = false" @merged="onMerged" />
  </div>
</template>
