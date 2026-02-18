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
  <div :class="['flex gap-3', isUser ? 'flex-row-reverse' : 'flex-row']">
    <!-- Avatar -->
    <div
      :class="[
        'shrink-0 w-7 h-7 rounded-lg flex items-center justify-center text-xs font-bold mt-0.5',
        isUser
          ? 'bg-primary-600 text-white'
          : 'bg-gradient-to-br from-gray-100 to-gray-200 text-gray-600',
      ]"
    >
      <template v-if="isUser">U</template>
      <template v-else>
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9.75 17L9 20l-1 1h8l-1-1-.75-3M3 13h18M5 17h14a2 2 0 002-2V5a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z" />
        </svg>
      </template>
    </div>

    <!-- Message body -->
    <div :class="['max-w-[85%] sm:max-w-[75%] min-w-0', isUser ? 'text-right' : '']">
      <div class="text-xs font-medium mb-1 text-gray-500">
        {{ isUser ? 'You' : 'Assistant' }}
      </div>
      <div
        :class="[
          'rounded-xl px-4 py-3 text-sm',
          isUser
            ? 'bg-primary-600 text-white rounded-tr-sm'
            : 'bg-white border border-border shadow-card text-gray-800 rounded-tl-sm',
        ]"
      >
        <div v-if="isUser" class="whitespace-pre-wrap">{{ message.content }}</div>
        <div
          v-else
          class="prose prose-sm max-w-none"
          v-html="renderedContent"
        />
        <!-- Streaming indicator -->
        <div v-if="streaming" class="mt-1.5 flex items-center space-x-1">
          <span class="w-1.5 h-1.5 rounded-full bg-gray-400 animate-bounce" style="animation-delay: 0ms" />
          <span class="w-1.5 h-1.5 rounded-full bg-gray-400 animate-bounce" style="animation-delay: 150ms" />
          <span class="w-1.5 h-1.5 rounded-full bg-gray-400 animate-bounce" style="animation-delay: 300ms" />
        </div>
      </div>
    </div>
  </div>
</template>
