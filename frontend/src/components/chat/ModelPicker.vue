<script setup lang="ts">
import { computed, onMounted } from 'vue'
import PillDropdown, { type PillOption } from './PillDropdown.vue'
import { useAuthStore } from '../../stores/auth'
import { useSettingsStore } from '../../stores/settings'

const props = defineProps<{
  provider: string
  model: string
  /** Only providers with the user's own key are usable (deep research). */
  personalOnly?: boolean
}>()

const emit = defineEmits<{
  'update:provider': [value: string]
  'update:model': [value: string]
}>()

const PROVIDERS = [
  { value: 'openai', label: 'OpenAI' },
  { value: 'claude', label: 'Claude' },
  { value: 'gemini', label: 'Gemini' },
  { value: 'deepseek', label: 'DeepSeek' },
  { value: 'ollama', label: 'Ollama' },
]

const auth = useAuthStore()
const settingsStore = useSettingsStore()

onMounted(() => {
  // Settings tell us which providers have keys and their default models.
  if (auth.isAuthenticated && !settingsStore.settings && !settingsStore.loading) {
    settingsStore.fetch()
  }
})

const options = computed<PillOption[]>(() => {
  const s = settingsStore.settings
  const anyPersonal = !!s && Object.values(s.providers ?? {}).some((v) => v.personal)
  const auto: PillOption = props.personalOnly
    ? { value: '', label: 'Auto', description: 'Your default personal key', disabled: !!s && !anyPersonal }
    : {
        value: '',
        label: 'Auto',
        description: s?.default_provider && s.default_provider !== 'auto' ? `Default: ${s.default_provider}` : 'First configured provider',
      }
  return [
    auto,
    ...PROVIDERS.map((p) => {
      const view = s?.providers?.[p.value]
      const configured = view ? view.configured : true
      if (props.personalOnly && view && !view.personal) {
        return { value: p.value, label: p.label, description: 'Add your API key in Settings', disabled: true }
      }
      return {
        value: p.value,
        label: p.label,
        description: !configured ? 'Not configured — add a key in Settings' : view?.model || undefined,
        disabled: !configured,
      }
    }),
  ]
})

const providerValue = computed({
  get: () => props.provider,
  set: (v: string) => {
    emit('update:provider', v)
    emit('update:model', '')
  },
})

const modelPlaceholder = computed(() => {
  const view = settingsStore.settings?.providers?.[props.provider]
  return view?.model ? `Default: ${view.model}` : 'Provider default'
})
</script>

<template>
  <PillDropdown v-model="providerValue" :options="options" heading="Model provider">
    <template #icon>
      <svg class="w-3.5 h-3.5 text-primary-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9.75 3.104v5.714a2.25 2.25 0 01-.659 1.591L5 14.5M9.75 3.104c-.251.023-.501.05-.75.082m.75-.082a24.301 24.301 0 014.5 0m0 0v5.714c0 .597.237 1.17.659 1.591L19.8 15.3M14.25 3.104c.251.023.501.05.75.082M19.8 15.3l-1.57.393A9.065 9.065 0 0112 15a9.065 9.065 0 00-6.23-.693L5 14.5m14.8.8l1.402 1.402c1.232 1.232.65 3.318-1.067 3.611A48.309 48.309 0 0112 21c-2.773 0-5.491-.235-8.135-.687-1.718-.293-2.3-2.379-1.067-3.61L5 14.5" />
      </svg>
    </template>
    <template #footer>
      <div v-if="provider" class="border-t border-border px-3 py-2.5 bg-surface-secondary">
        <label class="block text-[10px] font-semibold uppercase tracking-wider text-gray-400 mb-1">Model override</label>
        <input
          :value="model"
          @input="emit('update:model', ($event.target as HTMLInputElement).value)"
          @click.stop
          :placeholder="modelPlaceholder"
          class="w-full rounded-lg border border-border bg-white px-2.5 py-1.5 text-xs outline-none focus:border-primary-500 focus:ring-2 focus:ring-primary-500/20"
        />
      </div>
    </template>
  </PillDropdown>
  <span v-if="model" class="text-[11px] text-gray-400 font-mono truncate max-w-[8rem]" :title="model">{{ model }}</span>
</template>
