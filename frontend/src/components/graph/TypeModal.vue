<script setup lang="ts">
import { computed } from 'vue'
import BaseButton from '../ui/BaseButton.vue'
import BaseInput from '../ui/BaseInput.vue'
import BaseModal from '../ui/BaseModal.vue'
import BaseSelect from '../ui/BaseSelect.vue'
import BaseToggle from '../ui/BaseToggle.vue'
import KindIcon from './KindIcon.vue'
import type { EntityType, GraphKind, GraphSchema } from '../../types/graph'
import { KEY_DETAILS, detailIds, removeType, typeId } from './schemaEdit'
import { useSchemaForm } from './schemaForm'
import { KIND_LABELS, count, sentence } from './words'

const props = defineProps<{ id: string | null; schema: GraphSchema; save: (schema: GraphSchema) => Promise<unknown> }>()
const emit = defineEmits<{ close: [] }>()

const { form, error, saving, removing, submit } = useSchemaForm(props, () => emit('close'), () => {
  const t: EntityType = props.schema.entity_types[props.id ?? ''] ?? { label: '', plural: '', kind: 'other', same_name: 'ask', attrs: [], keys: [], hint: '' }
  return { type: t, details: (t.attrs ?? []).map(sentence).join(', '), subject: !!props.id && props.schema.document_subject === props.id }
})

const kinds = Object.entries(KIND_LABELS) as [GraphKind, string][]
const sameName = computed(() => [
  ...(form.value.type.kind === 'person' ? [] : [{ value: 'merge', label: 'They are the same' }]),
  { value: 'shared', label: 'The same if they share a connection' },
  ...(form.value.type.kind === 'person' ? [] : [{ value: 'own', label: 'Only the same for the same person' }]),
  { value: 'ask', label: 'Ask me' },
])
const identifying = computed(() => detailIds(form.value.details).filter((d) => KEY_DETAILS.includes(d)))
const connections = computed(() => Object.values(props.schema.relation_types).filter((r) => r.from.includes(props.id ?? '') || r.to.includes(props.id ?? '')).length)

function setKind(kind: GraphKind) {
  form.value.type.kind = kind
  if (kind === 'person' && ['merge', 'own'].includes(form.value.type.same_name)) form.value.type.same_name = 'ask'
}
function toggleKey(key: string) {
  const keys = form.value.type.keys ?? []
  form.value.type.keys = keys.includes(key) ? keys.filter((k) => k !== key) : [...keys, key]
}

function save() {
  const { type, details, subject } = form.value
  if (!type.label.trim()) {
    error.value = 'Give it a name'
    return
  }
  submit((schema) => {
    const id = props.id || typeId(type.label, schema)
    schema.entity_types[id] = { ...type, attrs: detailIds(details) }
    if (subject) schema.document_subject = id
    else if (schema.document_subject === id) schema.document_subject = ''
  })
}
function remove() {
  if (!removing.value) removing.value = true
  else submit((schema) => removeType(schema, props.id ?? ''))
}
</script>

<template>
  <BaseModal :open="id !== null" :title="id ? `Edit ${schema.entity_types[id]?.label ?? ''}` : 'What else should be found?'" @close="emit('close')">
    <form class="space-y-5" @submit.prevent="save">
      <BaseInput v-model="form.type.label" label="Name" placeholder="e.g. Company" :maxlength="60" />
      <fieldset>
        <legend class="mb-1.5 text-sm font-medium text-gray-700">It is a</legend>
        <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
          <button
            v-for="[kind, label] in kinds"
            :key="kind"
            type="button"
            :aria-pressed="form.type.kind === kind"
            :class="[
              'flex flex-col items-center gap-1.5 rounded-lg border px-1 py-2 text-center text-xs font-medium transition-colors',
              form.type.kind === kind ? 'border-primary-500 bg-primary-50 text-primary-800 ring-1 ring-primary-500/30' : 'border-border text-gray-600 hover:bg-surface-secondary',
            ]"
            @click="setKind(kind)"
          ><KindIcon :kind="kind" size="sm" />{{ label }}</button>
        </div>
      </fieldset>
      <BaseInput v-model="form.details" label="Details to note" placeholder="e.g. Email, Location" />
      <BaseToggle v-model="form.subject" label="Each file is about one of these" />
      <details class="group rounded-xl border border-border">
        <summary class="cursor-pointer select-none px-3 py-2.5 text-sm font-medium text-gray-600 hover:text-gray-900">More options</summary>
        <div class="space-y-4 border-t border-border p-3">
          <BaseInput :model-value="form.type.hint ?? ''" label="What counts as one" placeholder="e.g. An employer, not a client" :maxlength="300" @update:model-value="form.type.hint = $event" />
          <BaseInput :model-value="form.type.plural ?? ''" label="Name for several" placeholder="e.g. Companies" :maxlength="60" @update:model-value="form.type.plural = $event" />
          <BaseSelect :model-value="form.type.same_name" label="When two have the same name" :options="sameName" @update:model-value="form.type.same_name = $event as EntityType['same_name']" />
          <BaseToggle :model-value="form.type.titled ?? false" label="Only with a title of its own" @update:model-value="form.type.titled = $event" />
          <div v-if="identifying.length">
            <span class="mb-1.5 block text-sm font-medium text-gray-700">Always the same one if equal</span>
            <label v-for="d in identifying" :key="d" class="mr-4 inline-flex items-center gap-1.5 text-sm text-gray-700">
              <input type="checkbox" :checked="form.type.keys?.includes(d)" class="h-4 w-4 accent-primary-600" @change="toggleKey(d)" /> {{ sentence(d) }}
            </label>
          </div>
        </div>
      </details>
      <p v-if="error" class="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{{ error }}</p>
      <button type="submit" class="hidden" />
    </form>
    <template #footer>
      <div class="flex items-center gap-2">
        <button v-if="id" type="button" class="mr-auto text-sm font-medium text-red-600 hover:underline" @click="remove">
          {{ !removing ? 'Remove' : connections ? `Remove with ${count(connections, 'connection')}?` : 'Really remove?' }}
        </button>
        <BaseButton class="ml-auto" variant="secondary" @click="emit('close')">Cancel</BaseButton>
        <BaseButton :loading="saving" @click="save">Save</BaseButton>
      </div>
    </template>
  </BaseModal>
</template>
