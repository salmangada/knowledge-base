<script setup lang="ts">
import { onMounted, ref, nextTick, watch } from 'vue'
import { useChatStore } from '../stores/chat'
import { useDocumentStore } from '../stores/documents'
import ChatMessage from '../components/ChatMessage.vue'

const chatStore = useChatStore()
const docStore = useDocumentStore()

const query = ref('')
const selectedKBs = ref<string[]>([])
const selectedModel = ref('')
const selectedProvider = ref('')
const messagesContainer = ref<HTMLElement | null>(null)

onMounted(async () => {
  await Promise.all([chatStore.fetchSessions(), docStore.fetchKnowledgeBases()])
  // Auto-select all KBs if available
  if (docStore.knowledgeBases && docStore.knowledgeBases.length > 0) {
    selectedKBs.value = docStore.knowledgeBases.map((kb: any) => kb.id)
  }
})

// When session changes, use its associated KB if set
watch(
  () => chatStore.currentSession,
  (session) => {
    if (session?.knowledge_base_id) {
      selectedKBs.value = [session.knowledge_base_id]
    } else if (docStore.knowledgeBases && docStore.knowledgeBases.length > 0) {
      // Fall back to all KBs
      selectedKBs.value = docStore.knowledgeBases.map((kb: any) => kb.id)
    }
  }
)

// Auto-scroll on new messages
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
  chatStore.sendMessage(q, selectedKBs.value, selectedModel.value || undefined, selectedProvider.value || undefined)
}

function handleKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    sendMessage()
  }
}
</script>

<template>
  <div class="flex h-[calc(100vh-64px)]">
    <!-- Left sidebar: Sessions -->
    <div class="w-64 bg-white border-r border-gray-200 flex flex-col">
      <div class="p-4 border-b">
        <button
          @click="createNewSession"
          class="w-full bg-blue-600 text-white py-2 px-4 rounded text-sm hover:bg-blue-700"
        >
          + New Chat
        </button>
      </div>
      <div class="flex-1 overflow-y-auto">
        <div
          v-for="session in chatStore.sessions"
          :key="session.id"
          @click="chatStore.selectSession(session)"
          :class="[
            'px-4 py-3 cursor-pointer border-b text-sm transition-colors',
            chatStore.currentSession?.id === session.id
              ? 'bg-blue-50 text-blue-700'
              : 'text-gray-700 hover:bg-gray-50',
          ]"
        >
          <div class="font-medium truncate">{{ session.title || 'New Chat' }}</div>
          <div class="text-xs text-gray-400 mt-1">
            {{ new Date(session.created_at).toLocaleDateString() }}
          </div>
        </div>
      </div>
    </div>

    <!-- Main chat area -->
    <div class="flex-1 flex flex-col">
      <!-- Config bar -->
      <div class="bg-white border-b px-4 py-2 flex items-center space-x-4 text-sm">
        <div class="flex items-center space-x-2">
          <label class="text-gray-500">KB:</label>
          <select
            v-model="selectedKBs"
            multiple
            class="border rounded px-2 py-1 text-sm min-w-[200px]"
          >
            <option v-for="kb in docStore.knowledgeBases" :key="kb.id" :value="kb.id">
              {{ kb.name }}
            </option>
          </select>
        </div>
        <div class="flex items-center space-x-2">
          <label class="text-gray-500">Provider:</label>
          <select v-model="selectedProvider" class="border rounded px-2 py-1 text-sm">
            <option value="">Auto</option>
            <option value="openai">OpenAI</option>
            <option value="claude">Claude</option>
            <option value="ollama">Ollama (Local)</option>
          </select>
        </div>
        <div class="flex items-center space-x-2">
          <label class="text-gray-500">Model:</label>
          <input
            v-model="selectedModel"
            placeholder="auto"
            class="border rounded px-2 py-1 text-sm w-40"
          />
        </div>
      </div>

      <!-- Messages -->
      <div ref="messagesContainer" class="flex-1 overflow-y-auto px-4 py-6 space-y-4">
        <div v-if="chatStore.messages.length === 0" class="text-center text-gray-400 mt-20">
          <p class="text-lg">Start a conversation</p>
          <p v-if="selectedKBs.length === 0" class="text-sm mt-2 text-orange-500">
            No knowledge base selected - responses will not include document context
          </p>
          <p v-else class="text-sm mt-2">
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

      <!-- References panel -->
      <div
        v-if="chatStore.currentReferences.length > 0"
        class="bg-gray-50 border-t px-4 py-2 max-h-32 overflow-y-auto"
      >
        <div class="text-xs font-medium text-gray-500 mb-1">Sources:</div>
        <div class="space-y-1">
          <div
            v-for="(ref, idx) in chatStore.currentReferences"
            :key="idx"
            class="text-xs text-gray-600 bg-white px-2 py-1 rounded border"
          >
            <span class="font-medium">Score: {{ ref.score.toFixed(2) }}</span>
            - {{ ref.content.slice(0, 150) }}...
          </div>
        </div>
      </div>

      <!-- Input -->
      <div class="bg-white border-t p-4">
        <div class="flex space-x-3 max-w-4xl mx-auto">
          <textarea
            v-model="query"
            @keydown="handleKeydown"
            placeholder="Ask a question..."
            rows="1"
            class="flex-1 resize-none border border-gray-300 rounded-lg px-4 py-2 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
          />
          <button
            @click="sendMessage"
            :disabled="!query.trim() || chatStore.streaming"
            class="bg-blue-600 text-white px-6 py-2 rounded-lg hover:bg-blue-700 disabled:opacity-50 disabled:cursor-not-allowed"
          >
            {{ chatStore.streaming ? 'Stop' : 'Send' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
