<script setup lang="ts">
import { computed } from 'vue'
import type { AnswerMetrics, ContextMetrics } from '../../api/eval'
import { percent } from './evalReport'

const props = defineProps<{ context?: ContextMetrics; answers?: AnswerMetrics }>()

const cards = computed(() => {
  const list: { label: string; value: string; help: string; bad?: boolean }[] = []
  const c = props.context
  if (c && c.evaluated > 0) {
    list.push({
      label: 'Facts reach the chat',
      value: `${c.hits}/${c.evaluated}`,
      help: 'Questions with every fact they need in the text the chat model reads. The chat reads more than the top 5 passages. Measured before any second search.',
    })
  }
  const a = props.answers
  if (a && a.graded > 0) {
    list.push(
      { label: 'Correct', value: `${a.correct}/${a.graded}`, help: 'Answers that match the reference answer. For a question the documents do not answer, saying so is correct.' },
      { label: 'Not found', value: `${a.missing}/${a.graded}`, help: 'The chat said it could not find the answer, or part of it.' },
      { label: 'Wrong', value: `${a.incorrect}/${a.graded}`, help: 'Answers that contradict the reference answer or state something else.', bad: a.incorrect > 0 },
      { label: 'Answer score', value: a.score.toFixed(2), help: 'CRAG score: (correct − wrong) ÷ all graded answers. 1 is perfect, −1 is always wrong; not finding the answer counts 0.' },
      { label: 'Faithfulness', value: percent(a.faithfulness), help: 'Share of the claims in an answer that its sources support (RAGAS).' },
      { label: 'Context recall', value: percent(a.context_recall), help: 'Share of the reference facts that the sources state (RAGAS).' },
    )
  }
  return list
})

const notes = computed(() => {
  const a = props.answers
  if (!a || a.graded === 0) return []
  const list: string[] = []
  if (a.second_searches) list.push(`${a.second_searches} answer${a.second_searches === 1 ? '' : 's'} needed a second search.`)
  if (a.search_failures) list.push(`${a.search_failures} answer${a.search_failures === 1 ? '' : 's'} fell short because search did not find a fact.`)
  if (a.answer_failures) list.push(`${a.answer_failures} fell short although the sources had what was needed.`)
  if (a.unanswerable) list.push(`${a.unanswerable_correct ?? 0} of ${a.unanswerable} questions the documents do not answer were handled correctly.`)
  return list
})
</script>

<template>
  <section v-if="cards.length || answers?.failed">
    <h2 class="mb-3 text-sm font-semibold text-gray-900">Chat</h2>
    <div v-if="answers?.failed" class="mb-3 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
      {{ answers.failed }} answer{{ answers.failed === 1 ? ' was' : 's were' }} not graded and left out of the scores.
      <template v-if="answers.error">Reason: {{ answers.error }}</template>
    </div>
    <div v-if="cards.length" class="grid grid-cols-2 gap-3 md:grid-cols-4">
      <div v-for="card in cards" :key="card.label" :title="card.help" class="rounded-xl border border-border bg-white p-4">
        <p class="text-xs font-medium text-gray-500">{{ card.label }}</p>
        <p :class="['mt-1 text-2xl font-semibold tabular-nums', card.bad ? 'text-red-700' : 'text-gray-900']">{{ card.value }}</p>
      </div>
    </div>
    <p v-if="notes.length" class="mt-2 text-xs text-gray-500">{{ notes.join(' ') }}</p>
  </section>
</template>
