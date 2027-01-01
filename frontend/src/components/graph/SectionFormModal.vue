<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import BaseModal from '../ui/BaseModal.vue'
import BaseInput from '../ui/BaseInput.vue'
import BaseButton from '../ui/BaseButton.vue'
import BaseToggle from '../ui/BaseToggle.vue'
import { errorMessage } from '../../stores/toast'
import { useGraphStore } from '../../stores/graph'
import KindIcon from './KindIcon.vue'
import { mainKind } from './words'
import type { GraphSection, GraphTemplate } from '../../types/graph'

const props = defineProps<{
  open: boolean
  /** The template to start with. */
  template?: string
}>()
const emit = defineEmits<{ close: []; created: [section: GraphSection] }>()

const store = useGraphStore()
const form = reactive({ name: '', description: '', template: '', link: true })
const error = ref('')
const saving = ref(false)

watch(
  () => props.open,
  async (open) => {
    if (!open) return
    Object.assign(form, { name: '', description: '', template: '', link: true })
    error.value = ''
    try {
      await store.fetchTemplates()
      const first = store.templates.find((t) => t.id === props.template) ?? store.templates[0]
      if (!form.template && first) choose(first)
    } catch (err) {
      error.value = errorMessage(err, 'Could not load the templates')
    }
  },
  { immediate: true }
)

/** Picks a template, and takes its name unless one was typed. */
function choose(t: GraphTemplate) {
  const untouched = !form.name || store.templates.some((other) => other.schema.name === form.name)
  form.template = t.id
  if (untouched) form.name = t.schema.name
}

async function submit() {
  if (!form.name.trim()) {
    error.value = 'Give the section a name'
    return
  }
  if (saving.value || !form.template) return
  saving.value = true
  error.value = ''
  try {
    const section = await store.createSection({
      name: form.name.trim(), description: form.description.trim(), template: form.template, link_across: form.link,
    })
    emit('created', section)
  } catch (err) {
    error.value = errorMessage(err, 'Could not create the section')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal :open="open" title="New section" size="lg" @close="emit('close')">
    <form class="space-y-5" @submit.prevent="submit">
      <fieldset>
        <legend class="mb-2 block text-sm font-medium text-gray-700">What are the files?</legend>
        <div class="grid gap-3 sm:grid-cols-3">
          <button
            v-for="t in store.templates"
            :key="t.id"
            type="button"
            :aria-pressed="form.template === t.id"
            :class="[
              'flex flex-col items-start rounded-xl border p-3.5 text-left transition-all',
              form.template === t.id ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20' : 'border-border hover:border-gray-300 hover:bg-surface-secondary',
            ]"
            @click="choose(t)"
          >
            <KindIcon :kind="mainKind(t.schema)" size="sm" />
            <span class="mt-2 block text-sm font-medium text-gray-900">{{ t.schema.name }}</span>
            <span class="mt-0.5 block text-xs text-gray-500">{{ t.schema.description }}</span>
          </button>
        </div>
        <p class="mt-2 text-xs text-gray-400">Something else? Pick the closest and change it in Settings.</p>
      </fieldset>

      <BaseInput v-model="form.name" label="Name" :maxlength="100" />
      <BaseInput v-model="form.description" label="Description" placeholder="Optional" :maxlength="1000" />
      <BaseToggle
        v-model="form.link"
        label="Connect with my other sections"
        description="Can't be changed once files are added."
      />
      <p v-if="error" class="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{{ error }}</p>
      <button type="submit" class="hidden" />
    </form>
    <template #footer>
      <div class="flex justify-end gap-2">
        <BaseButton variant="secondary" @click="emit('close')">Cancel</BaseButton>
        <BaseButton :loading="saving" :disabled="!form.template" @click="submit">Create section</BaseButton>
      </div>
    </template>
  </BaseModal>
</template>
