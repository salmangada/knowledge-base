import type { GraphSchema } from '../../types/graph'

/** Details that identify one thing for certain, as in internal/graph/schema.go. */
export const KEY_DETAILS = ['email', 'phone', 'domain', 'doi']

/** A label as an id: letters, digits and "_", starting with a letter, not taken yet. */
export function idFor(label: string, taken: string[], fallback: string, max: number): string {
  const plain = label
    .normalize('NFKD')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^[_0-9]+|_+$/g, '')
  const base = (plain || fallback).slice(0, max - 3)
  let id = base
  for (let i = 2; taken.includes(id); i++) id = `${base}_${i}`
  return id
}

export const typeId = (label: string, schema: GraphSchema) => idFor(label, Object.keys(schema.entity_types), 'type', 40)

export const connectionId = (label: string, schema: GraphSchema) =>
  idFor(label, Object.keys(schema.relation_types).map((id) => id.toLowerCase()), 'connection', 60).toUpperCase()

/** "Email, Start date" as ["email", "start_date"]. */
export function detailIds(text: string): string[] {
  const ids = text.split(',').map((part) => part.trim()).filter(Boolean).map((part) => idFor(part, [], 'detail', 40))
  return [...new Set(ids)]
}

/** Removes a type, and every connection that is left without one side. */
export function removeType(schema: GraphSchema, id: string) {
  delete schema.entity_types[id]
  for (const [key, r] of Object.entries(schema.relation_types)) {
    r.from = r.from.filter((t) => t !== id)
    r.to = r.to.filter((t) => t !== id)
    if (!r.from.length || !r.to.length) delete schema.relation_types[key]
  }
  if (schema.document_subject === id) schema.document_subject = ''
}

/** The schema as saved: trimmed texts, and only keys that are among the details. */
export function cleaned(schema: GraphSchema): GraphSchema {
  const out: GraphSchema = JSON.parse(JSON.stringify(schema))
  for (const t of Object.values(out.entity_types)) {
    t.label = t.label.trim()
    t.plural = t.plural?.trim()
    t.hint = t.hint?.trim()
    t.keys = (t.keys ?? []).filter((k) => t.attrs?.includes(k))
    if (t.kind === 'person' && ['merge', 'own'].includes(t.same_name)) t.same_name = 'ask'
  }
  for (const r of Object.values(out.relation_types)) {
    r.label = r.label.trim()
    r.inverse = r.inverse?.trim()
  }
  return out
}

/** Types the section's template has and the section does not. */
export const suggestedTypes = (schema: GraphSchema, template?: GraphSchema): string[] =>
  Object.keys(template?.entity_types ?? {}).filter((id) => !schema.entity_types[id])

/** Takes a type over from the template, with the connections that it makes possible. */
export function addSuggested(schema: GraphSchema, template: GraphSchema, id: string): GraphSchema {
  const entity_types = { ...schema.entity_types, [id]: template.entity_types[id] }
  const relations = Object.entries(template.relation_types).filter(([name, r]) =>
    !schema.relation_types[name] && [...r.from, ...r.to].includes(id) && [...r.from, ...r.to].every((t) => entity_types[t]))
  return { ...schema, entity_types, relation_types: { ...schema.relation_types, ...Object.fromEntries(relations) } }
}
