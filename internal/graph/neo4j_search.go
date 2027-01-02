package graph

import (
	"context"
	"strings"
)

const (
	maxFound     = 200  // things returned by one question
	factsPerHit  = 5    // facts shown for one reason
	maxPathSteps = 4    // connections between two things
	maxPaths     = 3    // ways between two things
	busyThing    = 1000 // a path does not lead through a thing with more connections
)

// stillGoesOn is a condition on the connection REL from FROM to TO: an older
// file's "Present" does not count once another file gives the end.
func stillGoesOn(rel, from, to string) string {
	return strings.NewReplacer("REL", rel, "FROM", from, "TO", to).Replace(`NOT (REL.ongoing AND EXISTS {
		MATCH (FROM)-[ended]->(TO) WHERE type(ended) = type(REL) AND ended.section_id IN $sections
			AND ended.document_id <> REL.document_id AND NOT ended.ongoing AND ended.to >= REL.from
			AND NOT EXISTS { MATCH (FROM)-[on]->(TO) WHERE on.document_id = ended.document_id AND type(on) = type(REL) AND on.ongoing } })`)
}

func (n *Neo4jIndex) Find(ctx context.Context, kind Kind, conditions []FindCondition, sections []string) ([]Match, error) {
	list := make([]map[string]any, len(conditions))
	for i, c := range conditions {
		list[i] = map[string]any{"no": i, "type": c.Connection, "inverse": c.Inverse, "ongoing": c.Ongoing, "entities": nonNil(c.Entities)}
	}
	return n.matches(ctx, `
		UNWIND $conditions AS c
		MATCH (t:Entity)-[r]-(p:Entity {kind: $kind}) WHERE t.id IN c.entities
		WITH c, t, p, r, startNode(r) AS s, endNode(r) AS o WHERE true
			AND r.section_id IN $sections AND (c.type = '' OR (type(r) = c.type AND (startNode(r) = t) = c.inverse)) 
			AND (NOT c.ongoing OR (r.ongoing AND `+stillGoesOn("r", "s", "o")+`))
		WITH p, c.no AS no, collect(r.fact_id) AS facts, max(r.confidence) AS sure
		WITH p, count(*) AS met, sum(size(facts)) AS facts, sum(sure) AS sure, collect({condition: no, shared: '', facts: facts[..$perHit]}) AS hits
		RETURN p.id AS id, hits ORDER BY met DESC, sure DESC, facts DESC, p.name, id LIMIT $limit`,
		map[string]any{"conditions": list, "kind": string(kind), "sections": sections})
}

func (n *Neo4jIndex) Together(ctx context.Context, id, connection string, sameTime bool, sections []string) ([]Match, error) {
	from := `
		MATCH (a:Entity {id: $id})-[x]->(t:Entity)<-[y]-(b:Entity) WHERE a <> b`
	if id == "" { // every pair once
		from = `
		MATCH (d:Document)-[:MENTIONS]->(t:Entity) WHERE d.section_id IN $sections
		WITH DISTINCT t WHERE COUNT { (t)<--() } < $busy
		MATCH (a:Entity)-[x]->(t)<-[y]-(b:Entity) WHERE a.id <> b.id AND (a.name < b.name OR (a.name = b.name AND a.id < b.id))`
	}
	// A connection without an end that does not go on lasted at least as long
	// as its start; one without a start cannot be compared.
	return n.matches(ctx, from+`
			AND type(x) = $type AND type(y) = $type AND x.section_id IN $sections AND y.section_id IN $sections
			AND `+stillGoesOn("x", "a", "t")+` AND `+stillGoesOn("y", "b", "t")+`
		WITH a, b, t, x, y, CASE WHEN x.ongoing THEN date() ELSE coalesce(x.to, x.from) END AS xEnd, CASE WHEN y.ongoing THEN date() ELSE coalesce(y.to, y.from) END AS yEnd
		WITH a, b, t, x, y, duration.inDays(CASE WHEN x.from > y.from THEN x.from ELSE y.from END, CASE WHEN xEnd < yEnd THEN xEnd ELSE yEnd END).days AS days
		WHERE NOT $sameTime OR (days >= 0 AND x.from IS NOT NULL AND y.from IS NOT NULL)
		WITH a, b, t, max(days) AS days, collect(DISTINCT x.fact_id)[..$perHit] + collect(DISTINCT y.fact_id)[..$perHit] AS facts
		WITH a, b, sum(CASE WHEN days > 0 THEN days ELSE 0 END) AS days, count(*) AS shared, collect({condition: 0, shared: t.id, facts: facts}) AS hits
		RETURN b.id AS id, a.id AS with, hits ORDER BY days DESC, shared DESC, a.name, b.name, id LIMIT $limit`,
		map[string]any{"id": id, "type": connection, "sameTime": sameTime, "sections": sections, "busy": busyThing})
}

func (n *Neo4jIndex) Similar(ctx context.Context, id string, sections []string) ([]Match, error) {
	// Shared directly (two people's skills), or as the topics of what they
	// made (two authors' papers).
	return n.matches(ctx, `
		MATCH (a:Entity {id: $id})
		CALL (a) {
			MATCH (a)-[x]->(t:Entity)<-[y]-(b:Entity {kind: a.kind})
			WHERE b <> a AND type(x) = type(y) AND x.section_id IN $sections AND y.section_id IN $sections
			RETURN b, t, [x.fact_id, y.fact_id] AS facts
			UNION ALL
			MATCH (a)-[x]->(m:Entity)-[p]->(t:Entity {kind: 'topic'})<-[q]-(o:Entity)<-[y]-(b:Entity {kind: a.kind})
			WHERE b <> a AND m <> o AND type(x) = type(y) AND type(p) = type(q) AND all(r IN [x, p, q, y] WHERE r.section_id IN $sections)
			RETURN b, t, [x.fact_id, p.fact_id, q.fact_id, y.fact_id] AS facts
		}
		WITH b, t, head(collect(facts)) AS facts
		WITH b, t, facts, COUNT { (t)<-[r]-() WHERE r.section_id IN $sections } AS users
		WITH b, t, facts, 1.0 / log(1 + users) AS score ORDER BY score DESC
		WITH b, sum(score) AS score, collect({condition: 0, shared: t.id, facts: facts}) AS hits
		RETURN b.id AS id, hits ORDER BY score DESC, b.name, id LIMIT $limit`,
		map[string]any{"id": id, "sections": sections})
}

func (n *Neo4jIndex) Paths(ctx context.Context, from, to string, sections []string) ([][]string, error) {
	rows, err := n.db.Query(ctx, `
		MATCH p = SHORTEST 3 (a:Entity {id: $from})
			((x:Entity)-[r]-(y:Entity) WHERE r.section_id IN $sections AND (y.id = $to OR COUNT { (y)--() } < $busy)){1,4}
			(b:Entity {id: $to})
		RETURN [r IN relationships(p) | r.fact_id] AS facts`,
		map[string]any{"from": from, "to": to, "sections": sections, "busy": busyThing})
	if err != nil {
		return nil, err
	}
	out := make([][]string, len(rows))
	for i, row := range rows {
		out[i] = texts(row["facts"])
	}
	return out, nil
}

// matches runs a question that answers with an id and its hits.
func (n *Neo4jIndex) matches(ctx context.Context, cypher string, params map[string]any) ([]Match, error) {
	params["limit"], params["perHit"] = maxFound, factsPerHit
	rows, err := n.db.Query(ctx, cypher, params)
	if err != nil {
		return nil, err
	}
	out := make([]Match, len(rows))
	for i, row := range rows {
		out[i].ID, _ = row["id"].(string)
		out[i].With, _ = row["with"].(string)
		hits, _ := row["hits"].([]any)
		for _, h := range hits {
			hit, _ := h.(map[string]any)
			no, _ := hit["condition"].(int64)
			shared, _ := hit["shared"].(string)
			out[i].Hits = append(out[i].Hits, Hit{Condition: int(no), Shared: shared, Facts: texts(hit["facts"])})
		}
	}
	return out, nil
}

func texts(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
