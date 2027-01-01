<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ page: number; total: number; pageSize: number }>()
const emit = defineEmits<{ go: [page: number] }>()
const pages = computed(() => Math.max(1, Math.ceil(props.total / props.pageSize)))
</script>

<template>
  <nav v-if="pages > 1" class="flex items-center justify-center gap-3 pt-3 text-xs text-gray-500" aria-label="Pages">
    <button
      type="button"
      :disabled="page <= 1"
      class="rounded-lg border border-border bg-white px-2.5 py-1 font-medium text-gray-700 hover:bg-surface-secondary disabled:opacity-40"
      @click="emit('go', page - 1)"
    >Previous</button>
    <span class="tabular-nums">Page {{ page }} of {{ pages }}</span>
    <button
      type="button"
      :disabled="page >= pages"
      class="rounded-lg border border-border bg-white px-2.5 py-1 font-medium text-gray-700 hover:bg-surface-secondary disabled:opacity-40"
      @click="emit('go', page + 1)"
    >Next</button>
  </nav>
</template>
