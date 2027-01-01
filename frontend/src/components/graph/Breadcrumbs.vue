<script setup lang="ts">
defineProps<{ links: { label: string; to: string }[]; here: string }>()
</script>

<template>
  <nav class="flex min-w-0 items-center gap-1.5 text-xs text-gray-400" aria-label="Breadcrumb">
    <template v-for="l in links" :key="l.to">
      <router-link :to="l.to" class="max-w-[14rem] shrink-0 truncate font-medium text-gray-500 hover:text-primary-700">{{ l.label }}</router-link>
      <span aria-hidden="true">/</span>
    </template>
    <span class="truncate text-gray-700" aria-current="page">{{ here }}</span>
  </nav>
</template>
