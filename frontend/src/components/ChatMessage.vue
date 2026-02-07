<script setup lang="ts">
import { computed } from 'vue'
import { marked } from 'marked'

const props = defineProps<{
  message: {
    role: 'user' | 'assistant'
    content: string
    references?: any[]
  }
  streaming?: boolean
}>()

const renderedContent = computed(() => {
  if (!props.message.content) return ''
  try {
    return marked(props.message.content, { breaks: true })
  } catch {
    return props.message.content
  }
})

const isUser = computed(() => props.message.role === 'user')
</script>

<template>
  <div :class="['flex', isUser ? 'justify-end' : 'justify-start']">
    <div
      :class="[
        'max-w-[80%] rounded-lg px-4 py-3',
        isUser
          ? 'bg-blue-600 text-white'
          : 'bg-white border border-gray-200 text-gray-800',
      ]"
    >
      <div class="text-xs font-medium mb-1 opacity-70">
        {{ isUser ? 'You' : 'Assistant' }}
      </div>
      <div
        v-if="isUser"
        class="text-sm whitespace-pre-wrap"
      >
        {{ message.content }}
      </div>
      <div
        v-else
        class="text-sm prose prose-sm max-w-none"
        v-html="renderedContent"
      />
      <div v-if="streaming" class="mt-1">
        <span class="inline-block w-2 h-4 bg-gray-400 animate-pulse" />
      </div>
    </div>
  </div>
</template>
