<script setup lang="ts">
import { computed, ref } from 'vue'
import FileUpload from '../FileUpload.vue'
import UploadList from '../UploadList.vue'
import DocumentRow from '../DocumentRow.vue'
import DocumentDrawer from '../DocumentDrawer.vue'
import BaseButton from '../ui/BaseButton.vue'
import ConfirmDialog from '../ui/ConfirmDialog.vue'
import AddTextModal from './AddTextModal.vue'
import Pager from './Pager.vue'
import { processPending } from '../../api/documents'
import { useDocumentStore } from '../../stores/documents'
import { FILES_PER_PAGE, useGraphStore } from '../../stores/graph'
import { useSettingsStore } from '../../stores/settings'
import { errorMessage, useToastStore } from '../../stores/toast'
import type { SectionFile } from '../../types/graph'
import { count } from './words'

const store = useGraphStore()
// Pausing, retrying and starting over work as for any other document.
const documents = useDocumentStore()
const settings = useSettingsStore()
const toast = useToastStore()

const viewingId = ref('')
const viewing = computed(() => store.files.find((f) => f.id === viewingId.value) ?? null)
const removing = ref<SectionFile | null>(null)
const deleting = ref(false)
const pasting = ref(false)
const starting = ref(false)

const embeddingReady = computed(() => !!settings.readiness?.embedding)
const missing = computed(() => {
  if (!settings.readiness) return ''
  if (!settings.readiness.embedding) return 'an embedding key'
  return settings.readiness.model ? '' : 'a model key'
})
const waiting = computed(() => store.files.filter((f) => f.status === 'awaiting_key').length)

function onRejected(reasons: string[]) {
  toast.error(`${count(reasons.length, 'file')} skipped`, reasons.slice(0, 3).join('\n'))
}

async function goTo(page: number) {
  await store.fetchFiles(page)
  window.scrollTo({ top: 0, behavior: 'instant' })
}

async function act(run: (id: string) => Promise<unknown>, file: SectionFile) {
  if (await run(file.id)) await store.refresh()
}

async function startAll() {
  if (!store.section || starting.value) return
  starting.value = true
  try {
    await processPending(store.section.id)
    await store.refresh()
  } catch (err) {
    toast.error('Could not start', errorMessage(err))
  } finally {
    starting.value = false
  }
}

async function remove() {
  const file = removing.value
  if (!file) return
  deleting.value = true
  try {
    await store.removeFile(file.id)
    toast.success(`Deleted “${file.title}”`)
    removing.value = null
  } catch (err) {
    toast.error('Could not delete the file', errorMessage(err))
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <div class="space-y-4">
    <p v-if="missing" class="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800">
      Reading files needs {{ missing }}.
      <router-link to="/settings" class="font-medium underline hover:no-underline">Add it in Settings</router-link>
    </p>
    <div v-else-if="waiting" class="flex items-center justify-between gap-3 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800">
      <span>{{ count(waiting, 'file') }} waiting</span>
      <BaseButton size="sm" :loading="starting" @click="startAll">Start</BaseButton>
    </div>

    <FileUpload :compact="store.files.length > 0" @upload="store.uploadFiles" @rejected="onRejected" />
    <div class="flex justify-end">
      <button type="button" class="text-xs font-medium text-primary-700 hover:underline" @click="pasting = true">or paste text</button>
    </div>
    <UploadList :uploads="store.uploads" @dismiss="store.dismissUpload" />

    <TransitionGroup name="list-stagger" tag="div" class="space-y-2">
      <DocumentRow
        v-for="f in store.files"
        :key="f.id"
        :document="f"
        in-section
        :embedding-ready="embeddingReady"
        :busy="documents.processingIds.includes(f.id)"
        @process="act(documents.process, f)"
        @pause="act(documents.pause, f)"
        @open="viewingId = f.id"
        @delete="removing = f"
      >
        <template #note>
          <p v-if="f.graph" class="mt-1 flex flex-wrap items-center gap-x-1.5 text-xs text-gray-500">
            <template v-if="f.graph.subject">
              <router-link :to="`/graph/things/${f.graph.subject.id}`" class="font-medium text-primary-700 hover:underline" @click.stop @keydown.enter.stop>
                {{ f.graph.subject.name }}
              </router-link>
              <span>·</span>
            </template>
            <span>{{ count(f.graph.entities, 'person or thing', 'people and things') }}, {{ count(f.graph.facts, 'connection') }}</span>
            <span v-if="f.graph.outdated" class="text-amber-700">· read before you changed the types</span>
          </p>
        </template>
      </DocumentRow>
    </TransitionGroup>
    <Pager :page="store.page" :total="store.totalFiles" :page-size="FILES_PER_PAGE" @go="goTo" />

    <DocumentDrawer :document="viewing" in-section @close="viewingId = ''" @changed="store.refresh()">
      <template #overview>
        <section v-if="viewing?.graph">
          <h4 class="mb-2 text-xs font-semibold uppercase tracking-wide text-gray-500">Found in this file</h4>
          <div class="rounded-xl border border-border bg-surface-secondary p-4 text-sm text-gray-700">
            <p v-if="viewing.graph.subject">
              About
              <router-link :to="`/graph/things/${viewing.graph.subject.id}`" class="font-medium text-primary-700 hover:underline">{{ viewing.graph.subject.name }}</router-link>
            </p>
            <p>{{ count(viewing.graph.entities, 'person or thing', 'people and things') }} and {{ count(viewing.graph.facts, 'connection') }}, each with the sentence it was read in.</p>
          </div>
        </section>
        <p v-else-if="viewing?.status === 'processing' || viewing?.status === 'pending'" class="text-sm text-gray-500">
          What is found in the file appears here once it has been read.
        </p>
      </template>
    </DocumentDrawer>

    <AddTextModal :open="pasting" @close="pasting = false" />
    <ConfirmDialog
      :open="!!removing"
      title="Delete file?"
      :description="removing ? `“${removing.title}” is deleted with everything only this file says. People and things other files mention stay.` : ''"
      :loading="deleting"
      @close="removing = null"
      @confirm="remove"
    />
  </div>
</template>
