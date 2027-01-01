<script setup lang="ts">
import { computed } from 'vue'
import BaseButton from '../ui/BaseButton.vue'
import BaseInput from '../ui/BaseInput.vue'
import BaseModal from '../ui/BaseModal.vue'
import BaseToggle from '../ui/BaseToggle.vue'
import TypePicker from './TypePicker.vue'
import type { GraphSchema, RelationType } from '../../types/graph'
import { connectionId, detailIds } from './schemaEdit'
import { useSchemaForm } from './schemaForm'
import { sentence } from './words'

const props = defineProps<{ id: string | null; schema: GraphSchema; save: (schema: GraphSchema) => Promise<unknown> }>()
const emit = defineEmits<{ close: [] }>()

const { form, error, saving, removing, submit } = useSchemaForm(props, () => emit('close'), () => {
  const r: RelationType = props.schema.relation_types[props.id ?? ''] ?? { label: '', inverse: '', from: [], to: [], attrs: [], dates: false }
  return { relation: r, details: (r.attrs ?? []).map(sentence).join(', ') }
})

const names = (ids: string[]) => ids.map((id) => props.schema.entity_types[id]?.label ?? id).join(' or ')
const example = computed(() => {
  const { from, to, label } = form.value.relation
  return from.length && to.length && label.trim() ? `${names(from)} ${label.trim()} ${names(to)}` : ''
})

function save() {
  const { relation, details } = form.value
  if (!relation.label.trim()) error.value = 'Say how they connect, such as “worked at”'
  else if (!relation.from.length || !relation.to.length) error.value = 'Choose both sides'
  else submit((schema) => (schema.relation_types[props.id || connectionId(relation.label, schema)] = { ...relation, attrs: detailIds(details) }))
}
function remove() {
  if (!removing.value) removing.value = true
  else submit((schema) => delete schema.relation_types[props.id ?? ''])
}
</script>

<template>
  <BaseModal :open="id !== null" :title="id ? 'Edit connection' : 'New connection'" @close="emit('close')">
    <form class="space-y-5" @submit.prevent="save">
      <TypePicker v-model="form.relation.from" :schema="schema" label="Who or what" />
      <BaseInput v-model="form.relation.label" label="Connection" placeholder="e.g. worked at" :maxlength="60" />
      <TypePicker v-model="form.relation.to" :schema="schema" label="To whom or what" />
      <p v-if="example" class="rounded-xl bg-surface-secondary px-3 py-2.5 text-center text-sm font-medium text-gray-800">{{ example }}</p>
      <BaseToggle :model-value="!!form.relation.dates" label="Note when it started and ended" @update:model-value="form.relation.dates = $event" />
      <details class="rounded-xl border border-border">
        <summary class="cursor-pointer select-none px-3 py-2.5 text-sm font-medium text-gray-600 hover:text-gray-900">More options</summary>
        <div class="space-y-4 border-t border-border p-3">
          <BaseInput v-model="form.details" label="Details to note" placeholder="e.g. Title" />
          <BaseInput :model-value="form.relation.inverse ?? ''" label="Heading on the other side" placeholder="e.g. people who worked here" :maxlength="60" @update:model-value="form.relation.inverse = $event" />
        </div>
      </details>
      <p v-if="error" class="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{{ error }}</p>
      <button type="submit" class="hidden" />
    </form>
    <template #footer>
      <div class="flex items-center gap-2">
        <button v-if="id" type="button" class="mr-auto text-sm font-medium text-red-600 hover:underline" @click="remove">{{ removing ? 'Really remove?' : 'Remove' }}</button>
        <BaseButton class="ml-auto" variant="secondary" @click="emit('close')">Cancel</BaseButton>
        <BaseButton :loading="saving" @click="save">Save</BaseButton>
      </div>
    </template>
  </BaseModal>
</template>
