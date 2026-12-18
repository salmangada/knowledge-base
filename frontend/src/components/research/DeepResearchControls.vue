<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import PillDropdown, { type PillOption } from '../chat/PillDropdown.vue'
import KBSelector from '../KBSelector.vue'
import { useDeepResearchStore } from '../../stores/deepResearch'
import { useDocumentStore } from '../../stores/documents'
import type { Preset, SourcesMode } from '../../api/deepResearch'

const props = defineProps<{ webAvailable: boolean }>()

const deep = useDeepResearchStore()
const docStore = useDocumentStore()

// A saved selection may name knowledge bases deleted since; the server would
// reject them, so drop them once the real list is known.
onMounted(async () => {
  if (docStore.knowledgeBases.length === 0 && !(await docStore.fetchKnowledgeBases())) return
  deep.pruneKbIds(docStore.knowledgeBases.map((kb) => kb.id))
})
watch(
  () => docStore.knowledgeBases,
  (kbs) => {
    if (kbs.length > 0) deep.pruneKbIds(kbs.map((kb) => kb.id))
  }
)

const presetOptions: PillOption[] = [
  { value: 'quick', label: 'Quick', description: '~1 min · 3 sections' },
  { value: 'standard', label: 'Standard', description: '~2–4 min · 5 sections' },
  { value: 'deep', label: 'Deep', description: '~4–7 min · 7 sections' },
]

const sourceOptions = computed<PillOption[]>(() => {
  const kb: PillOption = { value: 'kb', label: 'Knowledge bases' }
  return props.webAvailable
    ? [{ value: 'web', label: 'Web' }, kb, { value: 'both', label: 'Web + KBs' }]
    : [kb]
})

// Without web search the only valid source is the knowledge bases (not saved:
// the user's choice comes back once an engine is available).
watch(() => props.webAvailable, (ok) => deep.setWebAvailable(ok), { immediate: true })

const preset = computed({ get: () => deep.preset as string, set: (v: string) => (deep.preset = v as Preset) })
const sources = computed({ get: () => deep.sourcesMode as string, set: (v: string) => (deep.sourcesMode = v as SourcesMode) })
const usesKB = computed(() => deep.sourcesMode !== 'web')
</script>

<template>
  <PillDropdown v-model="preset" :options="presetOptions" heading="Depth" />
  <PillDropdown v-model="sources" :options="sourceOptions" heading="Sources" prefix="Sources" />
  <KBSelector v-if="usesKB" v-model="deep.kbIds" :knowledge-bases="docStore.knowledgeBases" compact />
</template>
