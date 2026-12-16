<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useSettingsStore } from '../stores/settings'
import type { SettingsUpdate } from '../api/settings'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseInput from '../components/ui/BaseInput.vue'
import BaseSelect from '../components/ui/BaseSelect.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseCard from '../components/ui/BaseCard.vue'

const store = useSettingsStore()
const saved = ref(false)

interface ProviderForm {
  api_key: string
  base_url: string
  model: string
  clearKey: boolean
}

const providers = [
  { key: 'openai', label: 'OpenAI', description: 'GPT models and embeddings', needsKey: true },
  { key: 'claude', label: 'Anthropic Claude', description: 'Claude chat models', needsKey: true },
  { key: 'deepseek', label: 'DeepSeek', description: 'DeepSeek chat models', needsKey: true },
  { key: 'ollama', label: 'Ollama', description: 'Local models, no API key', needsKey: false },
]

const form = reactive<{
  default_provider: string
  default_model: string
  providers: Record<string, ProviderForm>
}>({
  default_provider: 'auto',
  default_model: '',
  providers: Object.fromEntries(
    providers.map((p) => [p.key, { api_key: '', base_url: '', model: '', clearKey: false }])
  ),
})

onMounted(async () => {
  await store.fetch()
  hydrate()
})

function hydrate() {
  const s = store.settings
  form.default_provider = s?.default_provider || 'auto'
  form.default_model = s?.default_model || ''
  for (const p of providers) {
    const view = s?.providers?.[p.key]
    form.providers[p.key] = {
      api_key: '',
      base_url: view?.base_url || '',
      model: view?.model || '',
      clearKey: false,
    }
  }
}

async function save() {
  const payload: SettingsUpdate = {
    default_provider: form.default_provider,
    default_model: form.default_model,
    providers: {},
  }

  for (const p of providers) {
    const f = form.providers[p.key]
    payload.providers[p.key] = {
      base_url: f.base_url,
      model: f.model,
      api_key: f.clearKey ? '' : f.api_key.trim() ? f.api_key.trim() : null,
    }
  }

  await store.save(payload)
  hydrate()
  saved.value = true
  setTimeout(() => (saved.value = false), 3000)
}
</script>

<template>
  <div class="max-w-4xl mx-auto px-4 sm:px-6 py-8">
    <div class="mb-8">
      <h2 class="text-xl font-semibold text-gray-900">Model Settings</h2>
      <p class="text-sm text-gray-500 mt-1">Choose your default AI model and configure providers</p>
    </div>

    <Transition name="slide-fade">
      <div v-if="saved" class="mb-6 flex items-center gap-2 bg-emerald-50 border border-emerald-200 text-emerald-700 px-4 py-3 rounded-lg text-sm">
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" />
        </svg>
        Settings saved
      </div>
    </Transition>

    <!-- Defaults -->
    <BaseCard class="p-6 mb-6">
      <h3 class="text-sm font-semibold text-gray-900 mb-4">Defaults</h3>
      <div class="grid gap-4 sm:grid-cols-2">
        <BaseSelect
          v-model="form.default_provider"
          label="Default provider"
          :options="[
            { value: 'auto', label: 'Auto' },
            ...providers.map((p) => ({ value: p.key, label: p.label })),
          ]"
        />
        <BaseInput
          v-model="form.default_model"
          label="Default model"
          placeholder="e.g. gpt-4o-mini"
          hint="Leave blank to use the provider default"
        />
      </div>
    </BaseCard>

    <!-- Providers -->
    <div class="space-y-4">
      <BaseCard v-for="p in providers" :key="p.key" class="p-6">
        <div class="flex items-start justify-between mb-4">
          <div class="flex items-center gap-3">
            <div class="w-9 h-9 rounded-lg bg-primary-100 text-primary-700 flex items-center justify-center font-semibold text-sm">
              {{ p.label.charAt(0) }}
            </div>
            <div>
              <div class="flex items-center gap-2">
                <span class="font-medium text-sm text-gray-900">{{ p.label }}</span>
                <BaseBadge :tone="store.settings?.providers?.[p.key]?.configured ? 'success' : 'neutral'">
                  {{ store.settings?.providers?.[p.key]?.configured ? 'Configured' : 'Not configured' }}
                </BaseBadge>
              </div>
              <p class="text-xs text-gray-500 mt-0.5">{{ p.description }}</p>
            </div>
          </div>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <BaseInput
              v-if="p.needsKey"
              v-model="form.providers[p.key].api_key"
              type="password"
              :label="`API key ${store.settings?.providers?.[p.key]?.has_user_key ? '(saved)' : ''}`"
              :placeholder="store.settings?.providers?.[p.key]?.key_hint || 'Enter API key'"
              hint="Stored encrypted on the server"
            />
            <div v-else class="text-sm text-gray-500">
              Ollama doesn't require an API key.
            </div>
            <label
              v-if="p.needsKey && store.settings?.providers?.[p.key]?.has_user_key"
              class="inline-flex items-center gap-1.5 mt-2 text-xs text-gray-400 cursor-pointer select-none"
            >
              <input v-model="form.providers[p.key].clearKey" type="checkbox" class="rounded border-gray-300" />
              Remove saved key
            </label>
          </div>

          <div class="space-y-4">
            <BaseInput
              v-model="form.providers[p.key].base_url"
              label="Base URL"
              :placeholder="p.key === 'ollama' ? 'http://localhost:11434' : 'Default endpoint'"
            />
            <BaseInput v-model="form.providers[p.key].model" label="Model" placeholder="Default model" />
          </div>
        </div>
      </BaseCard>
    </div>

    <div class="mt-6 flex items-center justify-end gap-3">
      <BaseButton variant="secondary" @click="hydrate">Reset</BaseButton>
      <BaseButton :loading="store.saving" @click="save">Save settings</BaseButton>
    </div>
  </div>
</template>
