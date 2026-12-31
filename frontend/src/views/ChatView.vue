<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useChatStore } from '../stores/chat'
import { useDocumentStore } from '../stores/documents'
import ChatWorkspace from '../components/chat/ChatWorkspace.vue'
import DocumentDrawer from '../components/DocumentDrawer.vue'
import KBSelector from '../components/KBSelector.vue'
import SetupChecklist from '../components/SetupChecklist.vue'
import { firstMissing, NEED_MESSAGES, setupItems, type Need } from '../components/setup'
import { useAuthStore } from '../stores/auth'
import { useSettingsStore } from '../stores/settings'
import { errorMessage, useToastStore } from '../stores/toast'
import { getDocument } from '../api/documents'
import type { CitedPassage } from '../components/citation'
import type { ChatSource, Rating, UIMessage } from '../components/chat/types'
import type { Document } from '../types'

const chatStore = useChatStore()
const docStore = useDocumentStore()
const route = useRoute()
const auth = useAuthStore()
const settingsStore = useSettingsStore()
const toast = useToastStore()

const selectedKBs = ref<string[]>([])
const provider = ref('')
const model = ref('')

const kbNames = computed(() =>
  docStore.knowledgeBases.filter((kb) => selectedKBs.value.includes(kb.id)).map((kb) => kb.name)
)

const suggestions = [
  'Summarize the key points across my documents',
  'What are the main topics covered?',
  'List any dates, deadlines or numbers mentioned',
]

function selectAllKBs() {
  selectedKBs.value = docStore.knowledgeBases.map((kb) => kb.id)
}

onMounted(async () => {
  if (auth.isAuthenticated) void settingsStore.fetch()
  await Promise.all([chatStore.fetchSessions(), docStore.fetchKnowledgeBases()])
  const kbParam = typeof route.query.kb === 'string' ? route.query.kb : ''
  if (docStore.knowledgeBases.some((kb) => kb.id === kbParam)) {
    selectedKBs.value = [kbParam]
  } else if (docStore.knowledgeBases.some((kb) => kb.id === chatStore.currentSession?.knowledge_base_id)) {
    // Only a KB that still exists: the server rejects unknown ids.
    selectedKBs.value = [chatStore.currentSession!.knowledge_base_id!]
  } else {
    selectAllKBs()
  }
})

watch(
  () => chatStore.currentSession?.id,
  () => {
    const kbId = chatStore.currentSession?.knowledge_base_id
    if (kbId && docStore.knowledgeBases.some((kb) => kb.id === kbId)) selectedKBs.value = [kbId]
  }
)

async function send(text: string) {
  if (!chatStore.currentSession) {
    await chatStore.createSession('New Chat', selectedKBs.value[0])
  }
  chatStore.sendMessage(text, selectedKBs.value, model.value || undefined, provider.value || undefined)
}

function askAgain(text: string) {
  chatStore.askAgain(text, selectedKBs.value, model.value || undefined, provider.value || undefined)
}

async function rate(message: UIMessage, rating: Rating | undefined, reason?: string) {
  try {
    await chatStore.rate(message, rating, reason)
  } catch (err) {
    toast.error('Could not save your rating', errorMessage(err))
  }
}

function select(id: string) {
  const session = chatStore.sessions.find((s) => s.id === id)
  if (session) chatStore.selectSession(session)
}

// The document opened from a citation.
const opened = ref<{ document: Document; cited?: CitedPassage } | null>(null)
let openRequest = 0

async function openSource(source: ChatSource) {
  if (!source.documentId) return
  const request = ++openRequest
  try {
    const { data } = await getDocument(source.documentId)
    if (request === openRequest) opened.value = { document: data, cited: source.cited }
  } catch (err: any) {
    if (request !== openRequest) return
    if (err.response?.status === 404) toast.error('This document was deleted', source.title)
    else toast.error('Could not open the document', source.title)
  }
}

const needs: Need[] = ['embedding', 'model']
const checklist = computed(() => setupItems(settingsStore.readiness, needs))
const setupMissing = computed(() => checklist.value.some((i) => !i.done))

const blockedReason = computed(() => {
  const missing = firstMissing(settingsStore.readiness, needs)
  if (missing) return NEED_MESSAGES[missing]
  if (chatStore.busy && !chatStore.streaming) return 'Another chat is still answering…'
  return undefined
})
</script>

<template>
  <div>
    <ChatWorkspace
      heading="Chats"
      :sessions="chatStore.sessions"
      :current-id="chatStore.currentSession?.id"
      :title="chatStore.currentSession?.title"
      :messages="chatStore.messages"
      :streaming="chatStore.streaming"
      :loading="chatStore.loadingMessages"
      :blocked-reason="blockedReason"
      placeholder="Ask your knowledge base…"
      v-model:provider="provider"
      v-model:model="model"
      @new="chatStore.startNewChat()"
      @select="select"
      @rename="chatStore.renameSession"
      @delete="chatStore.deleteSessionById"
      @send="send"
      @stop="chatStore.stopStreaming()"
      replaceable
      @open-source="openSource"
      @ask-again="askAgain"
      @rate="rate"
    >
      <template #header-extra>
        <span
          v-if="kbNames.length"
          class="hidden md:inline-flex items-center gap-1.5 rounded-full bg-primary-50 px-2.5 py-1 text-[11px] font-medium text-primary-700 max-w-xs truncate"
          :title="kbNames.join(', ')"
        >
          <span class="w-1.5 h-1.5 rounded-full bg-primary-500" />
          {{ kbNames.length === 1 ? kbNames[0] : `${kbNames.length} knowledge bases` }}
        </span>
      </template>

      <template #tools>
        <KBSelector v-model="selectedKBs" :knowledge-bases="docStore.knowledgeBases" compact />
      </template>

      <template #empty="{ ask }">
        <div v-if="setupMissing" class="pt-10 sm:pt-16">
          <SetupChecklist title="Finish setup to start chatting" :items="checklist" />
        </div>
        <div v-else class="pt-10 sm:pt-16 text-center animate-msg-in">
          <div class="mx-auto mb-5 w-14 h-14 rounded-2xl bg-gradient-to-br from-primary-500 to-primary-700 text-white flex items-center justify-center shadow-elevated">
            <svg class="w-7 h-7" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.6" d="M8.625 12a.375.375 0 11-.75 0 .375.375 0 01.75 0zm4.125 0a.375.375 0 11-.75 0 .375.375 0 01.75 0zm4.125 0a.375.375 0 11-.75 0 .375.375 0 01.75 0zM2.25 12.76c0 1.6 1.123 2.994 2.707 3.227 1.087.16 2.185.283 3.293.369V21l4.184-4.183a1.14 1.14 0 01.778-.332 48.294 48.294 0 005.83-.498c1.585-.233 2.708-1.626 2.708-3.228V6.741c0-1.602-1.123-2.995-2.707-3.228A48.394 48.394 0 0012 3c-2.392 0-4.744.175-7.043.513C3.373 3.746 2.25 5.14 2.25 6.741v6.018z" />
            </svg>
          </div>
          <h2 class="text-xl font-semibold text-gray-900">Ask your knowledge base</h2>
          <p class="mt-1.5 text-sm text-gray-500">
            <template v-if="selectedKBs.length === 0">
              Pick a knowledge base in the input bar below to get started.
            </template>
            <template v-else>
              Answers cite the passages they come from — hover a <span class="inline-flex items-center justify-center w-4 h-4 rounded-full bg-primary-100 text-primary-800 text-[10px] font-semibold align-middle">1</span> to preview it, click it to open the document there.
            </template>
          </p>
          <div v-if="selectedKBs.length > 0" class="mt-8 grid gap-2 sm:grid-cols-3 text-left">
            <button
              v-for="(s, i) in suggestions"
              :key="s"
              type="button"
              @click="ask(s)"
              :style="{ animationDelay: `${120 + i * 70}ms` }"
              class="animate-source-in rounded-xl border border-border bg-white p-3 text-sm text-gray-700 hover:border-primary-300 hover:shadow-card-hover hover-lift"
            >
              {{ s }}
            </button>
          </div>
        </div>
      </template>
    </ChatWorkspace>

    <DocumentDrawer :document="opened?.document ?? null" :cited="opened?.cited" @close="opened = null" />
  </div>
</template>
