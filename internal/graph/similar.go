package graph

import (
	"context"

	"github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/service/llm"
)

const (
	similarPerName = 3   // known names offered for one new name
	minSimilarity  = 0.5 // of pg_trgm, 0 to 1
	knownFacts     = 3   // lines about each side that the model sees
)

// Decide asks the model about names of the document that only look like known
// ones. Names that match for certain, and people, are not asked about.
func (s *Store) Decide(ctx context.Context, client llm.Client, model string, sec Section, documentID string, e Extraction) (map[string]Decision, error) {
	pairs, err := s.similarPairs(ctx, sec, documentID, e)
	if err != nil || len(pairs) == 0 {
		return nil, err
	}
	return askSame(ctx, client, model, pairs)
}

func (s *Store) similarPairs(ctx context.Context, sec Section, documentID string, e Extraction) ([]pair, error) {
	var before []struct {
		Kind Kind   `db:"kind"`
		Name string `db:"raw_name"`
	}
	if err := s.db.SelectContext(ctx, &before, `
		SELECT e.kind, m.raw_name FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id WHERE m.document_id = $1`, documentID); err != nil {
		return nil, err
	}
	matched := map[string]bool{}
	for _, b := range before {
		matched[thing{kind: b.Kind, names: NameForms(b.Kind, b.Name)}.id()] = true
	}

	var pairs []pair
	for i, ent := range e.Entities {
		t := prepare(sec.Schema, ent)
		if t.sameName != SameNameMerge || t.main() == "" || matched[t.id()] {
			continue
		}
		var hints []string
		for _, h := range t.names.hints() {
			hints = append(hints, prefixName+h, prefixHint+h)
		}
		for _, n := range t.names.Names {
			hints = append(hints, prefixHint+n)
		}
		var similar []known
		if err := s.db.SelectContext(ctx, &similar, `
			SELECT e.id, e.name FROM graph_entities e
			WHERE e.scope = $1 AND e.kind = $2
				AND NOT EXISTS (SELECT 1 FROM graph_entity_keys k WHERE k.scope = $1 AND k.kind = $2 AND k.key = ANY($5))
				AND EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = e.id)
				AND ((e.norm_name % $3 AND similarity(e.norm_name, $3) >= $6)
					OR EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = e.id AND m.keys && $4))
			ORDER BY similarity(e.norm_name, $3) DESC, e.created_at LIMIT $7`,
			sec.Scope(), t.kind, t.main(), pq.Array(nonNil(hints)),
			pq.Array(nonNil(append(t.certain(), t.withPrefix(prefixName)...))), minSimilarity, similarPerName); err != nil {
			return nil, err
		}
		for _, k := range similar {
			if len(pairs) == maxPairs {
				return pairs, nil
			}
			facts, err := s.someFacts(ctx, sec.Schema, k.ID)
			if err != nil {
				return nil, err
			}
			pairs = append(pairs, pair{thing: t, about: factLines(sec.Schema, e, i, knownFacts), entityID: k.ID, name: k.Name, known: facts})
		}
	}
	return pairs, nil
}

// someFacts words a few connections of a known entity.
func (s *Store) someFacts(ctx context.Context, schema Schema, entityID string) ([]string, error) {
	var rows []struct {
		From string `db:"from_name"`
		Type string `db:"type"`
		To   string `db:"to_name"`
	}
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT a.raw_name AS from_name, f.type, b.raw_name AS to_name
		FROM graph_mentions m JOIN graph_facts f ON m.id IN (f.subject_mention, f.object_mention)
		JOIN graph_mentions a ON a.id = f.subject_mention JOIN graph_mentions b ON b.id = f.object_mention
		WHERE m.entity_id = $1 ORDER BY f.confidence DESC, f.id LIMIT $2`, entityID, knownFacts); err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.From+" "+relationLabel(schema, r.Type)+" "+r.To)
	}
	return out, nil
}
