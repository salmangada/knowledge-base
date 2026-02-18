<script setup lang="ts">
import { onMounted, onUnmounted, ref, nextTick, watch } from 'vue'
import { useChatStore } from '../stores/chat'
import { useDocumentStore } from '../stores/documents'
import ChatMessage from '../components/ChatMessage.vue'
import KBSelector from '../components/KBSelector.vue'

const chatStore = useChatStore()
const docStore = useDocumentStore()

const query = ref('')
const selectedKBs = ref<string[]>([])
const selectedModel = ref('')
const selectedProvider = ref('')
const messagesContainer = ref<HTMLElement | null>(null)
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const sidebarOpen = ref(false)
const settingsOpen = ref(false)

// Rename state
const renamingSessionId = ref<string | null>(null)
const renameInput = ref('')

const providers = [
  { value: '', label: 'Auto' },
  { value: 'openai', label: 'OpenAI' },
  { value: 'claude', label: 'Claude' },
  { value: 'ollama', label: 'Ollama' },
]

const currentProviderLabel = () => {
  return providers.find((p) => p.value === selectedProvider.value)?.label || 'Auto'
}

onMounted(async () => {
  await Promise.all([chatStore.fetchSessions(), docStore.fetchKnowledgeBases()])
  if (docStore.knowledgeBases && docStore.knowledgeBases.length > 0) {
    selectedKBs.value = docStore.knowledgeBases.map((kb: any) => kb.id)
  }
})

onUnmounted(() => {
  chatStore.stopStreaming()
})

watch(
  () => chatStore.currentSession,
  (session) => {
    if (session?.knowledge_base_id) {
      selectedKBs.value = [session.knowledge_base_id]
    } else if (docStore.knowledgeBases && docStore.knowledgeBases.length > 0) {
      selectedKBs.value = docStore.knowledgeBases.map((kb: any) => kb.id)
    }
  }
)

watch(
  () => chatStore.messages.length,
  async () => {
    await nextTick()
    scrollToBottom()
  }
)

watch(
  () => chatStore.messages[chatStore.messages.length - 1]?.content,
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

async function createNewSession() {
  await chatStore.createSession('New Chat', selectedKBs.value[0])
}

async function sendMessage() {
  if (!query.value.trim() || chatStore.streaming) return
  if (!chatStore.currentSession) {
    await createNewSession()
  }

  const q = query.value
  query.value = ''
  // Reset textarea height
  if (textareaRef.value) {
    textareaRef.value.style.height = 'auto'
  }
  chatStore.sendMessage(q, selectedKBs.value, selectedModel.value || undefined, selectedProvider.value || undefined)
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

function startRename(session: any) {
  renamingSessionId.value = session.id
  renameInput.value = session.title || ''
}

async function submitRename() {
  if (renamingSessionId.value && renameInput.value.trim()) {
    await chatStore.renameSession(renamingSessionId.value, renameInput.value.trim())
  }
  renamingSessionId.value = null
}

function cancelRename() {
  renamingSessionId.value = null
}

function handleRenameKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter') {
    e.preventDefault()
    submitRename()
  } else if (e.key === 'Escape') {
    cancelRename()
  }
}
</script>

<template>
  <div class="flex h-[calc(100vh-3.5rem)]">
    <!-- Mobile sidebar backdrop -->
    <Transition name="fade">
      <div
        v-if="sidebarOpen"
        @click="sidebarOpen = false"
        class="lg:hidden fixed inset-0 bg-black/20 backdrop-blur-sm z-40"
      />
    </Transition>

    <!-- Sessions sidebar -->
    <aside
      :class="[
        'w-64 bg-white border-r border-border flex flex-col shrink-0',
        'fixed inset-y-0 left-0 z-50 pt-14 lg:pt-0 lg:relative lg:z-auto',
        'transition-transform duration-300',
        sidebarOpen ? 'translate-x-0' : '-translate-x-full lg:translate-x-0',
      ]"
    >
      <div class="p-3 border-b border-border">
        <button
          @click="createNewSession"
          class="w-full flex items-center justify-center space-x-2 bg-primary-600 text-white py-2 px-4 rounded-lg text-sm font-medium hover:bg-primary-700 transition-colors"
        >
          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4v16m8-8H4" />
          </svg>
          <span>New Chat</span>
        </button>
      </div>
      <div class="flex-1 overflow-y-auto scrollbar-thin">
        <div
          v-for="session in chatStore.sessions"
          :key="session.id"
          @click="chatStore.selectSession(session); sidebarOpen = false"
          :class="[
            'px-3 py-2.5 mx-2 my-0.5 cursor-pointer rounded-lg text-sm transition-colors group relative',
            chatStore.currentSession?.id === session.id
              ? 'bg-primary-50 text-primary-700'
              : 'text-gray-600 hover:bg-gray-50',
          ]"
        >
          <!-- Rename mode -->
          <div v-if="renamingSessionId === session.id" @click.stop>
            <input
              v-model="renameInput"
              @keydown="handleRenameKeydown"
              @blur="submitRename"
              class="w-full px-2 py-1 text-sm border border-primary-300 rounded-md bg-white outline-none focus:ring-1 focus:ring-primary-500"
              autofocus
            />
          </div>
          <!-- Normal mode -->
          <template v-else>
            <div class="font-medium truncate pr-12">{{ session.title || 'New Chat' }}</div>
            <div class="text-xs mt-0.5" :class="chatStore.currentSession?.id === session.id ? 'text-primary-400' : 'text-gray-400'">
              {{ new Date(session.created_at).toLocaleDateString() }}
            </div>
            <!-- Action buttons -->
            <div class="absolute right-2 top-1/2 -translate-y-1/2 hidden group-hover:flex items-center space-x-0.5">
              <button
                @click.stop="startRename(session)"
                class="p-1 text-gray-400 hover:text-gray-600 rounded"
                title="Rename"
              >
                <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M11 5H6a2 2 0 00-2 2v11a2 2 0 002 2h11a2 2 0 002-2v-5m-1.414-9.414a2 2 0 112.828 2.828L11.828 15H9v-2.828l8.586-8.586z" />
                </svg>
              </button>
              <button
                @click.stop="chatStore.deleteSessionById(session.id)"
                class="p-1 text-gray-400 hover:text-red-500 rounded"
                title="Delete"
              >
                <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
                </svg>
              </button>
            </div>
          </template>
        </div>
      </div>
    </aside>

    <!-- Main chat area -->
    <div class="flex-1 flex flex-col min-w-0 relative">
      <!-- Messages area (full height, padding at bottom for floating input) -->
      <div ref="messagesContainer" class="flex-1 overflow-y-auto scrollbar-thin">
        <!-- Top bar: KB selector + settings toggle -->
        <div class="sticky top-0 z-10 bg-white/80 backdrop-blur-lg border-b border-border px-4 py-2 flex items-center gap-3 text-sm">
          <button
            @click="sidebarOpen = true"
            class="lg:hidden p-1.5 rounded-md text-gray-500 hover:text-gray-700 hover:bg-gray-100"
          >
            <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h8m-8 6h16" />
            </svg>
          </button>

          <KBSelector v-model="selectedKBs" :knowledge-bases="docStore.knowledgeBases" />

          <div class="ml-auto flex items-center gap-2">
            <!-- Model/Provider toggle button -->
            <button
              @click="settingsOpen = !settingsOpen"
              :class="[
                'flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium transition-colors',
                settingsOpen
                  ? 'bg-primary-50 text-primary-700'
                  : 'text-gray-500 hover:text-gray-700 hover:bg-gray-100',
              ]"
            >
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.066 2.573c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.573 1.066c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.066-2.573c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z" />
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
              </svg>
              <span class="hidden sm:inline">{{ currentProviderLabel() }}</span>
              <span v-if="selectedModel" class="hidden sm:inline text-gray-400">/ {{ selectedModel }}</span>
            </button>
          </div>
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

        <div class="max-w-3xl mx-auto px-4 py-6 pb-48 space-y-4">
          <!-- Loading messages -->
          <div v-if="chatStore.loadingMessages" class="flex flex-col items-center justify-center pt-20">
            <svg class="animate-spin h-6 w-6 text-primary-600 mb-3" fill="none" viewBox="0 0 24 24">
              <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
              <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
            </svg>
            <p class="text-sm text-gray-500">Loading messages...</p>
          </div>

          <!-- Empty state -->
          <div v-else-if="chatStore.messages.length === 0" class="flex flex-col items-center justify-center pt-20">
            <div class="w-14 h-14 rounded-2xl bg-gradient-to-br from-primary-100 to-primary-200 flex items-center justify-center mb-4">
              <svg class="w-7 h-7 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M8 12h.01M12 12h.01M16 12h.01M21 12c0 4.418-4.03 8-9 8a9.863 9.863 0 01-4.255-.949L3 20l1.395-3.72C3.512 15.042 3 13.574 3 12c0-4.418 4.03-8 9-8s9 3.582 9 8z" />
              </svg>
            </div>
            <p class="text-base font-medium text-gray-900">Start a conversation</p>
            <p v-if="selectedKBs.length === 0" class="text-sm mt-1 text-amber-600">
              No knowledge base selected
            </p>
            <p v-else class="text-sm mt-1 text-gray-500">
              {{ selectedKBs.length }} knowledge base(s) selected
            </p>
          </div>

          <ChatMessage
            v-for="(msg, idx) in chatStore.messages"
            :key="idx"
            :message="msg"
            :streaming="chatStore.streaming && idx === chatStore.messages.length - 1 && msg.role === 'assistant'"
          />
        </div>
      </div>

      <!-- Floating input area -->
      <div class="absolute bottom-0 left-0 right-0 z-20">
        <!-- References (inline above input) -->
        <Transition name="slide-fade">
        <div
          v-if="chatStore.currentReferences.length > 0"
          class="max-w-3xl mx-auto px-4 sm:px-6 mb-1"
        >
          <div class="bg-white/90 backdrop-blur-sm rounded-xl border border-border shadow-card px-3 py-2 max-h-28 overflow-y-auto scrollbar-thin">
            <div class="text-[10px] font-semibold text-gray-400 uppercase tracking-wider mb-1">Sources</div>
            <div class="flex flex-wrap gap-1">
              <div
                v-for="(ref, idx) in chatStore.currentReferences"
                :key="idx"
                class="text-[11px] text-gray-600 bg-surface-secondary px-2 py-1 rounded-md border border-border"
              >
                <span class="font-medium text-primary-600">{{ ref.score.toFixed(2) }}</span>
                <span class="mx-1 text-gray-300">|</span>
                {{ ref.content.slice(0, 80) }}...
              </div>
            </div>
          </div>
        </div>
        </Transition>

        <!-- Input -->
        <div class="bg-gradient-to-t from-white via-white to-white/80 px-4 sm:px-6 pb-4 pt-2">
          <div class="max-w-3xl mx-auto">
            <div class="relative flex items-end border border-border rounded-2xl bg-white shadow-card focus-within:border-primary-500 focus-within:ring-2 focus-within:ring-primary-500/20 focus-within:shadow-card-hover transition-all">
              <textarea
                ref="textareaRef"
                v-model="query"
                @keydown="handleKeydown"
                placeholder="Ask a question..."
                rows="1"
                class="flex-1 resize-none bg-transparent px-4 py-3 text-sm outline-none min-h-[44px] max-h-[200px] scrollbar-thin"
              />
              <div class="flex items-center pr-2 pb-2 shrink-0">
                <button
                  v-if="chatStore.streaming"
                  @click="chatStore.stopStreaming()"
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
