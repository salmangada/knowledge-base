<script setup lang="ts">
import { ref, nextTick, watch, onUnmounted } from 'vue'
import { streamResearch } from '../api/research'
import type { WebSource } from '../api/research'
import ChatMessage from '../components/ChatMessage.vue'

interface ResearchMessage {
  role: 'user' | 'assistant'
  content: string
}

const messages = ref<ResearchMessage[]>([])
const streaming = ref(false)
const thinking = ref('')
const webSources = ref<WebSource[]>([])
const query = ref('')
const selectedModel = ref('')
const selectedProvider = ref('')
const messagesContainer = ref<HTMLElement | null>(null)
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const sourcesOpen = ref(true)
const settingsOpen = ref(false)
let abortController: AbortController | null = null

const providers = [
  { value: '', label: 'Auto' },
  { value: 'openai', label: 'OpenAI' },
  { value: 'claude', label: 'Claude' },
  { value: 'ollama', label: 'Ollama' },
]

const currentProviderLabel = () => {
  return providers.find((p) => p.value === selectedProvider.value)?.label || 'Auto'
}

onUnmounted(() => {
  if (abortController) {
    abortController.abort()
    abortController = null
  }
})

watch(
  () => messages.value[messages.value.length - 1]?.content,
  async () => {
    await nextTick()
    scrollToBottom()
  }
)

function scrollToBottom() {
  if (messagesContainer.value) {
    messagesContainer.value.scrollTop = messagesContainer.value.scrollHeight
  }
}

function sendMessage() {
  if (!query.value.trim() || streaming.value) return

  const q = query.value
  query.value = ''

  messages.value.push({ role: 'user', content: q })
  messages.value.push({ role: 'assistant', content: '' })
  const assistantIdx = messages.value.length - 1

  streaming.value = true
  thinking.value = ''
  webSources.value = []

  abortController = streamResearch(
    {
      query: q,
      model: selectedModel.value || undefined,
      provider: selectedProvider.value || undefined,
    },
    {
      onStream: (content: string) => {
        thinking.value = ''
        messages.value[assistantIdx].content += content
      },
      onWebSources: (sources: WebSource[]) => {
        webSources.value = sources
      },
      onThinking: (content: string) => {
        thinking.value = content
      },
      onComplete: () => {
        streaming.value = false
        thinking.value = ''
      },
      onError: (error: string) => {
        messages.value[assistantIdx].content += `\n\n**Error:** ${error}`
        streaming.value = false
        thinking.value = ''
      },
    }
  )
}

function stopStreaming() {
  if (abortController) {
    abortController.abort()
    abortController = null
    streaming.value = false
    thinking.value = ''
  }
}

function clearMessages() {
  messages.value = []
  webSources.value = []
  thinking.value = ''
}

function handleKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    sendMessage()
  }
}

function autoResize() {
  const el = textareaRef.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = Math.min(el.scrollHeight, 200) + 'px'
}

watch(query, () => {
  nextTick(autoResize)
})
</script>

<template>
  <div class="flex h-[calc(100vh-3.5rem)]">
    <!-- Web sources sidebar (desktop) -->
    <aside
      v-if="webSources.length > 0 && sourcesOpen"
      class="hidden lg:flex w-72 bg-white border-r border-border flex-col shrink-0"
    >
      <div class="p-3 border-b border-border flex items-center justify-between">
        <h3 class="text-xs font-semibold text-gray-500 uppercase tracking-wider">
          Web Sources
          <span class="ml-1 text-primary-600">({{ webSources.length }})</span>
        </h3>
        <button @click="sourcesOpen = false" class="p-1 text-gray-400 hover:text-gray-600 rounded">
          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M11 19l-7-7 7-7m8 14l-7-7 7-7" />
          </svg>
        </button>
      </div>
      <div class="flex-1 overflow-y-auto scrollbar-thin p-2 space-y-1.5">
        <a
          v-for="(source, idx) in webSources"
          :key="idx"
          :href="source.url"
          target="_blank"
          rel="noopener noreferrer"
          class="block p-2.5 rounded-lg border border-border hover:border-primary-300 hover:shadow-sm transition-all group"
        >
          <div class="flex items-start space-x-2">
            <span class="shrink-0 w-5 h-5 rounded bg-primary-100 text-primary-700 flex items-center justify-center text-xs font-bold">
              {{ idx + 1 }}
            </span>
            <div class="min-w-0">
              <div class="text-xs font-medium text-gray-900 group-hover:text-primary-700 truncate">{{ source.title }}</div>
              <div class="text-xs text-gray-400 truncate mt-0.5">{{ source.url }}</div>
              <div class="text-xs text-gray-500 mt-1 line-clamp-2">{{ source.snippet }}</div>
            </div>
          </div>
        </a>
      </div>
    </aside>

    <!-- Collapsed sidebar re-open button -->
    <button
      v-if="webSources.length > 0 && !sourcesOpen"
      @click="sourcesOpen = true"
      class="hidden lg:flex items-center justify-center w-10 bg-white border-r border-border text-gray-400 hover:text-gray-600 hover:bg-gray-50 transition-colors shrink-0"
    >
      <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 5l7 7-7 7M5 5l7 7-7 7" />
      </svg>
    </button>

    <!-- Main area -->
    <div class="flex-1 flex flex-col min-w-0 relative">
      <!-- Messages area (scrollable, with bottom padding for floating input) -->
      <div ref="messagesContainer" class="flex-1 overflow-y-auto scrollbar-thin">
        <!-- Top bar -->
        <div class="sticky top-0 z-10 bg-white/80 backdrop-blur-lg border-b border-border px-4 py-2 flex items-center justify-between text-sm">
          <div class="flex items-center gap-3">
            <!-- Mobile sources toggle -->
            <button
              v-if="webSources.length > 0"
              @click="sourcesOpen = !sourcesOpen"
              class="lg:hidden flex items-center space-x-1 text-xs font-medium text-primary-600 bg-primary-50 px-2.5 py-1 rounded-md"
            >
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13.828 10.172a4 4 0 00-5.656 0l-4 4a4 4 0 105.656 5.656l1.102-1.101m-.758-4.899a4 4 0 005.656 0l4-4a4 4 0 00-5.656-5.656l-1.1 1.1" />
              </svg>
              <span>{{ webSources.length }} sources</span>
            </button>

            <h2 class="text-sm font-semibold text-gray-800">Research</h2>

            <!-- Settings toggle -->
            <button
              @click="settingsOpen = !settingsOpen"
              :class="[
                'hidden sm:flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium transition-colors',
                settingsOpen
                  ? 'bg-primary-50 text-primary-700'
                  : 'text-gray-500 hover:text-gray-700 hover:bg-gray-100',
              ]"
            >
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.066 2.573c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.573 1.066c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.066-2.573c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z" />
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
              </svg>
              <span>{{ currentProviderLabel() }}</span>
              <span v-if="selectedModel" class="text-gray-400">/ {{ selectedModel }}</span>
            </button>
          </div>
          <button
            v-if="messages.length > 0"
            @click="clearMessages"
            class="text-xs text-gray-400 hover:text-red-500 transition-colors"
          >
            Clear
          </button>
        </div>

        <!-- Settings panel (collapsible) -->
        <Transition name="slide-fade">
        <div v-if="settingsOpen" class="border-b border-border bg-surface-secondary px-4 py-3">
          <div class="max-w-3xl mx-auto flex flex-wrap items-center gap-3">
            <div class="flex items-center gap-2">
              <label class="text-xs font-medium text-gray-500 uppercase tracking-wider">Provider</label>
              <div class="flex rounded-lg border border-border bg-white overflow-hidden">
                <button
                  v-for="p in providers"
                  :key="p.value"
                  @click="selectedProvider = p.value"
                  :class="[
                    'px-3 py-1.5 text-xs font-medium transition-colors',
                    selectedProvider === p.value
                      ? 'bg-primary-600 text-white'
                      : 'text-gray-600 hover:bg-gray-50',
                  ]"
                >
                  {{ p.label }}
                </button>
              </div>
            </div>
            <div class="flex items-center gap-2">
              <label class="text-xs font-medium text-gray-500 uppercase tracking-wider">Model</label>
              <input
                v-model="selectedModel"
                placeholder="auto"
                class="border border-border rounded-lg px-3 py-1.5 text-xs w-36 bg-white hover:border-gray-300 outline-none focus:border-primary-500 focus:ring-1 focus:ring-primary-500/20 transition-colors"
              />
            </div>
          </div>
        </div>
        </Transition>

        <!-- Thinking indicator -->
        <Transition name="slide-fade">
        <div
          v-if="thinking"
          class="bg-primary-50/50 border-b border-primary-100 px-4 py-2 text-sm text-primary-700 flex items-center space-x-2"
        >
          <svg class="animate-spin h-3.5 w-3.5 text-primary-600" fill="none" viewBox="0 0 24 24">
            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
            <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
          </svg>
          <span class="text-xs">{{ thinking }}</span>
        </div>
        </Transition>

        <!-- Mobile sources panel (inline, collapsible) -->
        <Transition name="slide-fade">
        <div
          v-if="webSources.length > 0 && sourcesOpen"
          class="lg:hidden bg-surface-secondary border-b border-border px-4 py-3 max-h-48 overflow-y-auto scrollbar-thin"
        >
          <div class="flex flex-wrap gap-2">
            <a
              v-for="(source, idx) in webSources"
              :key="idx"
              :href="source.url"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex items-center space-x-1.5 bg-white px-2.5 py-1.5 rounded-md border border-border text-xs hover:border-primary-300 transition-colors"
            >
              <span class="shrink-0 w-4 h-4 rounded bg-primary-100 text-primary-700 flex items-center justify-center text-[10px] font-bold">
                {{ idx + 1 }}
              </span>
              <span class="text-gray-700 truncate max-w-[150px]">{{ source.title }}</span>
            </a>
          </div>
        </div>
        </Transition>

        <!-- Messages -->
        <div class="max-w-3xl mx-auto px-4 py-6 pb-48 space-y-4">
          <!-- Empty state -->
          <div v-if="messages.length === 0" class="flex flex-col items-center justify-center pt-20">
            <div class="w-14 h-14 rounded-2xl bg-gradient-to-br from-emerald-100 to-emerald-200 flex items-center justify-center mb-4">
              <svg class="w-7 h-7 text-emerald-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
              </svg>
            </div>
            <p class="text-base font-medium text-gray-900">Research anything on the web</p>
            <p class="text-sm text-gray-500 mt-1">Ask a question and get answers from web search</p>
          </div>

          <ChatMessage
            v-for="(msg, idx) in messages"
            :key="idx"
            :message="msg"
            :streaming="streaming && idx === messages.length - 1 && msg.role === 'assistant'"
          />
        </div>
      </div>

      <!-- Floating input area -->
      <div class="absolute bottom-0 left-0 right-0 z-20">
        <div class="bg-gradient-to-t from-white via-white to-white/80 px-4 sm:px-6 pb-4 pt-2">
          <div class="max-w-3xl mx-auto">
            <div class="relative flex items-end border border-border rounded-2xl bg-white shadow-card focus-within:border-primary-500 focus-within:ring-2 focus-within:ring-primary-500/20 focus-within:shadow-card-hover transition-all">
              <textarea
                ref="textareaRef"
                v-model="query"
                @keydown="handleKeydown"
                placeholder="Ask a research question..."
                rows="1"
                class="flex-1 resize-none bg-transparent px-4 py-3 text-sm outline-none min-h-[44px] max-h-[200px] scrollbar-thin"
              />
              <div class="flex items-center pr-2 pb-2 shrink-0">
                <button
                  v-if="streaming"
                  @click="stopStreaming"
                  class="p-2 bg-red-600 text-white rounded-xl hover:bg-red-700 transition-colors"
                >
                  <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
                  </svg>
                </button>
                <button
                  v-else
                  @click="sendMessage"
                  :disabled="!query.trim()"
                  class="p-2 bg-primary-600 text-white rounded-xl hover:bg-primary-700 disabled:opacity-40 disabled:cursor-not-allowed transition-colors"
                >
                  <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 12h14M12 5l7 7-7 7" />
                  </svg>
                </button>
              </div>
            </div>
            <p class="text-[11px] text-gray-400 mt-1.5 text-center">
              <kbd class="px-1 py-0.5 bg-gray-100 rounded text-[10px] font-mono">Enter</kbd> to send,
              <kbd class="px-1 py-0.5 bg-gray-100 rounded text-[10px] font-mono">Shift+Enter</kbd> for new line
            </p>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
