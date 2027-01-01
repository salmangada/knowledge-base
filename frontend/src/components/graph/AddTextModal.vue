<script setup lang="ts">
import { ref, watch } from 'vue'
import BaseModal from '../ui/BaseModal.vue'
import BaseInput from '../ui/BaseInput.vue'
import BaseTextarea from '../ui/BaseTextarea.vue'
import BaseButton from '../ui/BaseButton.vue'
import { errorMessage } from '../../stores/toast'
import { useGraphStore } from '../../stores/graph'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ close: [] }>()

const store = useGraphStore()
const title = ref('')
const text = ref('')
const error = ref('')
const saving = ref(false)

watch(
  () => props.open,
  (open) => {
    if (open) title.value = text.value = error.value = ''
  }
)

async function submit() {
  if (!title.value.trim() || !text.value.trim()) {
    error.value = 'Give the text a title and some content'
    return
  }
  if (saving.value) return
  saving.value = true
  error.value = ''
  try {
    await store.addText(title.value, text.value)
    emit('close')
  } catch (err) {
    error.value = errorMessage(err, 'Could not add the text')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal :open="open" title="Paste text" description="It is kept as a text file in this section" size="lg" @close="emit('close')">
    <div class="space-y-4">
      <BaseInput v-model="title" label="Title" placeholder="e.g. Notes from the partner call" :maxlength="200" autofocus />
      <BaseTextarea v-model="text" label="Text" :rows="10" />
      <p v-if="error" class="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{{ error }}</p>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <BaseButton variant="secondary" @click="emit('close')">Cancel</BaseButton>
        <BaseButton :loading="saving" @click="submit">Add text</BaseButton>
      </div>
    </template>
  </BaseModal>
</template>
