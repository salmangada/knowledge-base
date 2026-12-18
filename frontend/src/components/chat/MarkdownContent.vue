<script setup lang="ts">
import { computed } from 'vue'
import { renderMarkdown } from './markdown'

const props = defineProps<{
  content: string
  sourceCount?: number
  streaming?: boolean
  /** Show images as links (untrusted model output that may embed tracking URLs). */
  noImages?: boolean
}>()

const emit = defineEmits<{
  cite: [n: number, el: HTMLElement]
  'cite-hover': [n: number | null, el: HTMLElement | null]
}>()

const html = computed(() => renderMarkdown(props.content, props.sourceCount ?? 0, { noImages: props.noImages }))

async function onClick(e: MouseEvent) {
  const target = e.target as HTMLElement
  const copyBtn = target.closest<HTMLElement>('[data-copy]')
  if (copyBtn) {
    const code = copyBtn.closest('.md-code')?.querySelector('code')?.textContent ?? ''
    try {
      await navigator.clipboard.writeText(code)
      const label = copyBtn.querySelector('span')
      if (label) {
        label.textContent = 'Copied'
        setTimeout(() => (label.textContent = 'Copy'), 1500)
      }
    } catch {
      // clipboard unavailable (insecure context); ignore
    }
    return
  }
  const cite = target.closest<HTMLElement>('[data-cite]')
  if (cite) emit('cite', Number(cite.dataset.cite), cite)
}

function onOver(e: MouseEvent) {
  const cite = (e.target as HTMLElement).closest<HTMLElement>('[data-cite]')
  if (cite) emit('cite-hover', Number(cite.dataset.cite), cite)
}

function onOut(e: MouseEvent) {
  const cite = (e.target as HTMLElement).closest<HTMLElement>('[data-cite]')
  if (cite) emit('cite-hover', null, null)
}
</script>

<template>
  <div
    :class="['md-body', streaming && 'md-streaming']"
    @click="onClick"
    @mouseover="onOver"
    @mouseout="onOut"
    v-html="html"
  />
</template>
