<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import BaseInput from '../ui/BaseInput.vue'
import BaseButton from '../ui/BaseButton.vue'
import BaseToggle from '../ui/BaseToggle.vue'
import ConfirmDialog from '../ui/ConfirmDialog.vue'
import SchemaEditor from './SchemaEditor.vue'
import { useGraphStore } from '../../stores/graph'
import { errorMessage, useToastStore } from '../../stores/toast'
import type { GraphSchema, GraphSection } from '../../types/graph'
import { count } from './words'

const props = defineProps<{ section: GraphSection }>()
const store = useGraphStore()
const toast = useToastStore()
const router = useRouter()

const form = reactive({ name: '', description: '', link: true })
const fromSection = () => ({ name: props.section.name, description: props.section.description, link: props.section.link_across })
const changed = computed(() => JSON.stringify({ ...form }) !== JSON.stringify(fromSection()))
watch(() => JSON.stringify(fromSection()), () => Object.assign(form, fromSection()), { immediate: true })

const template = computed(() => store.templates.find((t) => t.id === props.section.template)?.schema)
onMounted(() => store.fetchTemplates().catch(() => {})) // only for suggestions

const saving = ref(false)
const reading = ref(false)
const confirming = ref(false)
const deleting = ref(false)

async function save() {
  if (!form.name.trim() || saving.value) return
  saving.value = true
  try {
    await store.updateSection(props.section.id, { name: form.name.trim(), description: form.description.trim(), link_across: form.link })
    toast.success('Section saved')
  } catch (err) {
    toast.error('Could not save the section', errorMessage(err))
  } finally {
    saving.value = false
  }
}

async function saveTypes(schema: GraphSchema) {
  await store.saveSchema(props.section.id, schema)
  toast.success('Saved')
}

async function readAgain() {
  reading.value = true
  try {
    toast.success(`Reading ${count(await store.readAgain(), 'file')} again`)
  } catch (err) {
    toast.error('Could not start', errorMessage(err))
  } finally {
    reading.value = false
  }
}

async function remove() {
  deleting.value = true
  const name = props.section.name
  try {
    await store.deleteSection(props.section.id)
    toast.success(`Deleted “${name}”`)
    router.push('/graph')
  } catch (err) {
    toast.error('Could not delete the section', errorMessage(err))
    deleting.value = false
  }
}
</script>

<template>
  <div class="space-y-5">
    <div v-if="section.outdated" class="flex items-center gap-3 rounded-2xl border border-amber-200 bg-amber-50 px-5 py-3 text-sm text-amber-900">
      <span class="flex-1">{{ count(section.outdated, 'file was', 'files were') }} read with the old settings.</span>
      <BaseButton size="sm" :loading="reading" :title="`About ${count(section.outdated_calls, 'model call')}`" @click="readAgain">Read again</BaseButton>
    </div>

    <form class="rounded-2xl border border-border bg-white p-5 shadow-card" @submit.prevent="save">
      <h2 class="text-base font-semibold text-gray-900">General</h2>
      <div class="mt-4 grid gap-4 sm:grid-cols-2">
        <BaseInput v-model="form.name" label="Name" :maxlength="100" />
        <BaseInput v-model="form.description" label="Description" placeholder="Optional" :maxlength="1000" />
      </div>
      <BaseToggle v-if="!section.files" v-model="form.link" class="mt-4" label="Connect with my other sections" />
      <p v-else class="mt-4 text-xs text-gray-500" title="Fixed once files are added">
        {{ section.link_across ? 'Connected with your other sections' : 'Kept separate from your other sections' }}
      </p>
      <div v-if="changed" class="mt-4 flex justify-end gap-2">
        <BaseButton size="sm" variant="secondary" @click="Object.assign(form, fromSection())">Discard</BaseButton>
        <BaseButton size="sm" type="submit" :loading="saving" :disabled="!form.name.trim()">Save</BaseButton>
      </div>
    </form>

    <SchemaEditor :schema="section.schema" :template="template" :save="saveTypes" />

    <div class="flex justify-end">
      <button type="button" class="rounded-lg px-3 py-2 text-sm font-medium text-red-600 hover:bg-red-50" @click="confirming = true">Delete this section</button>
    </div>
    <ConfirmDialog
      :open="confirming"
      title="Delete section?"
      :description="`“${section.name}” and its ${count(section.files, 'file')} will be deleted. This can't be undone.`"
      confirm-label="Delete section"
      :loading="deleting"
      @close="confirming = false"
      @confirm="remove"
    />
  </div>
</template>
