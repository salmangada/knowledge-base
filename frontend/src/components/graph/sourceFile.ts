import { ref } from 'vue'
import { getDocument } from '../../api/documents'
import { errorMessage, useToastStore } from '../../stores/toast'
import type { Document } from '../../types'
import type { Evidence } from '../../types/graph'
import type { CitedPassage } from '../citation'

/** The file opened beside the page, at the sentence that was clicked. */
export function useSourceFile() {
  const toast = useToastStore()
  const opened = ref<{ document: Document; cited?: CitedPassage } | null>(null)
  let request = 0

  async function open(documentId: string, cited?: CitedPassage) {
    const mine = ++request
    try {
      const { data } = await getDocument(documentId)
      if (mine === request) opened.value = { document: data, cited }
    } catch (err) {
      toast.error('Could not open the file', errorMessage(err))
    }
  }
  const openSource = (s: Evidence) =>
    open(s.document_id, { chunkId: s.chunk_id, chunkIndex: s.chunk_index, page: s.page, text: s.quote, quote: s.quote })
  return { opened, open, openSource }
}
