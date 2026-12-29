<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { ChatSessionItem } from './types'

const props = defineProps<{
  sessions: ChatSessionItem[]
  currentId?: string | null
  heading: string
  open: boolean
}>()

const emit = defineEmits<{
  new: []
  select: [id: string]
  rename: [id: string, title: string]
  delete: [id: string]
  close: []
}>()

const filter = ref('')
const renamingId = ref<string | null>(null)
const renameValue = ref('')
const confirmDeleteId = ref<string | null>(null)
const renameInput = ref<HTMLInputElement[] | null>(null)

const groups = computed(() => {
  const q = filter.value.trim().toLowerCase()
  const list = q ? props.sessions.filter((s) => (s.title || '').toLowerCase().includes(q)) : props.sessions
  const startOfToday = new Date()
  startOfToday.setHours(0, 0, 0, 0)
  const day = 86_400_000
  const buckets: { label: string; items: ChatSessionItem[] }[] = [
    { label: 'Today', items: [] },
    { label: 'Yesterday', items: [] },
    { label: 'Previous 7 days', items: [] },
    { label: 'Older', items: [] },
  ]
  for (const s of list) {
    const t = new Date(s.updated_at || s.created_at).getTime()
    if (t >= startOfToday.getTime()) buckets[0].items.push(s)
    else if (t >= startOfToday.getTime() - day) buckets[1].items.push(s)
    else if (t >= startOfToday.getTime() - 7 * day) buckets[2].items.push(s)
    else buckets[3].items.push(s)
  }
  return buckets.filter((b) => b.items.length > 0)
})

async function startRename(s: ChatSessionItem) {
  renamingId.value = s.id
  renameValue.value = s.title || ''
  await nextTick()
  renameInput.value?.[0]?.select()
}

function submitRename() {
  if (renamingId.value && renameValue.value.trim()) {
    emit('rename', renamingId.value, renameValue.value.trim())
  }
  renamingId.value = null
}

function onRenameKey(e: KeyboardEvent) {
  if (e.key === 'Enter') {
    e.preventDefault()
    submitRename()
  } else if (e.key === 'Escape') {
    renamingId.value = null
  }
}

function askDelete(id: string) {
  if (confirmDeleteId.value === id) {
    emit('delete', id)
    confirmDeleteId.value = null
  } else {
    confirmDeleteId.value = id
    setTimeout(() => {
      if (confirmDeleteId.value === id) confirmDeleteId.value = null
    }, 5000)
  }
}
</script>

<template>
  <Transition name="fade">
    <div v-if="open" @click="emit('close')" class="lg:hidden fixed inset-0 bg-black/20 backdrop-blur-sm z-40" />
  </Transition>

  <aside
    :class="[
      'w-72 bg-white border-r border-border flex flex-col shrink-0',
      'fixed inset-y-0 left-0 z-50 pt-14 lg:pt-0 lg:static lg:z-auto',
      'transition-transform duration-300 ease-out',
      open ? 'translate-x-0' : '-translate-x-full lg:translate-x-0',
    ]"
  >
    <div class="p-3 space-y-2.5">
      <div class="flex items-center justify-between px-1">
        <h2 class="text-sm font-semibold text-gray-900">{{ heading }}</h2>
        <span class="text-[11px] text-gray-400">{{ sessions.length }}</span>
      </div>
      <button
        type="button"
        @click="emit('new')"
        class="w-full flex items-center justify-center gap-2 rounded-xl bg-primary-600 px-4 py-2 text-sm font-medium text-white shadow-card hover:bg-primary-700"
      >
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
        </svg>
        New chat
      </button>
      <div v-if="sessions.length > 4" class="relative">
        <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
        </svg>
        <input
          v-model="filter"
          placeholder="Search chats"
          class="w-full rounded-lg border border-border bg-surface-secondary pl-8 pr-2.5 py-1.5 text-xs outline-none focus:bg-white focus:border-primary-400"
        />
      </div>
    </div>

    <div class="flex-1 overflow-y-auto scrollbar-thin px-2 pb-3">
      <slot name="top" />
      <div v-if="sessions.length === 0" class="px-3 py-8 text-center text-xs text-gray-400">
        No conversations yet
      </div>
      <div v-else-if="groups.length === 0" class="px-3 py-8 text-center text-xs text-gray-400">
        No matches
      </div>

      <div v-for="group in groups" :key="group.label" class="mb-2">
        <div class="px-2.5 pt-2 pb-1 text-[10px] font-semibold uppercase tracking-wider text-gray-400">
          {{ group.label }}
        </div>
        <TransitionGroup name="list-stagger" tag="div" class="space-y-0.5">
          <div
            v-for="s in group.items"
            :key="s.id"
            @click="renamingId !== s.id && (emit('select', s.id), emit('close'))"
            :class="[
              'group relative flex items-center min-h-10 rounded-lg px-3 py-2.5 text-sm cursor-pointer transition-colors',
              currentId === s.id ? 'bg-primary-50 text-primary-800' : 'text-gray-700 hover:bg-surface-secondary',
            ]"
          >
            <span
              v-if="currentId === s.id"
              class="absolute left-0 top-1/2 -translate-y-1/2 h-5 w-1 rounded-r-full bg-primary-600"
            />
            <input
              v-if="renamingId === s.id"
              ref="renameInput"
              v-model="renameValue"
              @keydown="onRenameKey"
              @blur="submitRename"
              @click.stop
              class="w-full rounded-md border border-primary-300 bg-white px-2 py-1 text-sm outline-none focus:ring-2 focus:ring-primary-500/20"
            />
            <template v-else>
              <span class="truncate flex-1 pr-2 leading-5">{{ s.title || 'New chat' }}</span>
              <span
                :class="[
                  'flex items-center gap-1 shrink-0',
                  confirmDeleteId === s.id ? 'flex' : 'hidden group-hover:flex',
                ]"
              >
                <button
                  v-if="confirmDeleteId !== s.id"
                  type="button"
                  @click.stop="startRename(s)"
                  class="p-1.5 rounded-md text-gray-400 hover:text-gray-700 hover:bg-white"
                  title="Rename"
                  aria-label="Rename chat"
                >
                  <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M16.862 4.487l1.687-1.688a1.875 1.875 0 112.652 2.652L10.582 16.07a4.5 4.5 0 01-1.897 1.13L6 18l.8-2.685a4.5 4.5 0 011.13-1.897l8.932-8.931z" />
                  </svg>
                </button>
                <button
                  type="button"
                  @click.stop="askDelete(s.id)"
                  :class="[
                    'rounded-md transition-colors',
                    confirmDeleteId === s.id
                      ? 'px-2.5 py-1 text-xs font-medium bg-red-600 text-white hover:bg-red-700'
                      : 'p-1.5 text-gray-400 hover:text-red-600 hover:bg-white',
                  ]"
                  :title="confirmDeleteId === s.id ? 'Click again to delete' : 'Delete'"
                  :aria-label="confirmDeleteId === s.id ? 'Confirm delete chat' : 'Delete chat'"
                >
                  <template v-if="confirmDeleteId === s.id">Delete?</template>
                  <svg v-else class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
                  </svg>
                </button>
              </span>
            </template>
          </div>
        </TransitionGroup>
      </div>
    </div>
  </aside>
</template>
