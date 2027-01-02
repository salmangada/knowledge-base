<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { GraphSchema, NamedThing, SearchCondition, SearchForm } from '../../types/graph'
import { choose, formTitle, withName, withoutCondition } from './search'

const props = defineProps<{ form: SearchForm; schema?: GraphSchema; busy: boolean }>()
const emit = defineEmits<{ change: [form: SearchForm] }>()

const adding = ref(false)
const name = ref('')
const input = ref<HTMLInputElement>()
const types = computed(() => Object.entries(props.schema?.entity_types ?? {}).map(([id, t]) => ({ id, label: t.plural || t.label })))

const shareable = computed(() => {
  const all = Object.entries(props.schema?.relation_types ?? {}).map(([id, r]) => ({ id, label: r.label, dates: r.dates }))
  return all.filter((r) => r.dates || r.id === props.form.connection)
})

async function startAdding() {
  adding.value = true
  await nextTick()
  input.value?.focus()
}
function add() {
  const text = name.value.trim()
  adding.value = false
  name.value = ''
  if (text) emit('change', withName(props.form, text))
}
/** Both directions make sense, as in "owns". */
function turnable(c: SearchCondition) {
  const r = props.schema?.relation_types[c.connection]
  const type = props.form.type ?? ''
  return !!r && r.from.includes(type) && r.to.includes(type)
}
const turn = (index: number) =>
  emit('change', { ...props.form, conditions: props.form.conditions?.map((c, i) => (i === index ? { ...c, inverse: !c.inverse } : c)) })
const chip = (n: NamedThing) => [
  'inline-flex max-w-full items-center gap-1 rounded-full border py-1 pl-3 text-xs',
  n.ids.length ? 'border-primary-200 bg-primary-50 text-primary-800' : 'border-amber-200 bg-amber-50 text-amber-900',
]
const hint = (n: NamedThing) => (n.ids.length ? undefined : 'Not a known name here; looked for in the text of the files')
</script>

<template>
  <div :class="['flex flex-wrap items-center gap-1.5', busy && 'pointer-events-none opacity-60']" aria-label="Filters" role="group">
    <select
      v-if="form.action === 'find' && types.length"
      :value="form.type"
      aria-label="What to list"
      class="rounded-full border border-border bg-white py-1 pl-3 pr-1 text-xs font-medium text-gray-800 outline-none focus:border-primary-400"
      @change="emit('change', { ...form, type: ($event.target as HTMLSelectElement).value })"
    >
      <option v-for="t in types" :key="t.id" :value="t.id">{{ t.label }}</option>
    </select>
    <span v-else class="text-xs font-medium text-gray-700">{{ formTitle(form, schema) }}</span>
    <select
      v-if="form.action === 'together' && shareable.length"
      :value="form.connection"
      aria-label="What they have in common"
      class="rounded-full border border-border bg-white py-1 pl-3 pr-1 text-xs font-medium text-gray-800 outline-none focus:border-primary-400"
      @change="emit('change', { ...form, connection: ($event.target as HTMLSelectElement).value })"
    >
      <option v-for="c in shareable" :key="c.id" :value="c.id">{{ c.label }} the same</option>
    </select>
    <span v-if="form.action === 'together' && form.about?.length" class="text-xs text-gray-500">as</span>

    <span v-for="(c, i) in form.conditions" :key="`${i}-${c.name}`" :class="[chip(c), 'pr-1']" :title="hint(c)">
      <span class="truncate">{{ c.ids.length ? c.label : 'mentions' }} <b class="font-semibold">{{ c.known || c.name }}</b><template v-if="c.ongoing"> now</template></span>
      <select v-if="c.options?.length" aria-label="Another meaning" class="w-4 cursor-pointer bg-transparent outline-none" :value="''" @change="emit('change', choose(form, c, ($event.target as HTMLSelectElement).value))">
        <option value="" disabled>Or did you mean</option>
        <option v-for="o in c.options" :key="o.id" :value="o.id">{{ o.name }} ({{ o.label }})</option>
      </select>
      <button v-if="turnable(c)" type="button" class="px-0.5 opacity-60 hover:opacity-100" aria-label="Turn around" title="Turn around" @click="turn(i)">⇄</button>
      <button type="button" class="rounded-full px-1.5 opacity-60 hover:opacity-100" :aria-label="`Remove ${c.known || c.name}`" @click="emit('change', withoutCondition(form, i))">✕</button>
    </span>
    <template v-for="(n, i) in form.about" :key="`${i}-${n.name}`">
      <span v-if="i" class="text-xs text-gray-500">and</span>
      <span :class="[chip(n), 'pr-3']" :title="n.ids.length ? undefined : 'Not a known name here'">
        <b class="truncate font-semibold">{{ n.known || n.name }}</b>
        <select v-if="n.options?.length" aria-label="Another meaning" class="w-4 cursor-pointer bg-transparent outline-none" :value="''" @change="emit('change', choose(form, n, ($event.target as HTMLSelectElement).value))">
          <option value="" disabled>Or did you mean</option>
          <option v-for="o in n.options" :key="o.id" :value="o.id">{{ o.name }} ({{ o.label }})</option>
        </select>
      </span>
    </template>
    <label v-if="form.action === 'together'" class="ml-1 inline-flex items-center gap-1.5 text-xs text-gray-700">
      <input type="checkbox" :checked="form.same_time" class="h-3.5 w-3.5 accent-primary-600" @change="emit('change', { ...form, same_time: !form.same_time })" /> at the same time
    </label>

    <template v-if="form.action === 'find'">
      <form v-if="adding" @submit.prevent="add">
        <input ref="input" v-model="name" placeholder="e.g. Kafka" aria-label="Name to add" :maxlength="100" class="w-32 rounded-full border border-primary-300 px-3 py-1 text-xs outline-none" @blur="add" @keydown.esc="name = ''; adding = false" />
      </form>
      <button v-else type="button" class="rounded-full border border-dashed border-gray-300 px-3 py-1 text-xs text-gray-600 hover:border-primary-400 hover:text-primary-700" @click="startAdding">+ Add</button>
    </template>
  </div>
</template>
