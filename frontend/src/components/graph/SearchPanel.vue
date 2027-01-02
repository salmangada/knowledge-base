<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { listEntities, searchGraph } from '../../api/graph'
import BaseButton from '../ui/BaseButton.vue'
import BaseSpinner from '../ui/BaseSpinner.vue'
import DocumentDrawer from '../DocumentDrawer.vue'
import SearchFilters from './SearchFilters.vue'
import SearchPaths from './SearchPaths.vue'
import SearchResultCard from './SearchResultCard.vue'
import { useGraphStore } from '../../stores/graph'
import { errorMessage } from '../../stores/toast'
import type { GraphSection, SearchForm } from '../../types/graph'
import { usePageQuery } from './pageQuery'
import { exampleQuestions } from './search'
import { useSourceFile } from './sourceFile'
import { count, sectionCounts } from './words'

const props = defineProps<{ section: GraphSection }>()
const store = useGraphStore()
const { text, set } = usePageQuery()
const { opened, openSource } = useSourceFile()

const last = computed(() => store.searches[props.section.id])
const question = ref(text('ask'))
const everywhere = ref(last.value?.everywhere ?? false)
const loading = ref(false)
const error = ref('')
const examples = ref<string[]>([])
let request = 0

const answer = computed(() => (last.value && last.value.query === text('ask') ? last.value.answer : null))
const incomplete = computed(() => answer.value?.form.about?.filter((n) => !n.ids.length).map((n) => n.name) ?? [])

async function run(form?: SearchForm) {
  const query = text('ask')
  if (!query) return
  const mine = ++request
  loading.value = true
  error.value = ''
  try {
    const { data } = await searchGraph({ query, form, sections: everywhere.value ? undefined : [props.section.id] })
    if (mine !== request) return
    // An edit keeps what was said about the question itself.
    if (form && answer.value) Object.assign(data, { by_model: answer.value.by_model, no_model: answer.value.no_model, not_used: answer.value.not_used })
    store.searches[props.section.id] = { query, everywhere: everywhere.value, answer: data }
  } catch (err) {
    if (mine === request) error.value = errorMessage(err, 'Could not search')
  } finally {
    if (mine === request) loading.value = false
  }
}

function ask(q = question.value) {
  question.value = q.trim()
  if (!question.value) return
  if (question.value === text('ask')) run()
  else set({ ask: question.value }, 'push')
}
// Also Back and Forward: an answer that is still there is shown again.
watch(() => text('ask'), (q) => {
  question.value = q
  if (q && !answer.value) run()
}, { immediate: true })
// The question is understood already: no model is asked again.
watch(everywhere, () => run(answer.value?.form))

onMounted(async () => {
  const counts = sectionCounts(props.section)
  const subject = props.section.schema.document_subject
  const other = counts.filter((c) => c.type !== subject && c.kind !== 'person')[0]
  const top = (type?: string) => (type ? listEntities({ section: props.section.id, type }).then((r) => r.data.entities) : Promise.resolve([]))
  try {
    examples.value = exampleQuestions(props.section.schema, await top(subject), await top(other?.type))
  } catch {
    // only suggestions
  }
})
</script>

<template>
  <div class="space-y-4">
    <form class="flex gap-2" role="search" @submit.prevent="ask()">
      <input
        v-model="question"
        :maxlength="500"
        :placeholder="examples[0] ? `e.g. ${examples[0]}` : 'What are you looking for?'"
        aria-label="Question"
        class="min-w-0 flex-1 rounded-xl border border-border bg-white px-4 py-2.5 text-sm outline-none focus:border-primary-400 focus:ring-2 focus:ring-primary-500/10"
      />
      <BaseButton type="submit" :loading="loading">Search</BaseButton>
    </form>
    <label v-if="section.link_across" class="inline-flex items-center gap-2 text-xs text-gray-600">
      <input v-model="everywhere" type="checkbox" class="h-3.5 w-3.5 accent-primary-600" /> Search all my sections
    </label>

    <div v-if="!text('ask') && examples.length" class="flex flex-wrap gap-2">
      <button v-for="e in examples" :key="e" type="button" class="rounded-full border border-border bg-white px-3.5 py-1.5 text-xs text-gray-700 hover:border-primary-300 hover:text-primary-700" @click="ask(e)">{{ e }}</button>
    </div>

    <p v-if="error" class="rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">{{ error }}</p>
    <div v-if="loading && !answer" class="flex justify-center py-12"><BaseSpinner /></div>
    <template v-else-if="answer && !error">
      <SearchFilters :form="answer.form" :schema="section.schema" :busy="loading" @change="run" />
      <p v-if="answer.not_used.length" class="text-xs text-amber-800">Not a filter, only used for the order: {{ answer.not_used.join(', ') }}</p>
      <p v-if="!answer.by_model" class="text-xs text-gray-500">
        Only known names were looked up.
        <template v-if="answer.no_model"><router-link to="/settings" class="font-medium text-primary-700 hover:underline">Add a model key</router-link> to ask full questions.</template>
      </p>

      <p v-if="answer.waiting" class="text-xs text-amber-800">{{ count(answer.waiting, 'file is', 'files are') }} still being added. Search again in a moment.</p>

      <div :class="['space-y-3', loading && 'opacity-60']">
        <p v-if="answer.closest" class="text-xs text-gray-500">Nothing fits. Closest by what the files say:</p>
        <p v-else-if="answer.total" class="text-xs text-gray-500">{{ count(answer.total, answer.paths ? 'way' : 'result') }}</p>
        <SearchPaths v-if="answer.paths" :paths="answer.paths" @open="openSource" />
        <SearchResultCard v-for="r in answer.results" :key="r.entity.id + (r.with?.id ?? '')" :result="r" :action="answer.form.action" @open="openSource" />
        <p v-if="!answer.total" class="rounded-2xl border border-dashed border-border py-12 text-center text-sm text-gray-500">
          {{ incomplete.length ? `${incomplete.join(' and ')} is not in ${everywhere ? 'your sections' : 'this section'}.` : everywhere ? 'Nothing found.' : 'Nothing found in this section.' }}
          <button v-if="!everywhere && section.link_across" type="button" class="ml-1 font-medium text-primary-700 hover:underline" @click="everywhere = true">Search all my sections</button>
        </p>
      </div>
    </template>
    <DocumentDrawer :document="opened?.document ?? null" :cited="opened?.cited" in-section @close="opened = null" />
  </div>
</template>
