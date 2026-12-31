<script setup lang="ts">
import { reactive, ref } from 'vue'
import { clearRating } from '../../api/chat'
import { addGolden, deleteGolden, type AnswerFeedback, type GoldenQuestion } from '../../api/eval'
import { errorMessage, useToastStore } from '../../stores/toast'
import { splitFollowups } from '../chat/markdown'
import { relativeTime } from '../relativeTime'
import BaseButton from '../ui/BaseButton.vue'
import BaseTextarea from '../ui/BaseTextarea.vue'
import { evidenceLines, goldenDataset } from './golden'

/** Answers rated down, and the golden set the user builds from them. */
const props = defineProps<{ kbNames: Map<string, string> }>()
const feedback = defineModel<AnswerFeedback[]>('feedback', { required: true })
const golden = defineModel<GoldenQuestion[]>('golden', { required: true })
const emit = defineEmits<{ run: [] }>()

const toast = useToastStore()
const busyId = ref<string | null>(null)

// What the user typed for each answer, before it is added.
const drafts = reactive<Record<string, { query: string; evidence: string }>>({})
function draft(f: AnswerFeedback) {
  return (drafts[f.message_id] ??= { query: f.question, evidence: '' })
}
const ready = (f: AnswerFeedback) => !!draft(f).query.trim() && evidenceLines(draft(f).evidence).length > 0

async function run(id: string, failed: string, action: () => Promise<void>) {
  busyId.value = id
  try {
    await action()
  } catch (err) {
    toast.error(failed, errorMessage(err))
  } finally {
    busyId.value = null
  }
}

const add = (f: AnswerFeedback) =>
  run(f.message_id, 'Could not add the question', async () => {
    const { data } = await addGolden(f.message_id, draft(f).query, evidenceLines(draft(f).evidence))
    golden.value = [data, ...golden.value]
    feedback.value = feedback.value.filter((x) => x.message_id !== f.message_id)
  })

const dismiss = (f: AnswerFeedback) =>
  run(f.message_id, 'Could not dismiss the answer', async () => {
    await clearRating(f.message_id)
    feedback.value = feedback.value.filter((x) => x.message_id !== f.message_id)
  })

const remove = (q: GoldenQuestion) =>
  run(q.id, 'Could not remove the question', async () => {
    await deleteGolden(q.id)
    golden.value = golden.value.filter((x) => x.id !== q.id)
  })

function kbLabel(ids: string[]): string {
  const names = ids.map((id) => props.kbNames.get(id)).filter(Boolean)
  return names.length ? names.join(', ') : 'Any knowledge base'
}

function download() {
  const blob = new Blob([JSON.stringify(goldenDataset(golden.value), null, 2)], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = 'golden.json'
  a.click()
  URL.revokeObjectURL(url)
}
</script>

<template>
  <div class="mx-auto max-w-3xl px-4 sm:px-8 py-8 space-y-8 animate-msg-in">
    <section>
      <h1 class="text-2xl font-semibold tracking-tight text-gray-900">Answers to review</h1>
      <p class="mt-1 text-sm text-gray-500">
        Questions you rated thumbs down in chat. Add the text a right passage contains, and the question joins your golden set.
      </p>

      <div v-if="feedback.length === 0" class="mt-5 rounded-2xl border border-dashed border-border px-6 py-10 text-center">
        <p class="text-sm text-gray-500">Nothing to review</p>
        <p class="mt-1 text-xs text-gray-400">Use thumbs down under a chat answer, and it shows up here.</p>
      </div>

      <TransitionGroup v-else tag="ul" name="list-stagger" class="mt-5 space-y-4">
        <li v-for="f in feedback" :key="f.message_id" class="rounded-2xl border border-border bg-white p-5 shadow-card space-y-4">
          <div class="flex items-start gap-3">
            <p v-if="f.reason" class="min-w-0 flex-1 text-sm text-red-700">{{ f.reason }}</p>
            <p v-else class="min-w-0 flex-1 text-sm text-gray-400">No reason given</p>
            <span class="shrink-0 text-[11px] text-gray-400">{{ relativeTime(f.updated_at) }}</span>
          </div>
          <BaseTextarea v-model="draft(f).query" label="Question" :rows="2" />
          <details class="text-sm">
            <summary class="cursor-pointer select-none text-xs font-medium text-gray-500 hover:text-gray-800">The answer you got</summary>
            <p class="mt-2 max-h-60 overflow-y-auto whitespace-pre-wrap rounded-lg bg-surface-secondary p-3 text-gray-700 scrollbar-thin">{{ splitFollowups(f.answer).body || 'No answer was written.' }}</p>
          </details>
          <BaseTextarea
            v-model="draft(f).evidence"
            label="Text the right passage contains"
            placeholder="seven days"
            hint="Copy a short phrase from the document. With several, one per line, any of them counts."
            :rows="2"
          />
          <div class="flex items-center gap-2">
            <span class="mr-auto min-w-0 truncate text-xs text-gray-400">{{ kbLabel(f.knowledge_base_ids) }}</span>
            <BaseButton variant="ghost" size="sm" :disabled="busyId === f.message_id" @click="dismiss(f)">Dismiss</BaseButton>
            <BaseButton size="sm" :loading="busyId === f.message_id" :disabled="!ready(f)" @click="add(f)">Add to golden set</BaseButton>
          </div>
        </li>
      </TransitionGroup>
    </section>

    <section v-if="golden.length">
      <div class="flex items-center gap-2">
        <h2 class="mr-auto text-sm font-semibold text-gray-900">Your golden set <span class="font-normal text-gray-400">{{ golden.length }}</span></h2>
        <BaseButton variant="secondary" size="sm" @click="download">Download</BaseButton>
        <BaseButton size="sm" @click="emit('run')">Evaluate</BaseButton>
      </div>
      <ul class="mt-3 divide-y divide-border rounded-2xl border border-border bg-white shadow-card">
        <li v-for="q in golden" :key="q.id" class="flex items-start gap-3 px-5 py-3">
          <div class="min-w-0 flex-1">
            <p class="text-sm text-gray-900">{{ q.query }}</p>
            <p class="mt-0.5 text-xs text-gray-500">{{ q.evidence.join(' · ') }}</p>
            <p class="mt-0.5 text-[11px] text-gray-400">{{ kbLabel(q.knowledge_base_ids) }}</p>
          </div>
          <BaseButton variant="ghost" size="sm" :disabled="busyId === q.id" @click="remove(q)">Remove</BaseButton>
        </li>
      </ul>
    </section>
  </div>
</template>
