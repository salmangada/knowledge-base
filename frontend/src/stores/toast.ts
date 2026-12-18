import { defineStore } from 'pinia'
import { ref } from 'vue'

export interface Toast {
  id: number
  tone: 'success' | 'error' | 'info'
  title: string
  body?: string
}

let seq = 0

export const useToastStore = defineStore('toast', () => {
  const toasts = ref<Toast[]>([])

  function dismiss(id: number) {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }

  function push(tone: Toast['tone'], title: string, body?: string, ms = 3500) {
    const id = ++seq
    toasts.value.push({ id, tone, title, body })
    setTimeout(() => dismiss(id), ms)
  }

  return {
    toasts,
    dismiss,
    success: (title: string, body?: string) => push('success', title, body),
    error: (title: string, body?: string) => push('error', title, body, 6000),
    info: (title: string, body?: string) => push('info', title, body),
  }
})

/** Pulls a readable message out of an axios error. */
export function errorMessage(err: any, fallback = 'Something went wrong'): string {
  return err?.response?.data?.error || err?.message || fallback
}
