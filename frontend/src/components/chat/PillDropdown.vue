<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'

export interface PillOption {
  value: string
  label: string
  description?: string
  disabled?: boolean
}

const props = defineProps<{
  modelValue: string
  options: PillOption[]
  /** Heading shown at the top of the menu. */
  heading?: string
  /** Optional prefix on the button, e.g. "Search". */
  prefix?: string
}>()

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const open = ref(false)
const root = ref<HTMLElement | null>(null)
const selected = computed(() => props.options.find((o) => o.value === props.modelValue) ?? props.options[0])

function onDocClick(e: MouseEvent) {
  if (open.value && root.value && !root.value.contains(e.target as Node)) open.value = false
}
onMounted(() => document.addEventListener('click', onDocClick))
onBeforeUnmount(() => document.removeEventListener('click', onDocClick))

function choose(o: PillOption) {
  if (o.disabled) return
  emit('update:modelValue', o.value)
  open.value = false
}
</script>

<template>
  <div ref="root" class="relative">
    <button
      type="button"
      @click="open = !open"
      :class="[
        'inline-flex items-center gap-1.5 rounded-lg px-2 py-1 text-xs font-medium transition-colors',
        open ? 'bg-surface-tertiary text-gray-900' : 'text-gray-600 hover:bg-surface-tertiary hover:text-gray-900',
      ]"
    >
      <slot name="icon" />
      <span v-if="prefix" class="text-gray-400 font-normal">{{ prefix }}</span>
      <span class="max-w-[9rem] truncate">{{ selected?.label }}</span>
      <svg :class="['w-3 h-3 text-gray-400 chevron-rotate', !open && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
      </svg>
    </button>

    <Transition name="pop">
      <div
        v-if="open"
        class="absolute bottom-full left-0 mb-2 w-60 origin-bottom-left rounded-xl border border-border bg-white shadow-elevated z-50 overflow-hidden"
      >
        <div v-if="heading" class="px-3 pt-2.5 pb-1 text-[10px] font-semibold uppercase tracking-wider text-gray-400">
          {{ heading }}
        </div>
        <div class="p-1">
          <button
            v-for="o in options"
            :key="o.value"
            type="button"
            :disabled="o.disabled"
            @click="choose(o)"
            :class="[
              'w-full flex items-start gap-2 rounded-lg px-2.5 py-2 text-left transition-colors',
              o.disabled ? 'opacity-45 cursor-not-allowed' : 'hover:bg-surface-secondary',
            ]"
          >
            <span class="flex-1 min-w-0">
              <span class="block text-sm text-gray-800">{{ o.label }}</span>
              <span v-if="o.description" class="block text-[11px] text-gray-400 truncate">{{ o.description }}</span>
            </span>
            <svg
              v-if="o.value === modelValue"
              class="w-4 h-4 text-primary-600 mt-0.5 shrink-0"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" />
            </svg>
          </button>
        </div>
        <slot name="footer" />
      </div>
    </Transition>
  </div>
</template>
