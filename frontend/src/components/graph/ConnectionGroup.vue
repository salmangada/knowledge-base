<script setup lang="ts">
import { computed, ref } from 'vue'
import BaseBadge from '../ui/BaseBadge.vue'
import type { ConnectionGroup, ConnectionItem, Evidence } from '../../types/graph'
import { CONFIDENCE, facts, place, sentence } from './words'

const props = defineProps<{ group: ConnectionGroup; busy: string }>()
const emit = defineEmits<{ open: [source: Evidence]; correct: [item: ConnectionItem, action: 'hide' | 'confirm' | 'clear'] }>()

const FIRST = 8
const all = ref(false)
const expanded = ref<string[]>([]) // connections showing every source
const shown = computed(() => (all.value ? props.group.items : props.group.items.slice(0, FIRST)))
const sources = (item: ConnectionItem) => (expanded.value.includes(item.entity.id) ? item.sources : item.sources.slice(0, 1))
</script>

<template>
  <section>
    <h2 class="flex items-baseline gap-2 text-sm font-semibold text-gray-900">
      {{ sentence(group.label) }} <span class="text-xs font-normal tabular-nums text-gray-400">{{ group.total }}</span>
    </h2>
    <ul class="mt-2 divide-y divide-border rounded-xl border border-border bg-white">
      <li v-for="item in shown" :key="item.entity.id" class="px-4 py-3">
        <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
          <router-link
            :to="`/graph/things/${item.entity.id}`"
            :class="['text-sm font-medium hover:underline', item.hidden ? 'text-gray-400 line-through' : 'text-gray-900 hover:text-primary-700']"
          >{{ item.entity.name }}</router-link>
          <span v-if="facts(item.sources)" class="text-xs text-gray-500">{{ facts(item.sources) }}</span>
          <BaseBadge v-if="item.hidden" tone="neutral">Marked as wrong</BaseBadge>
          <BaseBadge v-else-if="item.confirmed" tone="success">Confirmed by you</BaseBadge>
          <span v-else :title="CONFIDENCE[item.confidence]?.hint">
            <BaseBadge :tone="CONFIDENCE[item.confidence]?.tone">{{ CONFIDENCE[item.confidence]?.label }}</BaseBadge>
          </span>
          <span class="ml-auto flex gap-2.5 text-xs">
            <template v-if="item.hidden || item.confirmed">
              <button type="button" :disabled="busy === item.entity.id" class="text-gray-500 hover:text-gray-900 hover:underline disabled:opacity-50" @click="emit('correct', item, 'clear')">Undo</button>
            </template>
            <template v-else>
              <button type="button" :disabled="busy === item.entity.id" class="text-gray-500 hover:text-primary-700 hover:underline disabled:opacity-50" @click="emit('correct', item, 'confirm')">Right</button>
              <button type="button" :disabled="busy === item.entity.id" class="text-gray-500 hover:text-red-600 hover:underline disabled:opacity-50" @click="emit('correct', item, 'hide')">Wrong</button>
            </template>
          </span>
        </div>
        <template v-if="!item.hidden">
          <button
            v-for="s in sources(item)"
            :key="s.fact_id"
            type="button"
            class="mt-1.5 block w-full rounded-md text-left text-xs leading-relaxed text-gray-600 hover:text-gray-900"
            title="Open the file at this sentence"
            @click="emit('open', s)"
          >
            <span class="line-clamp-2 border-l-2 border-primary-100 pl-2.5">“{{ s.quote }}”</span>
            <span class="pl-3 text-[11px] text-primary-700">{{ place(s) }}</span>
          </button>
          <button
            v-if="item.sources.length > 1 && !expanded.includes(item.entity.id)"
            type="button"
            class="mt-1 pl-3 text-[11px] font-medium text-gray-500 hover:text-gray-900 hover:underline"
            @click="expanded.push(item.entity.id)"
          >{{ item.sources.length - 1 }} more {{ item.sources.length === 2 ? 'sentence' : 'sentences' }}</button>
        </template>
      </li>
    </ul>
    <p v-if="group.items.length > FIRST || group.total > group.items.length" class="mt-2 text-xs text-gray-400">
      <button v-if="group.items.length > FIRST" type="button" class="font-medium text-primary-700 hover:underline" @click="all = !all">{{ all ? 'Show fewer' : `Show ${group.items.length}` }}</button>
      <span v-if="group.total > group.items.length" class="ml-2">{{ group.items.length }} of {{ group.total.toLocaleString() }} are listed here</span>
    </p>
  </section>
</template>
