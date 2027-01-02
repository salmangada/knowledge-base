package graph

import (
	"context"
	"strings"

	"github.com/salman/knowledge-base/internal/graphdb"
)

// Neo4jIndex is the Index on a Neo4j server. Only this file and
// neo4j_search.go have Cypher.
//
//	(:Document {id, section_id, title}) -[:MENTIONS {section_id, document_id}]-> (:Entity {id, scope, kind, name})
//	(:Entity) -[:<TYPE> {fact_id, document_id, section_id, from, to, ongoing, confidence}]-> (:Entity)
type Neo4jIndex struct{ db *graphdb.Client }

func NewNeo4jIndex(db *graphdb.Client) *Neo4jIndex { return &Neo4jIndex{db: db} }

func (n *Neo4jIndex) Prepare(ctx context.Context) error {
	if err := n.db.Ping(ctx); err != nil {
		return err
	}
	return n.db.Run(ctx, nil,
		`CREATE CONSTRAINT entity_id IF NOT EXISTS FOR (e:Entity) REQUIRE e.id IS UNIQUE`,
		`CREATE CONSTRAINT graph_document_id IF NOT EXISTS FOR (d:Document) REQUIRE d.id IS UNIQUE`,
		`CREATE INDEX entity_scope_kind IF NOT EXISTS FOR (e:Entity) ON (e.scope, e.kind)`,
		`CREATE INDEX document_section IF NOT EXISTS FOR (d:Document) ON (d.section_id)`)
}

// Taking a document out: its connections, its mentions, and the entities no
// other document mentions. Entities of its new version are in $keep.
const (
	dropConnections = `
		MATCH (:Document {id: $doc})-[:MENTIONS]->(:Entity)-[r {document_id: $doc}]->(:Entity) DELETE r`
	dropMentions = `
		MATCH (:Document {id: $doc})-[m:MENTIONS]->(e:Entity) DELETE m
		WITH DISTINCT e WHERE NOT e.id IN $keep AND NOT EXISTS { (e)<-[:MENTIONS]-() } DETACH DELETE e`
)

func (n *Neo4jIndex) ReplaceDocument(ctx context.Context, d IndexDocument) error {
	entities, keep := make([]map[string]any, len(d.Entities)), make([]string, len(d.Entities))
	for i, e := range d.Entities {
		keep[i] = e.ID
		entities[i] = map[string]any{"id": e.ID, "scope": e.Scope, "kind": e.Kind, "name": e.Name}
	}
	facts := make([]map[string]any, len(d.Facts))
	for i, f := range d.Facts {
		facts[i] = map[string]any{"id": f.ID, "subject": f.Subject, "object": f.Object, "type": f.Type,
			"from": dateOrNil(f.From), "to": dateOrNil(f.To), "ongoing": f.Ongoing, "confidence": f.Confidence}
	}
	return n.db.Write(ctx, map[string]any{"doc": d.ID, "section": d.SectionID, "title": d.Title, "entities": entities, "facts": facts, "keep": keep},
		// First, as it locks the document against another writer.
		`MERGE (d:Document {id: $doc}) SET d.section_id = $section, d.title = $title`,
		dropConnections, dropMentions,
		`UNWIND $entities AS x
			MERGE (e:Entity {id: x.id}) SET e.scope = x.scope, e.kind = x.kind, e.name = x.name
			WITH e MATCH (d:Document {id: $doc})
			CREATE (d)-[:MENTIONS {section_id: $section, document_id: $doc}]->(e)`,
		// The type is passed as data, so a user's own type cannot carry Cypher.
		`UNWIND $facts AS f
			MATCH (a:Entity {id: f.subject}), (b:Entity {id: f.object})
			CREATE (a)-[:$(f.type) {fact_id: f.id, document_id: $doc, section_id: $section,
				from: date(f.from), to: date(f.to), ongoing: f.ongoing, confidence: f.confidence}]->(b)`)
}

func dateOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (n *Neo4jIndex) RemoveDocument(ctx context.Context, documentID string) error {
	return n.db.Write(ctx, map[string]any{"doc": documentID, "keep": []string{}},
		dropConnections, dropMentions, `MATCH (d:Document {id: $doc}) DELETE d`)
}

func (n *Neo4jIndex) Clear(ctx context.Context) error {
	var statements []string
	for _, label := range []string{"Document", "Entity"} {
		statements = append(statements, strings.ReplaceAll(
			`MATCH (n:LABEL) CALL (n) { DETACH DELETE n } IN TRANSACTIONS OF 1000 ROWS`, "LABEL", label))
	}
	return n.db.Run(ctx, nil, statements...)
}
