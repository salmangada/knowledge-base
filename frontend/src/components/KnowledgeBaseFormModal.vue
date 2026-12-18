<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import BaseModal from './ui/BaseModal.vue'
import BaseInput from './ui/BaseInput.vue'
import BaseTextarea from './ui/BaseTextarea.vue'
import BaseButton from './ui/BaseButton.vue'
import { errorMessage } from '../stores/toast'
import { MAX_FILE_MB } from '../stores/documents'
import type { KnowledgeBase } from '../types'

export interface KBFormPayload {
  name: string
  description: string
  type: string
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

const types = [
  {
    value: 'general',
    label: 'General',
    description: 'Docs, wikis, notes and references',
    tone: 'primary',
  },
  {
    value: 'resume',
    label: 'Resumes',
    description: 'Extracts candidate profiles for screening',
    tone: 'amber',
  },
]

const form = reactive<KBFormPayload>({ name: '', description: '', type: 'general' })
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
    form.type = props.kb?.type || 'general'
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
    await props.submit({ name: form.name.trim(), description: form.description.trim(), type: form.type })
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

      <fieldset>
        <legend class="block text-sm font-medium text-gray-700 mb-2">Type</legend>
        <div class="grid grid-cols-2 gap-3">
          <button
            v-for="t in types"
            :key="t.value"
            type="button"
            :disabled="isEdit"
            @click="form.type = t.value"
            :class="[
              'relative text-left p-3.5 rounded-xl border transition-all',
              form.type === t.value
                ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20'
                : 'border-border hover:border-gray-300 hover:bg-surface-secondary',
              isEdit && form.type !== t.value ? 'opacity-40 cursor-not-allowed' : '',
              isEdit ? 'cursor-default' : '',
            ]"
          >
            <span
              :class="[
                'mb-2 w-8 h-8 rounded-lg flex items-center justify-center',
                t.tone === 'amber' ? 'bg-amber-100 text-amber-700' : 'bg-primary-100 text-primary-700',
              ]"
            >
              <svg v-if="t.value === 'general'" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19.5 14.25v-2.625a3.375 3.375 0 00-3.375-3.375h-1.5A1.125 1.125 0 0113.5 7.125v-1.5a3.375 3.375 0 00-3.375-3.375H8.25m0 12.75h7.5m-7.5 3H12M10.5 2.25H5.625c-.621 0-1.125.504-1.125 1.125v17.25c0 .621.504 1.125 1.125 1.125h12.75c.621 0 1.125-.504 1.125-1.125V11.25a9 9 0 00-9-9z" />
              </svg>
              <svg v-else class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 9h3.75M15 12h3.75M15 15h3.75M4.5 19.5h15a2.25 2.25 0 002.25-2.25V6.75A2.25 2.25 0 0019.5 4.5h-15a2.25 2.25 0 00-2.25 2.25v10.5A2.25 2.25 0 004.5 19.5zm6-10.125a1.875 1.875 0 11-3.75 0 1.875 1.875 0 013.75 0zm1.294 6.336a6.721 6.721 0 01-3.17.789 6.721 6.721 0 01-3.168-.789 3.376 3.376 0 016.338 0z" />
              </svg>
            </span>
            <span class="block font-medium text-sm text-gray-900">{{ t.label }}</span>
            <span class="block text-xs text-gray-500 mt-0.5">{{ t.description }}</span>
            <span
              v-if="form.type === t.value"
              class="absolute top-3 right-3 w-5 h-5 rounded-full bg-primary-600 text-white flex items-center justify-center"
            >
              <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
              </svg>
            </span>
          </button>
        </div>
        <p v-if="isEdit" class="mt-1.5 text-[11px] text-gray-400">The type is fixed once documents have been processed.</p>
      </fieldset>

      <div v-if="!isEdit" class="flex items-start gap-2 rounded-lg bg-surface-secondary border border-border px-3 py-2.5">
        <svg class="w-4 h-4 text-primary-600 shrink-0 mt-0.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
        </svg>
        <p class="text-xs text-gray-500">
          Next you'll add files: PDF, Word, Excel, CSV, text, Markdown or images, up to {{ MAX_FILE_MB }} MB each.
        </p>
      </div>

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
