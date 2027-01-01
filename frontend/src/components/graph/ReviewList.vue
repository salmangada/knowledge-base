<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import * as graphApi from '../../api/graph'
import BaseButton from '../ui/BaseButton.vue'
import BaseSpinner from '../ui/BaseSpinner.vue'
import { useGraphStore } from '../../stores/graph'
import { errorMessage, useToastStore } from '../../stores/toast'
import type { GraphReview } from '../../types/graph'
import { relativeTime } from '../relativeTime'
import { sentence } from './words'

const props = defineProps<{ sectionId: string }>()
const store = useGraphStore()
const toast = useToastStore()

const reviews = ref<GraphReview[]>([])
const loading = ref(true)
const error = ref('')
const busy = ref('')
const open = computed(() => reviews.value.filter((r) => r.status === 'open'))
const decided = computed(() => reviews.value.filter((r) => r.status !== 'open'))

async function load() {
  try {
    const { data } = await graphApi.listReviews(props.sectionId)
    reviews.value = data.reviews
    error.value = ''
  } catch (err) {
    error.value = errorMessage(err, 'Could not load the questions')
  } finally {
    loading.value = false
  }
}

async function run(id: string, call: () => Promise<unknown>, done: string) {
  if (busy.value) return
  busy.value = id
  try {
    await call()
    toast.success(done)
  } catch (err) {
    toast.error('Could not save', errorMessage(err))
  } finally {
    busy.value = ''
    await load()
    store.refresh()
  }
}

const answer = (r: GraphReview, a: 'same' | 'different') =>
  run(r.id, () => graphApi.answerReview(r.id, a), a === 'same' ? 'Joined into one page' : 'Kept as two pages')
const undo = (r: GraphReview) => run(r.id, () => graphApi.undoReview(r.id), r.status === 'merged' ? 'Separated again' : 'Asked again above')

// A file that was just read can raise a question.
watch(() => store.section?.reviews, load, { immediate: true })
</script>

<template>
  <div class="space-y-8">
    <div v-if="loading" class="flex justify-center py-12"><BaseSpinner /></div>
    <p v-else-if="error" class="rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">{{ error }}</p>
    <template v-else>
      <section>
        <h2 class="text-sm font-semibold text-gray-900">Same or different?</h2>
        <p class="mt-0.5 text-xs text-gray-500">Nothing is joined until you answer.</p>
        <p v-if="!open.length" class="mt-4 rounded-xl border border-border bg-white px-4 py-8 text-center text-sm text-gray-500">Nothing to review.</p>
        <article v-for="r in open" :key="r.id" class="mt-3 rounded-xl border border-border bg-white p-4">
          <p class="text-xs text-amber-700">{{ r.reasons.join(' · ') }}</p>
          <div class="mt-3 grid gap-3 sm:grid-cols-2">
            <div v-for="(side, i) in [r.a, r.b]" :key="i" class="rounded-lg bg-surface-secondary p-3">
              <router-link :to="`/graph/things/${side.entity_id}`" class="text-sm font-medium text-gray-900 hover:text-primary-700 hover:underline">{{ side.name }}</router-link>
              <span class="ml-1.5 text-xs text-gray-400">{{ side.label }}</span>
              <dl v-if="Object.keys(side.details).length" class="mt-1.5 space-y-0.5 text-xs text-gray-600">
                <div v-for="(values, key) in side.details" :key="key"><dt class="inline text-gray-400">{{ sentence(String(key)) }}:</dt> <dd class="inline">{{ values.join(', ') }}</dd></div>
              </dl>
              <ul v-if="side.facts.length" class="mt-1.5 list-disc space-y-0.5 pl-4 text-xs text-gray-600">
                <li v-for="f in side.facts" :key="f">{{ f }}</li>
              </ul>
              <p class="mt-2 truncate text-[11px] text-gray-400" :title="side.files.join(', ')">{{ side.files.slice(0, 3).join(', ') }}<template v-if="side.files.length > 3"> and {{ side.files.length - 3 }} more</template></p>
            </div>
          </div>
          <div class="mt-3 flex justify-end gap-2">
            <BaseButton size="sm" variant="secondary" :disabled="busy === r.id" @click="answer(r, 'different')">Different</BaseButton>
            <BaseButton size="sm" :disabled="busy === r.id" @click="answer(r, 'same')">Same</BaseButton>
          </div>
        </article>
      </section>

      <section v-if="decided.length">
        <h2 class="text-sm font-semibold text-gray-900">Decided in the last 30 days</h2>
        <ul class="mt-3 divide-y divide-border rounded-xl border border-border bg-white">
          <li v-for="r in decided" :key="r.id" class="flex items-center gap-3 px-4 py-2.5 text-sm">
            <span class="min-w-0 flex-1">
              <router-link :to="`/graph/things/${r.a.entity_id}`" class="font-medium text-gray-900 hover:text-primary-700 hover:underline">{{ r.a.name }}</router-link>
              <span class="text-gray-400"> and </span><span class="font-medium text-gray-900">{{ r.b.name }}</span>
              <span class="ml-1 text-gray-500">{{ r.status === 'merged' ? 'joined' : 'kept apart' }}</span>
              <span class="block truncate text-xs text-gray-400">{{ r.b.files.join(', ') }} · {{ r.decided_by === 'user' ? 'by you' : 'by the model' }} · {{ relativeTime(r.updated_at) }}</span>
            </span>
            <BaseButton size="sm" variant="secondary" :disabled="busy === r.id" @click="undo(r)">Undo</BaseButton>
          </li>
        </ul>
      </section>
    </template>
  </div>
</template>
