<script setup lang="ts">
import { computed } from 'vue'
import type { SetupItem } from './setup'

const props = defineProps<{ title: string; items: SetupItem[] }>()
const missing = computed(() => props.items.some((i) => !i.done))
</script>

<template>
  <div v-if="missing" class="mx-auto max-w-md rounded-2xl border border-border bg-white p-5 text-left shadow-card animate-msg-in">
    <h2 class="text-base font-semibold text-gray-900">{{ props.title }}</h2>
    <ul class="mt-3 space-y-2">
      <li v-for="item in props.items" :key="item.need" class="flex items-center gap-2.5 text-sm">
        <span
          :class="[
            'flex w-5 h-5 shrink-0 items-center justify-center rounded-full',
            item.done ? 'bg-emerald-100 text-emerald-600' : 'border border-gray-300 text-transparent',
          ]"
        >
          <svg v-if="item.done" class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
          </svg>
        </span>
        <span v-if="item.done" class="text-gray-400 line-through">{{ item.label }}</span>
        <router-link v-else :to="item.to" class="font-medium text-primary-700 hover:underline">{{ item.label }}</router-link>
      </li>
    </ul>
  </div>
</template>
