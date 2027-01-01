import type { Document } from './index'

/** Broad sorts of things, the same in every section. */
export type GraphKind = 'person' | 'organization' | 'place' | 'product' | 'topic' | 'work' | 'event' | 'other'

/** What to do when two things of a type have the same name. */
export type SameName = 'merge' | 'shared' | 'own' | 'ask'

export interface EntityType {
  label: string
  plural?: string
  kind: GraphKind
  /** Details that identify one for certain: email, phone, domain, doi. */
  keys?: string[]
  same_name: SameName
  attrs?: string[]
  hint?: string
  /** Other names for the same thing: usual name -> what people also write. */
  aliases?: Record<string, string[]>
}

export interface RelationType {
  label: string
  /** Heading on the other side's page. */
  inverse?: string
  from: string[]
  to: string[]
  attrs?: string[]
  dates?: boolean
}

export interface GraphSchema {
  name: string
  description?: string
  /** The type each file is about. */
  document_subject?: string
  entity_types: Record<string, EntityType>
  relation_types: Record<string, RelationType>
}

export interface GraphTemplate {
  id: string
  schema: GraphSchema
}

export interface GraphSection {
  id: string
  name: string
  description: string
  template: string
  schema: GraphSchema
  schema_version: number
  link_across: boolean
  created_at: string
  files: number
  counts: Record<string, number>
  /** Open "same or different?" questions. */
  reviews: number
  /** Files read before the types were changed, and the model calls to read them again. */
  outdated: number
  outdated_calls: number
}

export interface GraphDatabase {
  enabled: boolean
  connected: boolean
  /** Files not copied to it yet. */
  waiting: number
}

export interface EntitySummary {
  id: string
  name: string
  kind: GraphKind
  type: string
  label: string
  files: number
  sections: string[]
  /** In lists: a few names it is connected to. */
  related?: string[]
}

export interface Evidence {
  fact_id: string
  document_id: string
  title: string
  file_name: string
  page?: number
  chunk_id: string
  chunk_index: number
  quote: string
  dates?: string
  from?: string
  to?: string
  ongoing?: boolean
  details?: Record<string, string>
}

export interface ConnectionItem {
  entity: EntitySummary
  confidence: 'high' | 'medium' | 'low'
  confirmed: boolean
  /** Marked as wrong. */
  hidden: boolean
  sources: Evidence[]
}

export interface ConnectionGroup {
  type: string
  label: string
  inverse: boolean
  total: number
  items: ConnectionItem[]
}

export interface MentionedIn {
  document_id: string
  title: string
  file_name: string
  section_id: string
  /** As written in the file. */
  name: string
  matched_by: string
}

/** Shows the connections of one type on a profile. */
export interface ProfilePart {
  connection: string
  title: string
  show: 'timeline' | 'cards' | 'chips'
  /** The detail shown first, as a job's title. */
  main?: string
  /** Adds up the time. */
  total?: boolean
  /** The section does not look for these yet. */
  off?: boolean
}

/** One file about the page's entity; the newest has the highest number. */
export interface ProfileVersion {
  no: number
  document_id: string
  title: string
  file_name: string
  section_id: string
  added_at: string
  details: Record<string, string>
}

export interface EntityPage extends EntitySummary {
  aliases: string[]
  details: Record<string, string[]>
  appears_in: { section_id: string; name: string; label: string; files: number }[]
  connections: ConnectionGroup[]
  documents: MentionedIn[]
  /** How to show it, for what the files are about. */
  profile?: { headline?: string; parts: ProfilePart[] }
  versions?: ProfileVersion[]
}

export interface ReviewSide {
  entity_id: string
  name: string
  label: string
  details: Record<string, string[]>
  facts: string[]
  files: string[]
}

/** A "same or different?" question, or a decision that can be undone. */
export interface GraphReview {
  id: string
  status: 'open' | 'merged' | 'apart'
  decided_by?: string
  reasons: string[]
  a: ReviewSide
  b: ReviewSide
  updated_at: string
}

export interface SectionFile extends Document {
  graph?: {
    subject?: EntitySummary
    entities: number
    facts: number
    in_graph: boolean
    /** Read before the section's types were changed. */
    outdated: boolean
  }
}
