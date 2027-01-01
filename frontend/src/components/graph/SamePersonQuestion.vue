<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import * as graphApi from '../../api/graph'
import BaseButton from '../ui/BaseButton.vue'
import { errorMessage, useToastStore } from '../../stores/toast'
import type { GraphReview } from '../../types/graph'

/** Asks on a profile whether someone of the same name is this person. */
const props = defineProps<{ id: string; sectionId: string }>()
const emit = defineEmits<{ changed: [] }>()
const router = useRouter()
const toast = useToastStore()

const reviews = ref<GraphReview[]>([])
const question = computed(() => reviews.value[0])
const other = computed(() => (question.value?.a.entity_id === props.id ? question.value.b : question.value?.a))
const busy = ref('')

async function load() {
  try {
    const { data } = await graphApi.listReviews(props.sectionId)
    reviews.value = data.reviews.filter((r) => r.status === 'open' && [r.a.entity_id, r.b.entity_id].includes(props.id))
  } catch {
    reviews.value = [] // it is also asked on the section's To review tab
  }
}
onMounted(load)

async function answer(a: 'same' | 'different') {
  const q = question.value
  if (!q || busy.value) return
  busy.value = a
  try {
    await graphApi.answerReview(q.id, a)
    if (a === 'same') {
      toast.success('Added as a version')
      if (q.a.entity_id !== props.id) return void router.replace(`/graph/things/${q.a.entity_id}`) // the page that is kept
      emit('changed')
    }
    await load()
  } catch (err) {
    toast.error('Could not save', errorMessage(err))
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <div v-if="question && other" class="flex flex-wrap items-center gap-3 rounded-2xl border border-amber-200 bg-amber-50 px-5 py-3 text-sm text-amber-900">
    <p class="min-w-0 flex-1">
      Is this the same person?
      <router-link :to="`/graph/things/${other.entity_id}`" class="font-medium underline">{{ other.name }}</router-link>
      <span class="text-amber-800/80"> · {{ [...(other.details.email ?? []), ...other.files].join(' · ') }}</span>
    </p>
    <BaseButton size="sm" variant="secondary" :loading="busy === 'different'" @click="answer('different')">No</BaseButton>
    <BaseButton size="sm" :loading="busy === 'same'" @click="answer('same')">Yes, add as a version</BaseButton>
  </div>
</template>
