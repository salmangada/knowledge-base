<script setup lang="ts">
import type { ConnectionItem, Evidence } from '../../types/graph'
import type { Row } from './profile'
import { place } from './words'

defineProps<{ row: Row; busy: string }>()
const emit = defineEmits<{ open: [source: Evidence]; correct: [item: ConnectionItem, action: 'hide' | 'confirm' | 'clear'] }>()
</script>

<template>
  <div class="rounded-xl bg-surface-secondary p-3">
    <button
      v-for="s in row.sources"
      :key="s.fact_id"
      type="button"
      class="mb-2 block w-full text-left text-xs leading-relaxed text-gray-600 hover:text-gray-900"
      title="Open the file at this sentence"
      @click="emit('open', s)"
    >
      <span class="line-clamp-3 border-l-2 border-primary-300 pl-2.5">“{{ s.quote }}”</span>
      <span class="pl-3 text-[11px] text-primary-700">{{ place(s) }}</span>
    </button>
    <p class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs">
      <router-link :to="`/graph/things/${row.entry.item.entity.id}`" class="font-medium text-primary-700 hover:underline">Who else is connected to {{ row.entry.item.entity.name }}</router-link>
      <span class="ml-auto flex gap-3 text-gray-500">
        <template v-if="row.entry.item.hidden || row.entry.item.confirmed">
          {{ row.entry.item.hidden ? 'Marked as wrong' : 'Confirmed by you' }}
          <button type="button" :disabled="busy === row.entry.item.entity.id" class="hover:text-gray-900 hover:underline" @click="emit('correct', row.entry.item, 'clear')">Undo</button>
        </template>
        <template v-else>
          <button type="button" :disabled="busy === row.entry.item.entity.id" class="hover:text-primary-700 hover:underline" @click="emit('correct', row.entry.item, 'confirm')">Right</button>
          <button type="button" :disabled="busy === row.entry.item.entity.id" class="hover:text-red-600 hover:underline" @click="emit('correct', row.entry.item, 'hide')">Wrong</button>
        </template>
      </span>
    </p>
  </div>
</template>
