<script setup lang="ts">
import { reactive, ref } from 'vue'
import BaseModal from './ui/BaseModal.vue'
import BaseInput from './ui/BaseInput.vue'
import BaseTextarea from './ui/BaseTextarea.vue'
import BaseButton from './ui/BaseButton.vue'

const emit = defineEmits<{
  close: []
  created: [payload: { name: string; description: string; type: string }]
}>()

const props = defineProps<{ open: boolean }>()

const form = reactive({
  name: '',
  description: '',
  type: 'general',
})
const errors = reactive<{ name?: string }>({})

function reset() {
  form.name = ''
  form.description = ''
  form.type = 'general'
  errors.name = undefined
}

function submit() {
  errors.name = form.name.trim() ? undefined : 'Please enter a name for your knowledge base'
  if (errors.name) return
  emit('created', { name: form.name.trim(), description: form.description.trim(), type: form.type })
  reset()
}
</script>

<template>
  <BaseModal
    :open="open"
    title="Create a knowledge base"
    description="Organize documents by topic, project, or candidate pool"
    @close="$emit('close')"
  >
    <div class="space-y-5">
      <BaseInput
        v-model="form.name"
        label="Name"
        placeholder="e.g. Engineering Wiki"
        :error="errors.name"
        autofocus
      />

      <BaseTextarea
        v-model="form.description"
        label="Description"
        placeholder="What is this knowledge base for?"
        hint="Optional, but helps you remember its purpose"
      />

      <div>
        <span class="block text-sm font-medium text-gray-700 mb-2">Type</span>
        <div class="grid grid-cols-2 gap-3">
          <button
            type="button"
            @click="form.type = 'general'"
            :class="[
              'text-left p-3 rounded-xl border transition-all',
              form.type === 'general'
                ? 'border-primary-500 bg-primary-50 ring-1 ring-primary-500'
                : 'border-border hover:border-gray-300',
            ]"
          >
            <div class="font-medium text-sm text-gray-900">General</div>
            <div class="text-xs text-gray-500 mt-0.5">Documents, notes, and references</div>
          </button>
          <button
            type="button"
            @click="form.type = 'resume'"
            :class="[
              'text-left p-3 rounded-xl border transition-all',
              form.type === 'resume'
                ? 'border-primary-500 bg-primary-50 ring-1 ring-primary-500'
                : 'border-border hover:border-gray-300',
            ]"
          >
            <div class="font-medium text-sm text-gray-900">Resume</div>
            <div class="text-xs text-gray-500 mt-0.5">Candidate profiles and screening</div>
          </button>
        </div>
      </div>

      <div class="flex items-start gap-2 bg-surface-secondary border border-border rounded-lg px-3 py-2.5">
        <svg class="w-4 h-4 text-primary-600 shrink-0 mt-0.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
        </svg>
        <p class="text-xs text-gray-500">
          Supported files: PDF, DOCX, XLSX, TXT, Markdown, CSV, and images. Up to 50 MB each.
        </p>
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end gap-3">
        <BaseButton variant="secondary" @click="$emit('close')">Cancel</BaseButton>
        <BaseButton @click="submit">Create knowledge base</BaseButton>
      </div>
    </template>
  </BaseModal>
</template>
