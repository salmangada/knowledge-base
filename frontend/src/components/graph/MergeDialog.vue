<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { listEntities, mergeEntities } from '../../api/graph'
import BaseButton from '../ui/BaseButton.vue'
import BaseInput from '../ui/BaseInput.vue'
import BaseModal from '../ui/BaseModal.vue'
import KindIcon from './KindIcon.vue'
import { errorMessage, useToastStore } from '../../stores/toast'
import type { EntitySummary } from '../../types/graph'
import { count } from './words'

const props = defineProps<{
  open: boolean
  /** The ones already chosen; the first keeps its page. */
  things: EntitySummary[]
}>()
const emit = defineEmits<{ close: []; merged: [] }>()
const toast = useToastStore()

const MAX_FOUND = 5
const chosen = ref<EntitySummary[]>([])
const shownId = ref('') // whose name is kept
const search = ref('')
const found = ref<EntitySummary[]>([])
const saving = ref(false)
const error = ref('')
let request = 0
let timer: ReturnType<typeof setTimeout> | undefined

const offered = computed(() => found.value.filter((f) => !chosen.value.some((c) => c.id === f.id)).slice(0, MAX_FOUND))

watch(() => props.open, (open) => {
  if (!open) return
  chosen.value = [...props.things]
  shownId.value = [...props.things].sort((a, b) => b.files - a.files)[0]?.id ?? ''
  search.value = error.value = ''
  find()
})
watch(search, () => {
  clearTimeout(timer)
  timer = setTimeout(find, 250)
})
onBeforeUnmount(() => clearTimeout(timer))

/** Without a search, offers names that start with the same word. */
async function find() {
  const first = chosen.value[0]
  if (!first) return
  const mine = ++request
  const q = search.value.trim() || first.name.split(/\s+/)[0]
  try {
    const { data } = await listEntities({ merge_with: first.id, q })
    if (mine === request) found.value = data.entities
  } catch (err) {
    if (mine === request) error.value = errorMessage(err, 'Could not search')
  }
}

function add(t: EntitySummary) {
  chosen.value.push(t)
  search.value = ''
}
function remove(t: EntitySummary) {
  chosen.value = chosen.value.filter((c) => c.id !== t.id)
  if (shownId.value === t.id) shownId.value = chosen.value[0].id
}

async function merge() {
  if (saving.value || chosen.value.length < 2) return
  saving.value = true
  error.value = ''
  const name = chosen.value.find((c) => c.id === shownId.value)?.name ?? ''
  try {
    await mergeEntities(chosen.value.map((c) => c.id), name)
    toast.success(`Merged into “${name}”`, 'You can undo this under To review.')
    emit('merged')
  } catch (err) {
    error.value = errorMessage(err, 'Could not merge')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal :open="open" title="Merge into one" description="New files with any of these names will count as the same." @close="emit('close')">
    <div class="space-y-4">
      <fieldset>
        <legend class="mb-1.5 text-sm font-medium text-gray-700">{{ chosen.length > 1 ? 'Which name should be shown?' : 'Merging' }}</legend>
        <ul class="divide-y divide-border rounded-xl border border-border">
          <li v-for="c in chosen" :key="c.id" class="flex items-center gap-3 px-3 py-2.5">
            <label class="flex min-w-0 flex-1 cursor-pointer items-center gap-3">
              <input v-if="chosen.length > 1" v-model="shownId" type="radio" name="shown-name" :value="c.id" class="h-4 w-4 shrink-0 accent-primary-600" />
              <KindIcon v-else :kind="c.kind" :name="c.name" size="sm" />
              <span class="min-w-0">
                <span class="block break-words text-sm font-medium text-gray-900">{{ c.name }}</span>
                <span class="block text-xs text-gray-400">{{ c.label }} · {{ count(c.files, 'file') }}</span>
              </span>
            </label>
            <button
              v-if="chosen.length > 1 && c.id !== things[0]?.id"
              type="button"
              class="shrink-0 rounded p-1 text-gray-400 hover:bg-surface-secondary hover:text-gray-700"
              :aria-label="`Leave out ${c.name}`"
              @click="remove(c)"
            >×</button>
          </li>
        </ul>
      </fieldset>

      <div>
        <BaseInput v-model="search" label="Add another" placeholder="Search by name" />
        <ul v-if="offered.length" class="mt-2 space-y-1">
          <li v-for="f in offered" :key="f.id">
            <button type="button" class="flex w-full items-center gap-3 rounded-lg px-2 py-1.5 text-left hover:bg-surface-secondary" @click="add(f)">
              <KindIcon :kind="f.kind" :name="f.name" size="sm" />
              <span class="min-w-0 flex-1 truncate text-sm text-gray-800">{{ f.name }} <span class="text-xs text-gray-400">{{ count(f.files, 'file') }}</span></span>
              <span class="text-xs font-medium text-primary-700">Add</span>
            </button>
          </li>
        </ul>
        <p v-else-if="search.trim()" class="mt-2 px-2 text-xs text-gray-500">No other {{ chosen[0]?.label.toLowerCase() }} with this name.</p>
      </div>
      <p v-if="error" class="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{{ error }}</p>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <BaseButton variant="secondary" @click="emit('close')">Cancel</BaseButton>
        <BaseButton :loading="saving" :disabled="chosen.length < 2" @click="merge">Merge</BaseButton>
      </div>
    </template>
  </BaseModal>
</template>
