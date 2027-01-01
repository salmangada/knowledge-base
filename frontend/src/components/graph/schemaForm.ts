import { ref, watch } from 'vue'
import { errorMessage } from '../../stores/toast'
import type { GraphSchema } from '../../types/graph'
import { cleaned } from './schemaEdit'

/**
 * A window that edits one type or connection of a section and saves it at
 * once. id is null while closed and '' for a new one.
 */
export function useSchemaForm<T extends object>(
  props: { id: string | null; schema: GraphSchema; save: (schema: GraphSchema) => Promise<unknown> },
  close: () => void,
  start: () => T
) {
  const form = ref(start())
  const error = ref('')
  const saving = ref(false)
  const removing = ref(false) // asked to remove once; the second click does it
  watch(() => props.id, (id) => {
    if (id === null) return
    form.value = JSON.parse(JSON.stringify(start()))
    error.value = ''
    removing.value = false
  })

  /** Saves the schema after change was applied to a copy of it. */
  async function submit(change: (schema: GraphSchema) => void) {
    if (saving.value) return
    saving.value = true
    error.value = ''
    const next: GraphSchema = JSON.parse(JSON.stringify(props.schema))
    change(next)
    try {
      await props.save(cleaned(next))
      close()
    } catch (err) {
      error.value = errorMessage(err, 'Could not save')
    } finally {
      saving.value = false
    }
  }
  return { form, error, saving, removing, submit }
}
