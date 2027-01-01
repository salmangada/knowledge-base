<script setup lang="ts">
import type { GraphDatabase } from '../../types/graph'
import { count } from './words'

defineProps<{ database: GraphDatabase | null }>()
</script>

<template>
  <div
    v-if="database && !(database.enabled && database.connected)"
    class="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-xs leading-relaxed text-amber-900"
  >
    <p class="font-semibold">The graph database (Neo4j) is {{ database.enabled ? 'not reachable' : 'turned off' }}.</p>
    <p class="mt-0.5">
      You can add files and use these pages without it.
      <template v-if="database.enabled">
        Start it with <code class="font-mono">make dev-infra</code>, or Docker's <code class="font-mono">neo4j</code> profile.
        <template v-if="database.waiting">{{ count(database.waiting, 'file') }} will be added to it then.</template>
      </template>
      <template v-else>
        To turn it on, set <code class="font-mono">NEO4J_ENABLE=true</code>, start it with
        <code class="font-mono">make dev-infra</code> or Docker's <code class="font-mono">neo4j</code> profile, and restart the app.
        Files you add now are copied to it then.
      </template>
    </p>
  </div>
</template>
