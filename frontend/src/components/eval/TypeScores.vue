<script setup lang="ts">
import { computed } from 'vue'
import type { TypeScore } from '../../api/eval'
import { typeLabel } from './evalReport'

const props = defineProps<{ types: TypeScore[]; hasContext: boolean }>()

const hasAnswers = computed(() => props.types.some((t) => t.graded))
const share = (part: number | undefined, whole: number | undefined) => (whole ? `${part ?? 0}/${whole}` : '—')
</script>

<template>
  <section>
    <h2 class="mb-3 text-sm font-semibold text-gray-900">By question type</h2>
    <div class="overflow-x-auto rounded-2xl border border-border bg-white">
      <table class="w-full text-left text-sm">
        <thead class="border-b border-border text-xs text-gray-500">
          <tr>
            <th class="px-4 py-2.5 font-medium">Type</th>
            <th class="px-4 py-2.5 text-right font-medium">Questions</th>
            <th class="px-4 py-2.5 text-right font-medium" title="Every needed fact in the top 5 search results">Search top 5</th>
            <th v-if="hasContext" class="px-4 py-2.5 text-right font-medium" title="Every needed fact in the text the chat model reads, before any second search">Reach the chat</th>
            <template v-if="hasAnswers">
              <th class="px-4 py-2.5 text-right font-medium">Correct</th>
              <th class="px-4 py-2.5 text-right font-medium">Not found</th>
              <th class="px-4 py-2.5 text-right font-medium">Wrong</th>
            </template>
          </tr>
        </thead>
        <tbody class="tabular-nums text-gray-700">
          <tr v-for="t in types" :key="t.type" class="border-b border-border last:border-b-0">
            <td class="px-4 py-2.5 text-gray-900">{{ typeLabel(t.type) }}</td>
            <td class="px-4 py-2.5 text-right">{{ t.questions }}</td>
            <td class="px-4 py-2.5 text-right">{{ share(t.hit_at_5, t.scored) }}</td>
            <td v-if="hasContext" class="px-4 py-2.5 text-right">{{ share(t.context_hits, t.scored) }}</td>
            <template v-if="hasAnswers">
              <td class="px-4 py-2.5 text-right">{{ share(t.correct, t.graded) }}</td>
              <td class="px-4 py-2.5 text-right">{{ t.graded ? t.not_found ?? 0 : '—' }}</td>
              <td :class="['px-4 py-2.5 text-right', t.incorrect ? 'font-semibold text-red-700' : '']">{{ t.graded ? t.incorrect ?? 0 : '—' }}</td>
            </template>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
