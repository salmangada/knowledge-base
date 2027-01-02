package graph

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/lib/pq"
)

const (
	maxOptions      = 6    // other things a name could mean
	minNameLikeness = 0.45 // of pg_trgm, for a name with a typo
	maxNameWords    = 5    // words of one name, when no model reads the question
)

// link looks up what a name in a question stands for: its exact or usual
// name first, then an abbreviation, a part of a name, and last a spelling
// that is close. Only things of the sections are considered.
func (s *Store) link(ctx context.Context, v vocabulary, types map[string]Section, sections []string, name string, of []string) (Named, error) {
	n := Named{Name: name, IDs: []string{}}
	var exact, hints, forms []string
	for _, id := range of {
		t, ok := v.types[id]
		if !ok {
			continue
		}
		for _, form := range t.nameForms(name).Names {
			forms = append(forms, form)
			exact = append(exact, prefixName+form, prefixSame+form)
			hints = append(hints, prefixHint+form)
		}
	}
	if len(forms) == 0 {
		return n, nil
	}
	var rows []struct {
		ID   string `db:"id"`
		Rank int    `db:"rank"`
	}
	// Parts of words are left to the check below: "Java" is not "JavaScript".
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT id, rank FROM (
			SELECT m.entity_id AS id, count(DISTINCT m.document_id) AS files, max(similarity(e.norm_name, $6)) AS likeness, min(CASE
				WHEN m.keys && $3 OR lower(e.chosen_name) = lower($5) THEN 1
				WHEN m.keys && $4 THEN 2
				WHEN (' ' || regexp_replace(lower(m.raw_name), '[^[:alnum:]+#]+', ' ', 'g') || ' ') LIKE '% ' || $7 || ' %' THEN 3
				WHEN similarity(e.norm_name, $6) >= $8 THEN 4 END) AS rank
			FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id
			WHERE m.section_id = ANY($1) AND m.type = ANY($2) GROUP BY m.entity_id
		) found WHERE rank IS NOT NULL ORDER BY rank, CASE WHEN rank = 4 THEN likeness END DESC NULLS LAST, files DESC, id LIMIT $9`,
		pq.Array(sections), pq.Array(of), pq.Array(exact), pq.Array(hints), name, forms[0],
		escapeLike(strings.Join(wordsOf(name), " ")), minNameLikeness, maxOptions+1); err != nil {
		return n, err
	}
	if len(rows) == 0 {
		return n, nil
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
		// All that have exactly this name are meant; of the others the first.
		if i == 0 || (r.Rank == 1 && rows[0].Rank == 1) {
			n.IDs = append(n.IDs, r.ID)
		}
	}
	about, err := s.summaries(ctx, types, sections, ids)
	if err != nil {
		return n, err
	}
	n.Known = about[ids[0]].Name
	for _, id := range ids[1:] {
		n.Options = append(n.Options, about[id])
	}
	return n, nil
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// namesForm is a form made of known names, with the type of each.
type namesForm struct {
	Form
	types map[string]string
}

// formFromNames reads a question without a model: it finds the known names in
// it, longer ones first.
func (s *Store) formFromNames(ctx context.Context, v vocabulary, sections []string, question string) (namesForm, error) {
	tokens := tokenize(question)
	type span struct{ start, end int }
	spans := map[string][]span{} // key -> where
	var keys []string
	for i := range tokens {
		for j := i; j < min(len(tokens), i+maxNameWords); j++ {
			name := question[tokens[i].start:tokens[j].end]
			if i == j && len([]rune(name)) <= 2 && name == strings.ToLower(name) {
				continue // "go", "c": words, unless written as a name
			}
			for _, t := range v.types {
				for _, form := range t.nameForms(name).Names {
					for _, key := range []string{prefixName + form, prefixSame + form, prefixHint + form} {
						if !slices.Contains(spans[key], span{i, j}) {
							spans[key] = append(spans[key], span{i, j})
							keys = append(keys, key)
						}
					}
				}
			}
		}
	}
	var rows []struct {
		Key  string `db:"key"`
		Type string `db:"type"`
	}
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT DISTINCT k.key, m.type FROM graph_mentions m CROSS JOIN LATERAL unnest(m.keys) AS k(key)
		WHERE m.section_id = ANY($1) AND m.keys && $2 AND k.key = ANY($2)`, pq.Array(sections), pq.Array(nonNil(keys))); err != nil {
		return namesForm{}, err
	}
	typeAt := map[span]string{}
	for _, r := range rows {
		for _, at := range spans[r.Key] {
			if typeAt[at] == "" || r.Type < typeAt[at] {
				typeAt[at] = r.Type
			}
		}
	}
	found := make([]span, 0, len(typeAt))
	for at := range typeAt {
		found = append(found, at)
	}
	slices.SortFunc(found, func(a, b span) int { return cmp.Or((b.end-b.start)-(a.end-a.start), a.start-b.start) })

	f, types := Form{Action: ActionFind, Type: v.typeNamed(question)}, map[string]string{}
	if f.Type == "" {
		f.Type = v.listedType(nil)
	}
	var used []span
	for _, at := range found {
		if !slices.ContainsFunc(used, func(u span) bool { return at.start <= u.end && u.start <= at.end }) {
			used = append(used, at)
		}
	}
	slices.SortFunc(used, func(a, b span) int { return a.start - b.start })
	for _, at := range used {
		c := Condition{Named: Named{Name: question[tokens[at.start].start:tokens[at.end].end]}}
		types[c.Name] = typeAt[at]
		c.Connection, c.Inverse = v.connectionTo(f.Type, typeAt[at])
		f.Conditions = append(f.Conditions, c)
	}
	return namesForm{v.tidy(f), types}, nil
}
