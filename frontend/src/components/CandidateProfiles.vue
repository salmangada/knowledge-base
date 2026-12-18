<script setup lang="ts">
import { ref } from 'vue'
import type { ResumeProfile } from '../types'

defineProps<{ profiles: ResumeProfile[] }>()

const expanded = ref<string | null>(null)

function list(val: unknown): any[] {
  if (Array.isArray(val)) return val
  if (typeof val === 'string') {
    try {
      const parsed = JSON.parse(val)
      return Array.isArray(parsed) ? parsed : []
    } catch {
      return []
    }
  }
  return []
}

function initials(name: string) {
  return (name || '?')
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0]!.toUpperCase())
    .join('')
}
</script>

<template>
  <section>
    <div class="mb-2 flex items-center justify-between">
      <h3 class="text-xs font-semibold uppercase tracking-wider text-gray-500">Candidates · {{ profiles.length }}</h3>
    </div>
    <div class="grid gap-3 md:grid-cols-2">
      <article
        v-for="(p, i) in profiles"
        :key="p.id"
        :style="{ animationDelay: `${Math.min(i, 8) * 40}ms` }"
        :class="[
          'animate-source-in rounded-xl border bg-white transition-all',
          expanded === p.id ? 'border-primary-200 shadow-card-hover md:col-span-2' : 'border-border hover:border-gray-300',
        ]"
      >
        <button type="button" class="flex w-full items-center gap-3 p-4 text-left" @click="expanded = expanded === p.id ? null : p.id">
          <span class="w-10 h-10 shrink-0 rounded-full bg-gradient-to-br from-amber-300 to-amber-500 text-white flex items-center justify-center text-sm font-semibold">
            {{ initials(p.candidate_name) }}
          </span>
          <span class="min-w-0 flex-1">
            <span class="block truncate text-sm font-semibold text-gray-900">{{ p.candidate_name || 'Unknown candidate' }}</span>
            <span class="block truncate text-xs text-gray-500">
              {{ list(p.experience)[0]?.role || p.email || 'No role listed' }}
              <template v-if="list(p.experience)[0]?.company"> · {{ list(p.experience)[0].company }}</template>
            </span>
          </span>
          <span class="hidden sm:flex shrink-0 gap-1">
            <span class="rounded-full bg-surface-tertiary px-2 py-0.5 text-[11px] text-gray-600">{{ list(p.skills).length }} skills</span>
            <span class="rounded-full bg-surface-tertiary px-2 py-0.5 text-[11px] text-gray-600">{{ list(p.experience).length }} roles</span>
          </span>
          <svg :class="['w-4 h-4 shrink-0 text-gray-400 chevron-rotate', expanded === p.id && 'open']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
          </svg>
        </button>

        <Transition name="slide-fade">
          <div v-if="expanded === p.id" class="grid gap-5 border-t border-border px-4 py-4 md:grid-cols-2">
            <div class="space-y-4">
              <p v-if="p.summary" class="text-sm leading-relaxed text-gray-600">{{ p.summary }}</p>
              <div v-if="p.email || p.phone" class="flex flex-wrap gap-2 text-xs text-gray-600">
                <span v-if="p.email" class="rounded-lg bg-surface-secondary px-2 py-1">✉ {{ p.email }}</span>
                <span v-if="p.phone" class="rounded-lg bg-surface-secondary px-2 py-1">☎ {{ p.phone }}</span>
              </div>
              <div v-if="list(p.skills).length">
                <h4 class="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-gray-400">Skills</h4>
                <div class="flex flex-wrap gap-1">
                  <span v-for="s in list(p.skills)" :key="s" class="rounded-full bg-primary-50 px-2 py-0.5 text-xs text-primary-700">{{ s }}</span>
                </div>
              </div>
              <div v-if="list(p.certifications).length">
                <h4 class="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-gray-400">Certifications</h4>
                <div class="flex flex-wrap gap-1">
                  <span v-for="c in list(p.certifications)" :key="c" class="rounded-full bg-emerald-50 px-2 py-0.5 text-xs text-emerald-700">{{ c }}</span>
                </div>
              </div>
            </div>
            <div class="space-y-4">
              <div v-if="list(p.experience).length">
                <h4 class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-gray-400">Experience</h4>
                <ol class="space-y-3 border-l-2 border-primary-100 pl-4">
                  <li v-for="(e, idx) in list(p.experience)" :key="idx" class="relative">
                    <span class="absolute -left-[21px] top-1.5 h-2 w-2 rounded-full bg-primary-500 ring-4 ring-white" />
                    <p class="text-sm font-medium text-gray-900">{{ e.role }}</p>
                    <p class="text-xs text-gray-500">{{ e.company }}<template v-if="e.duration"> · {{ e.duration }}</template></p>
                  </li>
                </ol>
              </div>
              <div v-if="list(p.education).length">
                <h4 class="mb-2 text-[11px] font-semibold uppercase tracking-wider text-gray-400">Education</h4>
                <ul class="space-y-1.5">
                  <li v-for="(e, idx) in list(p.education)" :key="idx" class="text-sm">
                    <span class="font-medium text-gray-900">{{ e.degree }}</span>
                    <span class="text-gray-500"> — {{ e.institution }}</span>
                    <span v-if="e.year" class="text-xs text-gray-400"> ({{ e.year }})</span>
                  </li>
                </ul>
              </div>
            </div>
          </div>
        </Transition>
      </article>
    </div>
  </section>
</template>
