<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { KnowledgeBase } from '../types'

const props = defineProps<{
  modelValue: string[]
  knowledgeBases: KnowledgeBase[]
  /** Pill-style trigger that opens upward and hides the chips (for the chat composer). */
  compact?: boolean
}>()

const compactLabel = computed(() => {
  const n = props.modelValue.length
  if (n === 0) return 'No knowledge base'
  if (n === props.knowledgeBases.length && n > 1) return 'All knowledge bases'
  if (n === 1) return getName(props.modelValue[0])
  return `${n} knowledge bases`
})

const emit = defineEmits<{
  'update:modelValue': [value: string[]]
}>()

const open = ref(false)
const root = ref<HTMLElement | null>(null)

function onDocumentClick(e: MouseEvent) {
  if (open.value && root.value && !root.value.contains(e.target as Node)) {
    open.value = false
  }
}

onMounted(() => document.addEventListener('click', onDocumentClick))
onBeforeUnmount(() => document.removeEventListener('click', onDocumentClick))

function toggle(kbId: string) {
  const current = [...props.modelValue]
  const idx = current.indexOf(kbId)
  if (idx > -1) {
    current.splice(idx, 1)
  } else {
    current.push(kbId)
  }
  emit('update:modelValue', current)
}

function selectAll() {
  emit('update:modelValue', props.knowledgeBases.map((kb) => kb.id))
}

function clearAll() {
  emit('update:modelValue', [])
}

function remove(kbId: string) {
  emit('update:modelValue', props.modelValue.filter((id) => id !== kbId))
}

function getName(kbId: string): string {
  return props.knowledgeBases.find((kb) => kb.id === kbId)?.name || kbId
}
</script>

<template>
  <div ref="root" class="relative inline-flex items-center gap-2">
    <button
      v-if="compact"
      type="button"
      @click="open = !open"
      :class="[
        'inline-flex items-center gap-1.5 rounded-lg px-2 py-1 text-xs font-medium transition-colors',
        open ? 'bg-surface-tertiary text-gray-900' : 'text-gray-600 hover:bg-surface-tertiary hover:text-gray-900',
        modelValue.length === 0 && 'text-amber-700',
      ]"
    >
      <svg class="w-3.5 h-3.5 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M20.25 6.375c0 2.278-3.694 4.125-8.25 4.125S3.75 8.653 3.75 6.375m16.5 0c0-2.278-3.694-4.125-8.25-4.125S3.75 4.097 3.75 6.375m16.5 0v11.25c0 2.278-3.694 4.125-8.25 4.125s-8.25-1.847-8.25-4.125V6.375m16.5 5.625c0 2.278-3.694 4.125-8.25 4.125s-8.25-1.847-8.25-4.125" />
      </svg>
      <span class="max-w-[10rem] truncate">{{ compactLabel }}</span>
      <svg :class="['w-3 h-3 text-gray-400 chevron-rotate', !open && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
      </svg>
    </button>
    <button
      v-else
      type="button"
      @click="open = !open"
      class="flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-border bg-white text-sm hover:border-gray-300 transition-colors"
    >
      <svg class="w-3.5 h-3.5 text-gray-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 11H5m14 0a2 2 0 012 2v6a2 2 0 01-2 2H5a2 2 0 01-2-2v-6a2 2 0 012-2m14 0V9a2 2 0 00-2-2M5 11V9a2 2 0 012-2m0 0V5a2 2 0 012-2h6a2 2 0 012 2v2M7 7h10" />
      </svg>
      <span class="text-gray-700">Knowledge Base</span>
      <span
        v-if="modelValue.length > 0"
        class="bg-primary-100 text-primary-700 text-xs font-medium px-1.5 py-0.5 rounded-full"
      >
        {{ modelValue.length }}
      </span>
      <svg :class="['w-3.5 h-3.5 text-gray-400 transition-transform', open && 'rotate-180']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
      </svg>
    </button>

    <Transition name="pop">
      <div
        v-if="open"
        :class="[
          'absolute left-0 w-72 bg-white rounded-xl shadow-elevated border border-border z-50 overflow-hidden',
          compact ? 'bottom-full mb-2 origin-bottom-left' : 'top-full mt-1.5',
        ]"
      >
        <div class="flex items-center justify-between px-3 py-2 border-b border-border bg-surface-secondary">
          <span class="text-xs font-semibold text-gray-500 uppercase tracking-wider">
            Knowledge Bases
          </span>
          <div class="flex items-center gap-2">
            <button class="text-xs text-primary-600 hover:text-primary-700" @click="selectAll">All</button>
            <button class="text-xs text-gray-400 hover:text-gray-600" @click="clearAll">Clear</button>
          </div>
        </div>

        <div class="max-h-64 overflow-y-auto scrollbar-thin py-1">
          <button
            v-for="kb in knowledgeBases"
            :key="kb.id"
            type="button"
            @click="toggle(kb.id)"
            class="w-full flex items-center px-3 py-2 hover:bg-surface-secondary transition-colors text-left"
          >
            <span
              :class="[
                'w-4 h-4 rounded border mr-2.5 flex items-center justify-center transition-colors shrink-0',
                modelValue.includes(kb.id) ? 'bg-primary-600 border-primary-600' : 'border-gray-300',
              ]"
            >
              <svg v-if="modelValue.includes(kb.id)" class="w-3 h-3 text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M5 13l4 4L19 7" />
              </svg>
            </span>
            <span class="text-sm text-gray-700 truncate">{{ kb.name }}</span>
            <span v-if="kb.type === 'resume'" class="text-[10px] bg-amber-100 text-amber-700 px-1.5 py-0.5 rounded font-medium leading-none shrink-0 ml-1.5">Resume</span>
            <span class="ml-auto text-xs text-gray-400 shrink-0">{{ kb.doc_count }} docs</span>
          </button>
        </div>

        <div v-if="knowledgeBases.length === 0" class="px-4 py-6 text-sm text-gray-500 text-center">
          No knowledge bases available
        </div>
      </div>
    </Transition>

    <span
      v-for="kbId in compact ? [] : modelValue"
      :key="kbId"
      class="inline-flex items-center bg-primary-50 text-primary-700 text-xs font-medium px-2 py-0.5 rounded-full"
    >
      {{ getName(kbId) }}
      <button type="button" class="ml-1 hover:text-primary-900" aria-label="Remove" @click="remove(kbId)">
        <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
        </svg>
      </button>
    </span>
  </div>
</template>
