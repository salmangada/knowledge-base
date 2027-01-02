import type { EntitySummary, GraphSchema, NamedThing, SearchForm } from '../../types/graph'

/** Questions to start from, made of names the section has. */
export function exampleQuestions(schema: GraphSchema, main: EntitySummary[], others: EntitySummary[]): string[] {
  const type = schema.entity_types[schema.document_subject ?? '']
  const out: string[] = []
  if (type && others.length) out.push(`${type.plural || type.label} with ${others.slice(0, 2).map((t) => t.name).join(' and ')}`)
  if (main.length > 1) out.push(`How are ${main[0].name} and ${main[1].name} connected?`)
  if (main.length > 1 && main[0].kind === 'person') out.push('Who worked together, and for how long?')
  if (main.length) out.push(`Who is similar to ${main[0].name}?`)
  return main.length && main[0].kind !== 'person' ? out.map((q) => q.replace(/^Who is/, 'What is')) : out
}

/** What a form looks for, in front of its filters. */
export function formTitle(form: SearchForm, schema: GraphSchema | undefined): string {
  switch (form.action) {
    case 'together':
      return 'Who'
    case 'similar':
      return 'Similar to'
    case 'path':
      return 'The way between'
    case 'shared':
      return 'In more than one section'
  }
  const type = schema?.entity_types[form.type ?? '']
  return type?.plural || type?.label || 'Everything'
}

/** The form with another meaning chosen for a name. */
export function choose(form: SearchForm, name: NamedThing, id: string): SearchForm {
  const change = <T extends NamedThing>(n: T): T => ((n as NamedThing) === name ? { ...n, ids: [id] } : n)
  return { ...form, conditions: form.conditions?.map(change), about: form.about?.map(change) }
}

export function withoutCondition(form: SearchForm, index: number): SearchForm {
  return { ...form, conditions: form.conditions?.filter((_, i) => i !== index) }
}

/** The form with one more name; how it is connected is left open. */
export function withName(form: SearchForm, name: string): SearchForm {
  return { ...form, conditions: [...(form.conditions ?? []), { connection: '', label: '', name, ids: [] }] }
}
