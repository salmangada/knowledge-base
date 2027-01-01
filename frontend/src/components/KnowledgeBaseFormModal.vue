<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import BaseModal from './ui/BaseModal.vue'
import BaseInput from './ui/BaseInput.vue'
import BaseTextarea from './ui/BaseTextarea.vue'
import BaseButton from './ui/BaseButton.vue'
import GraphNote from './GraphNote.vue'
import { errorMessage } from '../stores/toast'
import { MAX_FILE_MB } from '../stores/documents'
import type { KnowledgeBase } from '../types'

export interface KBFormPayload {
  name: string
  description: string
}

const props = defineProps<{
  open: boolean
  /** When set, the form edits this knowledge base instead of creating one. */
  kb?: KnowledgeBase | null
  submit: (payload: KBFormPayload) => Promise<unknown>
}>()

const emit = defineEmits<{ close: [] }>()

const NAME_MAX = 60
const DESC_MAX = 240

const form = reactive<KBFormPayload>({ name: '', description: '' })
const nameError = ref('')
const serverError = ref('')
const saving = ref(false)
const isEdit = computed(() => !!props.kb)

watch(
  () => props.open,
  (open) => {
    if (!open) return
    form.name = props.kb?.name ?? ''
    form.description = props.kb?.description ?? ''
    nameError.value = ''
    serverError.value = ''
  },
  { immediate: true }
)

watch(
  () => form.name,
  (name) => {
    if (name.trim()) nameError.value = ''
  }
)

async function onSubmit() {
  nameError.value = form.name.trim() ? '' : 'Give your knowledge base a name'
  if (nameError.value || saving.value) return
  saving.value = true
  serverError.value = ''
  try {
    await props.submit({ name: form.name.trim(), description: form.description.trim() })
    emit('close')
  } catch (err) {
    serverError.value = errorMessage(err, 'Could not save the knowledge base')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="isEdit ? 'Edit knowledge base' : 'New knowledge base'"
    :description="isEdit ? 'Update how this collection is named and described' : 'A collection of documents you can chat with'"
    @close="emit('close')"
  >
    <template #icon>
      <span class="w-10 h-10 rounded-xl bg-gradient-to-br from-primary-500 to-primary-700 text-white flex items-center justify-center shrink-0 shadow-card">
        <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M20.25 6.375c0 2.278-3.694 4.125-8.25 4.125S3.75 8.653 3.75 6.375m16.5 0c0-2.278-3.694-4.125-8.25-4.125S3.75 4.097 3.75 6.375m16.5 0v11.25c0 2.278-3.694 4.125-8.25 4.125s-8.25-1.847-8.25-4.125V6.375m16.5 5.625c0 2.278-3.694 4.125-8.25 4.125s-8.25-1.847-8.25-4.125" />
        </svg>
      </span>
    </template>

    <form class="space-y-5" @submit.prevent="onSubmit">
      <BaseInput
        v-model="form.name"
        label="Name"
        placeholder="e.g. Engineering Wiki"
        :error="nameError"
        :maxlength="NAME_MAX"
        autofocus
        @enter="onSubmit"
      >
        <template #label-extra>
          <span class="text-[11px] font-normal text-gray-400">{{ form.name.length }}/{{ NAME_MAX }}</span>
        </template>
      </BaseInput>

      <div>
        <BaseTextarea
          v-model="form.description"
          label="Description"
          placeholder="What will you keep here? e.g. Runbooks, onboarding docs and architecture notes"
          :rows="3"
        />
        <div class="mt-1 flex justify-between text-[11px] text-gray-400">
          <span>Optional — shown on the documents page</span>
          <span :class="form.description.length > DESC_MAX && 'text-red-600'">{{ form.description.length }}/{{ DESC_MAX }}</span>
        </div>
      </div>

      <div v-if="!isEdit" class="flex items-start gap-2 rounded-lg bg-surface-secondary border border-border px-3 py-2.5">
        <svg class="w-4 h-4 text-primary-600 shrink-0 mt-0.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
        </svg>
        <p class="text-xs text-gray-500">
          Next you'll add files: PDF, Word, Excel, CSV, text, Markdown or images, up to {{ MAX_FILE_MB }} MB each.
        </p>
      </div>
      <GraphNote />

      <Transition name="slide-fade">
        <p v-if="serverError" class="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{{ serverError }}</p>
      </Transition>

      <button type="submit" class="hidden" />
    </form>

    <template #footer>
      <div class="flex justify-end gap-2">
        <BaseButton variant="secondary" @click="emit('close')">Cancel</BaseButton>
        <BaseButton :loading="saving" :disabled="form.description.length > DESC_MAX" @click="onSubmit">
          {{ isEdit ? 'Save changes' : 'Create knowledge base' }}
        </BaseButton>
      </div>
    </template>
  </BaseModal>
</template>
