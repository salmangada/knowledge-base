package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// maxQuestions caps the "same or different?" questions one name can raise.
const maxQuestions = 5

// SaveResult counts what saving a document did.
type SaveResult struct {
	Entities  int // mentions stored
	Facts     int
	New       int // entities not known before
	Questions int // "same or different?" questions raised
}

// known is an entity already stored.
type known struct {
	ID   string `db:"id"`
	Name string `db:"name"`
}

// earlier is how a document's name was matched the last time it was read.
type earlier struct {
	mentionID, entityID, matchedBy string
	kind                           Kind
	name                           string
}

// question is a "same or different?" to raise once the mentions are stored.
type question struct {
	other, entity string
	reasons       []string
}

// saving is one SaveDocument in progress.
type saving struct {
	ctx       context.Context
	tx        *sqlx.Tx
	scope     string
	decisions map[string]Decision

	before    map[string]earlier // thing id -> match of the previous reading
	things    []thing
	entity    []string // entity id per thing
	matchedBy []string
	mention   []string // mention id per thing
	questions []question
	merges    []question // the model said "same"
	touched   map[string]bool
	result    SaveResult
}

// SaveDocument stores what a document says, in place of what it said before,
// and matches its names to the owner's entities. decisions are the model's
// answers for names that only look like a known one.
func (s *Store) SaveDocument(ctx context.Context, sec Section, documentID string, e Extraction, decisions map[string]Decision) (SaveResult, error) {
	w := &saving{ctx: ctx, scope: sec.Scope(), decisions: decisions, before: map[string]earlier{}, touched: map[string]bool{}}
	err := s.inTx(ctx, func(tx *sqlx.Tx) error {
		w.tx = tx
		if err := lockScope(ctx, tx, w.scope); err != nil {
			return err
		}
		// The row lock makes a delete wait, so that it also removes this.
		var found string
		err := tx.GetContext(ctx, &found, `SELECT id FROM documents WHERE id = $1 AND deleted_at IS NULL FOR SHARE`, documentID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := w.takeOutPrevious(sec, documentID); err != nil {
			return err
		}
		for _, ent := range e.Entities {
			w.things = append(w.things, prepare(sec.Schema, ent))
		}
		n := len(w.things)
		w.entity, w.matchedBy, w.mention = make([]string, n), make([]string, n), make([]string, n)
		// People after what helps to recognize them, and before what is theirs.
		for turn := range 3 {
			for i, t := range w.things {
				if t.turn() != turn {
					continue
				}
				if err := w.match(i, e); err != nil {
					return fmt.Errorf("match %q: %w", t.Name, err)
				}
			}
		}
		if err := w.insert(sec, documentID, e); err != nil {
			return err
		}
		ids := sortedKeys(w.touched)
		if err := rebuildKeys(ctx, tx, ids); err != nil {
			return err
		}
		if err := w.raiseQuestions(); err != nil {
			return err
		}
		return dropOrphans(ctx, tx, ids)
	})
	w.result.Entities, w.result.Facts = len(w.things), len(e.Facts)
	return w.result, err
}

// takeOutPrevious removes the document's old mentions and facts and remembers
// which entity each name was matched to.
func (w *saving) takeOutPrevious(sec Section, documentID string) error {
	var rows []struct {
		ID        string `db:"id"`
		EntityID  string `db:"entity_id"`
		Kind      Kind   `db:"kind"`
		RawName   string `db:"raw_name"`
		MatchedBy string `db:"matched_by"`
	}
	if err := w.tx.SelectContext(w.ctx, &rows, `
		SELECT m.id, m.entity_id, e.kind, m.raw_name, m.matched_by
		FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id WHERE m.document_id = $1`, documentID); err != nil {
		return err
	}
	for _, r := range rows {
		t := thing{kind: r.Kind, names: NameForms(r.Kind, r.RawName)}
		w.before[t.id()] = earlier{r.ID, r.EntityID, r.MatchedBy, r.Kind, r.RawName}
		w.touched[r.EntityID] = true
	}
	_, err := w.tx.ExecContext(w.ctx, `DELETE FROM graph_mentions WHERE document_id = $1`, documentID)
	return err
}

// match finds the entity of thing i, creating one when nothing fits.
func (w *saving) match(i int, e Extraction) error {
	t := w.things[i]
	found := func(id, by string) error {
		w.entity[i], w.matchedBy[i] = id, by
		w.touched[id] = true
		return w.addKeys(id, t)
	}
	w.mention[i] = uuid.NewString()
	id := t.id()
	if _, ok := w.before[id]; !ok {
		id = w.reworded(t)
	}
	if b, ok := w.before[id]; ok {
		w.mention[i] = b.mentionID
		delete(w.before, id) // the id can be used once
		return found(b.entityID, b.matchedBy)
	}

	var doubts []question
	for _, key := range t.certain() {
		k, err := w.byKey(t.kind, key)
		if err != nil {
			return err
		}
		if k == nil {
			continue
		}
		if keyAgrees(t.kind, t.Name, k.Name) {
			return found(k.ID, matchedKey)
		}
		doubts = append(doubts, question{other: k.ID, reasons: []string{"Same " + keyLabel(key) + ", different names"}})
	}
	for _, key := range t.withPrefix(prefixName) {
		k, err := w.byKey(t.kind, key)
		if err != nil {
			return err
		}
		if k != nil {
			return found(k.ID, matchedName)
		}
	}

	namesakes, err := w.withSameName(t)
	if err != nil {
		return err
	}
	for _, k := range namesakes {
		if t.sameName == SameNameOwn {
			mine, err := w.connectsToSame(i, e, k.ID)
			if err != nil {
				return err
			}
			if mine {
				return found(k.ID, matchedShared)
			}
			continue
		}
		if t.sameName == SameNameShared && (t.kind != KindPerson || fullPersonName(t.Name)) {
			shared, err := w.sharesConnection(i, e, k.ID)
			if err != nil {
				return err
			}
			if shared {
				return found(k.ID, matchedShared)
			}
		}
		doubts = append(doubts, question{other: k.ID, reasons: []string{"Same name"}})
	}

	id = uuid.NewString()
	if _, err := w.tx.ExecContext(w.ctx, `
		INSERT INTO graph_entities (id, scope, kind, name, norm_name) VALUES ($1, $2, $3, $4, $5)`,
		id, w.scope, t.kind, t.Name, t.main()); err != nil {
		return err
	}
	w.result.New++
	if d, ok := w.decisions[t.id()]; ok {
		q := question{other: d.EntityID, entity: id, reasons: []string{"Similar names"}}
		if d.Same {
			w.merges = append(w.merges, q)
		} else {
			doubts = append(doubts, q)
		}
	}
	for _, q := range doubts[:min(len(doubts), maxQuestions)] {
		q.entity = id
		w.questions = append(w.questions, q)
	}
	return found(id, matchedNew)
}

// reworded finds the person the previous reading wrote a little differently
// ("Rahul Sharma", now "Rahul K. Sharma"); "" when none or several fit.
func (w *saving) reworded(t thing) string {
	found := ""
	for id, b := range w.before {
		if t.kind != KindPerson || b.kind != KindPerson || !compatiblePersonNames(b.name, t.Name) ||
			slices.ContainsFunc(w.things, func(other thing) bool { return other.id() == id }) {
			continue
		}
		if found != "" {
			return ""
		}
		found = id
	}
	return found
}

func (w *saving) byKey(kind Kind, key string) (*known, error) {
	var k known
	err := w.tx.GetContext(w.ctx, &k, `
		SELECT e.id, e.name FROM graph_entity_keys k JOIN graph_entities e ON e.id = k.entity_id
		WHERE k.scope = $1 AND k.kind = $2 AND k.key = $3`, w.scope, kind, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &k, err
}

// addKeys records what identifies the entity. A key that belongs to another
// entity is a hint that the two are one: the user is asked.
func (w *saving) addKeys(id string, t thing) error {
	for _, key := range append(t.certain(), t.withPrefix(prefixName)...) {
		var owner string
		err := w.tx.GetContext(w.ctx, &owner, `
			WITH added AS (
				INSERT INTO graph_entity_keys (scope, kind, key, entity_id) VALUES ($1, $2, $3, $4)
				ON CONFLICT (scope, kind, key) DO NOTHING RETURNING entity_id)
			SELECT entity_id FROM added UNION ALL
			SELECT entity_id FROM graph_entity_keys WHERE scope = $1 AND kind = $2 AND key = $3 LIMIT 1`,
			w.scope, t.kind, key, id)
		if err != nil {
			return err
		}
		if owner == id || slices.ContainsFunc(w.questions, func(q question) bool { return q.entity == id && q.other == owner }) {
			continue
		}
		w.questions = append(w.questions, question{other: owner, entity: id, reasons: []string{fmt.Sprintf("%q names both", t.Name)}})
	}
	return nil
}

// withSameName lists known entities with the thing's name that no certain key
// or shared name key led to.
func (w *saving) withSameName(t thing) ([]known, error) {
	var keys []string
	for _, n := range t.names.Names {
		keys = append(keys, prefixSame+n, prefixName+n)
	}
	var out []known
	err := w.tx.SelectContext(w.ctx, &out, `
		SELECT e.id, e.name FROM graph_entities e
		WHERE e.scope = $1 AND e.kind = $2
			AND EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = e.id AND m.keys && $3)
		ORDER BY (SELECT count(*) FROM graph_mentions m WHERE m.entity_id = e.id) DESC, e.created_at`,
		w.scope, t.kind, pq.Array(keys))
	return out, err
}

// sharesConnection reports whether a known person has an organization or a
// co-author in common with thing i.
func (w *saving) sharesConnection(i int, e Extraction, entityID string) (bool, error) {
	var organizations, people []string
	for _, f := range e.Facts {
		other := -1
		switch i {
		case f.From:
			other = f.To
		case f.To:
			other = f.From
		}
		if other >= 0 && w.things[other].kind == KindOrganization {
			organizations = append(organizations, w.entity[other])
		}
	}
	for j, t := range w.things {
		if j != i && t.kind == KindPerson {
			for _, n := range t.names.Names {
				people = append(people, prefixSame+n)
			}
		}
	}
	var shared bool
	err := w.tx.GetContext(w.ctx, &shared, `
		SELECT EXISTS (
			SELECT 1 FROM graph_mentions m
			JOIN graph_facts f ON m.id IN (f.subject_mention, f.object_mention)
			JOIN graph_mentions o ON o.id IN (f.subject_mention, f.object_mention) AND o.id <> m.id
			WHERE m.entity_id = $1 AND o.entity_id = ANY($2)
		) OR EXISTS (
			SELECT 1 FROM graph_mentions m JOIN graph_mentions c ON c.document_id = m.document_id AND c.entity_id <> m.entity_id
			WHERE m.entity_id = $1 AND c.keys && $3)`,
		entityID, pq.Array(organizations), pq.Array(people))
	return shared, err
}

// connectsToSame reports whether the entity is connected to something that
// thing i is connected to.
func (w *saving) connectsToSame(i int, e Extraction, entityID string) (bool, error) {
	var others []string
	for _, f := range e.Facts {
		switch i {
		case f.From:
			others = append(others, w.entity[f.To])
		case f.To:
			others = append(others, w.entity[f.From])
		}
	}
	var same bool
	err := w.tx.GetContext(w.ctx, &same, `
		SELECT EXISTS (
			SELECT 1 FROM graph_mentions m
			JOIN graph_facts f ON m.id IN (f.subject_mention, f.object_mention)
			JOIN graph_mentions o ON o.id IN (f.subject_mention, f.object_mention) AND o.id <> m.id
			WHERE m.entity_id = $1 AND o.entity_id = ANY($2))`, entityID, pq.Array(others))
	return same, err
}

// insert writes the mentions, facts and the document's row.
func (w *saving) insert(sec Section, documentID string, e Extraction) error {
	for i, t := range w.things {
		attrs, err := jsonObject(t.Attrs)
		if err != nil {
			return err
		}
		if _, err := w.tx.ExecContext(w.ctx, `
			INSERT INTO graph_mentions (id, document_id, section_id, entity_id, type, raw_name, attrs, keys, chunk_ids, matched_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			w.mention[i], documentID, sec.ID, w.entity[i], t.Type, t.Name, attrs, pq.Array(nonNil(t.keys)), pq.Array(nonNil(t.ChunkIDs)), w.matchedBy[i]); err != nil {
			return err
		}
	}
	for _, f := range e.Facts {
		props, err := jsonObject(f.Attrs)
		if err != nil {
			return err
		}
		from, to := f.Period.Days()
		if _, err := w.tx.ExecContext(w.ctx, `
			INSERT INTO graph_facts (id, document_id, section_id, subject_mention, object_mention, type, props, dates,
				valid_from, valid_to, ongoing, chunk_id, page, quote, confidence, schema_version)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
			uuid.NewString(), documentID, sec.ID, w.mention[f.From], w.mention[f.To], f.Type, props, f.Dates,
			from, to, f.Period.Ongoing(), f.ChunkID, f.Page, f.Quote, f.Confidence, sec.SchemaVersion); err != nil {
			return err
		}
	}
	subject := ""
	if e.Subject >= 0 && e.Subject < len(w.mention) {
		subject = w.mention[e.Subject]
	}
	_, err := w.tx.ExecContext(w.ctx, `
		INSERT INTO graph_documents (document_id, section_id, subject_mention, schema_version) VALUES ($1, $2, $3, $4)
		ON CONFLICT (document_id) DO UPDATE SET subject_mention = EXCLUDED.subject_mention,
			schema_version = EXCLUDED.schema_version, in_graph = FALSE, removed = FALSE, revision = graph_documents.revision + 1`,
		documentID, sec.ID, subject, sec.SchemaVersion)
	return err
}

// jsonObject writes the map, "{}" when there is none.
func jsonObject(m map[string]string) ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// raiseQuestions stores the open questions and carries out the merges the
// model decided, which the user can undo.
func (w *saving) raiseQuestions() error {
	for _, q := range w.questions {
		added, err := addQuestion(w.ctx, w.tx, w.scope, q.other, q.entity, q.reasons)
		if err != nil {
			return err
		}
		if added {
			w.result.Questions++
		}
	}
	for _, q := range w.merges {
		err := merge(w.ctx, w.tx, w.scope, q.other, q.entity, q.reasons, "model")
		if err != nil && !errors.Is(err, ErrDecided) { // the other side was removed meanwhile
			return err
		}
	}
	return nil
}

// RemoveDocument deletes what a document said and the entities nothing else
// mentions. The graph database is told later (graph_documents.removed).
func (s *Store) RemoveDocument(ctx context.Context, documentID string) error {
	return s.inTx(ctx, func(tx *sqlx.Tx) error {
		var scopes []string
		if err := tx.SelectContext(ctx, &scopes, `
			SELECT DISTINCT e.scope FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id WHERE m.document_id = $1`, documentID); err != nil {
			return err
		}
		for _, scope := range scopes {
			if err := lockScope(ctx, tx, scope); err != nil {
				return err
			}
		}
		var ids []string
		if err := tx.SelectContext(ctx, &ids, `SELECT DISTINCT entity_id FROM graph_mentions WHERE document_id = $1`, documentID); err != nil {
			return err
		}
		for _, stmt := range []string{
			`DELETE FROM graph_mentions WHERE document_id = $1`,
			`DELETE FROM graph_windows WHERE document_id = $1`,
			`UPDATE graph_documents SET removed = TRUE, in_graph = FALSE, subject_mention = '', revision = revision + 1 WHERE document_id = $1`,
		} {
			if _, err := tx.ExecContext(ctx, stmt, documentID); err != nil {
				return err
			}
		}
		if err := rebuildKeys(ctx, tx, ids); err != nil {
			return err
		}
		return dropOrphans(ctx, tx, ids)
	})
}

// rebuildKeys makes the entities' keys match what their mentions say, so a
// key learned from a deleted or moved mention does not stay behind.
func rebuildKeys(ctx context.Context, tx *sqlx.Tx, entityIDs []string) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM graph_entity_keys k WHERE k.entity_id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = k.entity_id AND k.key = ANY(m.keys))`,
		pq.Array(entityIDs)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO graph_entity_keys (scope, kind, key, entity_id)
		SELECT DISTINCT ON (e.scope, e.kind, k.key) e.scope, e.kind, k.key, e.id
		FROM graph_entities e JOIN graph_mentions m ON m.entity_id = e.id CROSS JOIN LATERAL unnest(m.keys) AS k(key)
		WHERE e.id = ANY($1) AND k.key NOT LIKE 'same:%' AND k.key NOT LIKE 'hint:%'
		ORDER BY e.scope, e.kind, k.key, e.created_at
		ON CONFLICT (scope, kind, key) DO NOTHING`, pq.Array(entityIDs))
	return err
}

// dropOrphans deletes entities without mentions, except one an undo could
// bring back, and everything that refers to a deleted entity.
func dropOrphans(ctx context.Context, tx *sqlx.Tx, entityIDs []string) error {
	// The entities merged into these may have lost their last mention too.
	var ids []string
	if err := tx.SelectContext(ctx, &ids, `
		WITH RECURSIVE all_ids(id) AS (
			SELECT unnest($1::text[])
			UNION SELECT r.entity_b::text FROM graph_match_reviews r JOIN all_ids a ON r.entity_a = a.id WHERE r.status = 'merged')
		SELECT id FROM all_ids`, pq.Array(entityIDs)); err != nil {
		return err
	}
	for _, stmt := range []string{
		`DELETE FROM graph_match_reviews r WHERE r.status = 'merged' AND (r.entity_a = ANY($1) OR r.entity_b = ANY($1))
			AND NOT EXISTS (SELECT 1 FROM graph_mentions m WHERE m.id = ANY(r.moved_mentions))`,
		`DELETE FROM graph_entities e WHERE e.id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = e.id)
			AND NOT EXISTS (SELECT 1 FROM graph_match_reviews r WHERE r.entity_b = e.id AND r.status = 'merged')`,
		`DELETE FROM graph_entity_keys k WHERE k.entity_id = ANY($1) AND NOT EXISTS (SELECT 1 FROM graph_entities e WHERE e.id = k.entity_id)`,
		`DELETE FROM graph_match_reviews r WHERE (r.entity_a = ANY($1) OR r.entity_b = ANY($1))
			AND (NOT EXISTS (SELECT 1 FROM graph_entities e WHERE e.id = r.entity_a) OR NOT EXISTS (SELECT 1 FROM graph_entities e WHERE e.id = r.entity_b))`,
		`DELETE FROM graph_corrections c WHERE (c.subject_entity = ANY($1) OR c.object_entity = ANY($1))
			AND (NOT EXISTS (SELECT 1 FROM graph_entities e WHERE e.id = c.subject_entity) OR NOT EXISTS (SELECT 1 FROM graph_entities e WHERE e.id = c.object_entity))`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, pq.Array(ids)); err != nil {
			return err
		}
	}
	return nil
}
