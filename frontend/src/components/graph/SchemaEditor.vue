<script setup lang="ts">
import { computed, ref } from 'vue'
import ConnectionModal from './ConnectionModal.vue'
import KindIcon from './KindIcon.vue'
import TypeModal from './TypeModal.vue'
import type { GraphSchema } from '../../types/graph'
import { errorMessage, useToastStore } from '../../stores/toast'
import { addSuggested, suggestedTypes } from './schemaEdit'
import { KIND_DOTS, sentence } from './words'

const props = defineProps<{ schema: GraphSchema; template?: GraphSchema; save: (schema: GraphSchema) => Promise<unknown> }>()
const toast = useToastStore()

// What is being edited; '' adds a new one.
const typeId = ref<string | null>(null)
const connectionId = ref<string | null>(null)

// What the files are about comes first.
const types = computed(() => Object.entries(props.schema.entity_types)
  .sort(([a], [b]) => Number(b === props.schema.document_subject) - Number(a === props.schema.document_subject)))

const adding = ref('')
async function add(id: string) {
  if (!props.template || adding.value) return
  adding.value = id
  try {
    await props.save(addSuggested(props.schema, props.template, id))
  } catch (err) {
    toast.error('Could not add it', errorMessage(err))
  } finally {
    adding.value = ''
  }
}
</script>

<template>
  <section class="rounded-2xl border border-border bg-white p-5 shadow-card">
    <div class="flex items-center justify-between gap-3">
      <h2 class="text-base font-semibold text-gray-900">What to find in your files</h2>
      <button type="button" class="text-sm font-medium text-primary-700 hover:underline" @click="typeId = ''">+ Add</button>
    </div>
    <ul class="mt-4 grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
      <li v-for="[id, t] in types" :key="id">
        <button
          type="button"
          class="flex h-full w-full items-center gap-3 rounded-xl border border-border p-3 text-left transition-all hover:border-primary-300 hover:shadow-card-hover"
          :aria-label="`Edit ${t.label}`"
          @click="typeId = id"
        >
          <KindIcon :kind="t.kind" />
          <span class="min-w-0 flex-1">
            <span class="flex items-center gap-1.5 text-sm font-medium text-gray-900">
              <span class="truncate">{{ t.plural || t.label }}</span>
              <span v-if="schema.document_subject === id" class="shrink-0 rounded-full bg-primary-50 px-1.5 py-0.5 text-[10px] font-medium text-primary-700">1 per file</span>
            </span>
            <span v-if="t.attrs?.length" class="block truncate text-xs text-gray-500">{{ t.attrs.map(sentence).join(', ') }}</span>
          </span>
        </button>
      </li>
      <li v-for="id in suggestedTypes(schema, template)" :key="id">
        <button
          type="button"
          :disabled="!!adding"
          class="flex h-full w-full items-center gap-3 rounded-xl border border-dashed border-gray-300 p-3 text-left text-sm text-gray-500 transition-colors hover:border-primary-400 hover:text-primary-700"
          @click="add(id)"
        >
          <KindIcon :kind="template!.entity_types[id].kind" />
          <span class="min-w-0 flex-1 truncate">{{ template!.entity_types[id].plural || template!.entity_types[id].label }}</span>
          <span class="font-medium text-primary-700">+ Add</span>
        </button>
      </li>
    </ul>
  </section>

  <section class="rounded-2xl border border-border bg-white p-5 shadow-card">
    <div class="flex items-center justify-between gap-3">
      <h2 class="text-base font-semibold text-gray-900">How they connect</h2>
      <button v-if="Object.keys(schema.entity_types).length" type="button" class="text-sm font-medium text-primary-700 hover:underline" @click="connectionId = ''">+ Add</button>
    </div>
    <p v-if="!Object.keys(schema.relation_types).length" class="mt-3 text-sm text-gray-500">No connections yet.</p>
    <ul v-else class="mt-4 grid grid-cols-1 gap-3 lg:grid-cols-2">
      <li v-for="(r, id) in schema.relation_types" :key="id">
        <button
          type="button"
          class="flex h-full w-full flex-wrap items-center gap-2 rounded-xl border border-border px-3 py-2.5 text-left text-sm transition-all hover:border-primary-300 hover:shadow-card-hover"
          :aria-label="`Edit ${r.label}`"
          @click="connectionId = String(id)"
        >
          <template v-for="(side, i) in [r.from, r.to]" :key="i">
            <span v-if="i === 1" class="text-gray-500">{{ r.label }} <span aria-hidden="true">→</span></span>
            <span v-for="type in side" :key="type" class="inline-flex items-center gap-1.5 rounded-full bg-surface-tertiary px-2.5 py-1 text-xs font-medium text-gray-800">
              <span :class="['h-1.5 w-1.5 rounded-full', KIND_DOTS[schema.entity_types[type]?.kind ?? 'other']]" />{{ schema.entity_types[type]?.label ?? type }}
            </span>
          </template>
        </button>
      </li>
    </ul>
  </section>

  <TypeModal :id="typeId" :schema="schema" :save="save" @close="typeId = null" />
  <ConnectionModal :id="connectionId" :schema="schema" :save="save" @close="connectionId = null" />
</template>
