<script setup lang="ts">
import type { AnswerGrade } from '../../api/eval'
import MarkdownContent from '../chat/MarkdownContent.vue'
import { percent } from './evalReport'

defineProps<{ grade: AnswerGrade }>()
</script>

<template>
  <div class="space-y-2 rounded-lg border border-border bg-white px-3 py-2.5 text-xs text-gray-600">
    <p class="font-medium text-gray-900">
      Chat's answer
      <span v-if="grade.faithfulness !== undefined" class="ml-2 font-normal text-gray-500">{{ percent(grade.faithfulness) }} backed by its sources</span>
    </p>
    <MarkdownContent v-if="grade.answer" :content="grade.answer" no-images />
    <p v-if="grade.second_search"><span class="font-medium text-gray-700">Second search:</span> {{ grade.second_search }}</p>
    <p v-if="grade.reason"><span class="font-medium text-gray-700">Grade:</span> {{ grade.reason }}</p>
    <p v-if="grade.failed_at === 'search'"><span class="font-medium text-gray-700">Why:</span> search did not find everything it needed.</p>
    <p v-else-if="grade.failed_at === 'answer'"><span class="font-medium text-gray-700">Why:</span> the sources had what was needed, but the answer did not use it correctly.</p>
    <div v-if="grade.not_retrieved?.length">
      <p class="font-medium text-gray-700">Not in the sources</p>
      <ul class="list-disc pl-4"><li v-for="f in grade.not_retrieved" :key="f">{{ f }}</li></ul>
    </div>
    <div v-if="grade.unsupported?.length">
      <p class="font-medium text-gray-700">Claims its sources do not support</p>
      <ul class="list-disc pl-4"><li v-for="c in grade.unsupported" :key="c">{{ c }}</li></ul>
    </div>
    <p v-if="grade.error" class="text-amber-700">Not graded: {{ grade.error }}</p>
  </div>
</template>
