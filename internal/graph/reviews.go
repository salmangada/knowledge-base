package graph

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Answers to "same or different?".
const (
	AnswerSame      = "same"
	AnswerDifferent = "different"
)

// addQuestion stores an open question about two entities, unless the pair was
// asked or decided before. It reports whether a question was added.
func addQuestion(ctx context.Context, tx *sqlx.Tx, scope, a, b string, reasons []string) (bool, error) {
	if a == b {
		return false, nil
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO graph_match_reviews (id, scope, entity_a, entity_b, reasons, status)
		SELECT $1, $2, $3::varchar, $4::varchar, $5, 'open'
		WHERE NOT EXISTS (SELECT 1 FROM graph_match_reviews
			WHERE (entity_a = $3 AND entity_b = $4) OR (entity_a = $4 AND entity_b = $3))
			AND EXISTS (SELECT 1 FROM graph_mentions WHERE entity_id = $3)
			AND EXISTS (SELECT 1 FROM graph_mentions WHERE entity_id = $4)`,
		uuid.NewString(), scope, a, b, pq.Array(reasons))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// merge moves the mentions of other to keep and records them, so that it can
// be undone. Nothing is deleted.
func merge(ctx context.Context, tx *sqlx.Tx, scope, keep, other string, reasons []string, by string) error {
	var pairs int
	if err := tx.GetContext(ctx, &pairs, `
		SELECT count(*) FROM graph_entities a JOIN graph_entities b ON b.kind = a.kind AND b.scope = a.scope
		WHERE a.id = $1 AND b.id = $2 AND a.id <> b.id AND a.scope = $3
			AND EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = a.id)`, keep, other, scope); err != nil {
		return err
	}
	if pairs != 1 {
		return ErrDecided
	}
	var moved []string
	if err := tx.SelectContext(ctx, &moved, `
		UPDATE graph_mentions SET entity_id = $1, matched_by = $3 WHERE entity_id = $2 RETURNING id`, keep, other, by); err != nil {
		return err
	}
	if len(moved) == 0 {
		return ErrDecided
	}

	// The question about this pair becomes the record of the merge.
	id := uuid.NewString()
	err := tx.GetContext(ctx, &id, `
		UPDATE graph_match_reviews SET status = 'merged', decided_by = $3, entity_a = $1, entity_b = $2, moved_mentions = $4, updated_at = now()
		WHERE (entity_a = $1 AND entity_b = $2) OR (entity_a = $2 AND entity_b = $1) RETURNING id`, keep, other, by, pq.Array(moved))
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO graph_match_reviews (id, scope, entity_a, entity_b, reasons, status, decided_by, moved_mentions)
			VALUES ($1, $2, $3, $4, $5, 'merged', $6, $7)`, id, scope, keep, other, pq.Array(nonNil(reasons)), by, pq.Array(moved))
	}
	if err != nil {
		return err
	}

	// Open questions about the other entity now concern the kept one.
	var open []struct {
		Third   string         `db:"third"`
		Reasons pq.StringArray `db:"reasons"`
	}
	if err := tx.SelectContext(ctx, &open, `
		SELECT CASE WHEN entity_a = $1 THEN entity_b ELSE entity_a END AS third, reasons
		FROM graph_match_reviews WHERE status = 'open' AND (entity_a = $1 OR entity_b = $1)`, other); err != nil {
		return err
	}
	for _, q := range open {
		if _, err := addQuestion(ctx, tx, scope, q.Third, keep, q.Reasons); err != nil {
			return err
		}
	}

	// The user's corrections follow, marked so that an undo removes them.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO graph_corrections (scope, subject_entity, type, object_entity, action, from_review)
		SELECT scope, CASE WHEN subject_entity = $2 THEN $1 ELSE subject_entity END, type,
			CASE WHEN object_entity = $2 THEN $1 ELSE object_entity END, action, $3
		FROM graph_corrections WHERE subject_entity = $2 OR object_entity = $2
		ON CONFLICT (subject_entity, type, object_entity) DO NOTHING`, keep, other, id); err != nil {
		return err
	}
	if err := rebuildKeys(ctx, tx, []string{keep, other}); err != nil {
		return err
	}
	return markChanged(ctx, tx, moved)
}

// Merge joins the things the user says are one into the first of them. Later
// files that use any of their names find the same one. name is the name to
// show, one that the files use; "" leaves it as it is.
func (s *Store) Merge(ctx context.Context, ids []string, name string, sections []string) error {
	return s.inTx(ctx, func(tx *sqlx.Tx) error {
		keep := ids[0]
		scope, err := lockEntity(ctx, tx, keep)
		if err != nil {
			return err
		}
		// Every file of each must be visible, because all of them move.
		var seen, hidden, sorts int
		if err := tx.QueryRowxContext(ctx, `
			SELECT count(DISTINCT e.id), count(*) FILTER (WHERE m.section_id <> ALL($2)), count(DISTINCT (e.scope, e.kind))
			FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id WHERE e.id = ANY($1)`,
			pq.Array(ids), pq.Array(sections)).Scan(&seen, &hidden, &sorts); err != nil {
			return err
		}
		switch {
		case seen == 0 || hidden > 0:
			return ErrNotFound
		case seen < len(ids):
			return ErrDecided
		case sorts > 1:
			return ErrCannotMerge
		}
		for _, other := range ids[1:] {
			if err := merge(ctx, tx, scope, keep, other, nil, matchedUser); err != nil {
				return err
			}
		}
		if name == "" {
			return nil
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE graph_entities e SET chosen_name = $2
			WHERE e.id = $1 AND EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = e.id AND m.raw_name = $2)`, keep, name)
		return err
	})
}

// forgetMoved takes mentions out of what the merges made after a moment would
// move back: the user has put them elsewhere.
func forgetMoved(ctx context.Context, tx *sqlx.Tx, mentionIDs []string, after time.Time) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE graph_match_reviews SET moved_mentions = ARRAY(SELECT unnest(moved_mentions) EXCEPT SELECT unnest($1::text[]))
		WHERE status = 'merged' AND moved_mentions && $1::text[] AND updated_at > $2`, pq.Array(mentionIDs), after)
	return err
}

// copyMarks gives an entity the user's corrections of others made after a
// moment: what was wrong while they were one stays wrong for both.
func copyMarks(ctx context.Context, tx *sqlx.Tx, from []string, to string, after time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO graph_corrections (scope, subject_entity, type, object_entity, action)
		SELECT DISTINCT ON (2, 3, 4) scope, CASE WHEN subject_entity = ANY($1) THEN $2 ELSE subject_entity END, type,
			CASE WHEN object_entity = ANY($1) THEN $2 ELSE object_entity END, action
		FROM graph_corrections WHERE (subject_entity = ANY($1) OR object_entity = ANY($1)) AND created_at > $3
		ORDER BY 2, 3, 4, created_at DESC
		ON CONFLICT (subject_entity, type, object_entity) DO UPDATE SET action = EXCLUDED.action`, pq.Array(from), to, after)
	return err
}

// markChanged queues the documents of the mentions to be copied to the graph
// database again.
func markChanged(ctx context.Context, tx *sqlx.Tx, mentionIDs []string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE graph_documents SET in_graph = FALSE, revision = revision + 1
		WHERE document_id IN (SELECT document_id FROM graph_mentions WHERE id = ANY($1))`, pq.Array(mentionIDs))
	return err
}

type reviewRow struct {
	ID        string         `db:"id"`
	Scope     string         `db:"scope"`
	EntityA   string         `db:"entity_a"`
	EntityB   string         `db:"entity_b"`
	Reasons   pq.StringArray `db:"reasons"`
	Status    string         `db:"status"`
	DecidedBy string         `db:"decided_by"`
	Moved     pq.StringArray `db:"moved_mentions"`
	UpdatedAt time.Time      `db:"updated_at"`
}

// apart reports whether the user keeps the two apart.
func (r reviewRow) apart() bool {
	return r.DecidedBy == matchedUser && (r.Status == "separate" || r.Status == "undone")
}

const reviewColumns = `id, scope, entity_a, entity_b, reasons, status, decided_by, moved_mentions, updated_at`

// visibleReview loads a review the user may act on: every mention of both
// sides must be in the allowed sections, because the answer moves them all.
func visibleReview(ctx context.Context, tx *sqlx.Tx, id string, sections []string) (reviewRow, error) {
	var r reviewRow
	err := tx.GetContext(ctx, &r, `SELECT `+reviewColumns+` FROM graph_match_reviews WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err := lockScope(ctx, tx, r.Scope); err != nil {
		return r, err
	}
	// Read again under the lock.
	if err := tx.GetContext(ctx, &r, `SELECT `+reviewColumns+` FROM graph_match_reviews WHERE id = $1`, id); err != nil {
		return r, ErrNotFound
	}
	// After a later merge the moved mentions may be with a third entity.
	var seen, hidden int
	if err := tx.QueryRowxContext(ctx, `
		SELECT count(*) FILTER (WHERE section_id = ANY($4)), count(*) FILTER (WHERE section_id <> ALL($4))
		FROM graph_mentions WHERE entity_id IN ($1, $2) OR id = ANY($3)`,
		r.EntityA, r.EntityB, r.Moved, pq.Array(sections)).Scan(&seen, &hidden); err != nil {
		return r, err
	}
	if seen == 0 || hidden > 0 {
		return r, ErrNotFound
	}
	return r, nil
}

// Answer records the user's answer to an open question.
func (s *Store) Answer(ctx context.Context, reviewID string, sections []string, answer string) error {
	return s.inTx(ctx, func(tx *sqlx.Tx) error {
		r, err := visibleReview(ctx, tx, reviewID, sections)
		if err != nil {
			return err
		}
		if r.Status != "open" {
			return ErrDecided
		}
		if answer == AnswerSame {
			return merge(ctx, tx, r.Scope, r.EntityA, r.EntityB, r.Reasons, matchedUser)
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE graph_match_reviews SET status = 'separate', decided_by = 'user', updated_at = now() WHERE id = $1`, r.ID)
		return err
	})
}

// Undo takes a decision back. After a merge the moved mentions return to their
// entity and the pair stays apart; a pair the user kept apart is asked again.
func (s *Store) Undo(ctx context.Context, reviewID string, sections []string) error {
	return s.inTx(ctx, func(tx *sqlx.Tx) error {
		r, err := visibleReview(ctx, tx, reviewID, sections)
		if err != nil {
			return err
		}
		if r.apart() {
			_, err := tx.ExecContext(ctx, `
				UPDATE graph_match_reviews SET status = 'open', decided_by = '', updated_at = now() WHERE id = $1`, r.ID)
			return err
		}
		if r.Status != "merged" {
			return ErrDecided
		}
		// A later merge may have carried them on to yet another entity.
		var from []string
		if err := tx.SelectContext(ctx, &from, `SELECT DISTINCT entity_id FROM graph_mentions WHERE id = ANY($1)`, r.Moved); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE graph_mentions SET entity_id = $2, matched_by = 'user' WHERE id = ANY($1)`, r.Moved, r.EntityB); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE graph_match_reviews SET status = 'undone', decided_by = 'user', moved_mentions = '{}', updated_at = now() WHERE id = $1`, r.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM graph_corrections WHERE from_review = $1`, r.ID); err != nil {
			return err
		}
		if err := copyMarks(ctx, tx, from, r.EntityB, r.UpdatedAt); err != nil {
			return err
		}
		if err := forgetMoved(ctx, tx, r.Moved, r.UpdatedAt); err != nil {
			return err
		}
		touched := append(from, r.EntityA, r.EntityB)
		if err := rebuildKeys(ctx, tx, touched); err != nil {
			return err
		}
		if err := markChanged(ctx, tx, r.Moved); err != nil {
			return err
		}
		return dropOrphans(ctx, tx, touched)
	})
}

// SeparateDocument gives a document's mention its own entity: the automatic
// match was wrong. It returns the new entity.
func (s *Store) SeparateDocument(ctx context.Context, entityID, documentID string, sections []string) (string, error) {
	newID := uuid.NewString()
	err := s.inTx(ctx, func(tx *sqlx.Tx) error {
		scope, err := lockEntity(ctx, tx, entityID)
		if err != nil {
			return err
		}
		var here, elsewhere int
		if err := tx.QueryRowxContext(ctx, `
			SELECT count(*) FILTER (WHERE document_id = $2 AND section_id = ANY($3)), count(*) FILTER (WHERE document_id <> $2)
			FROM graph_mentions WHERE entity_id = $1`, entityID, documentID, pq.Array(sections)).Scan(&here, &elsewhere); err != nil {
			return err
		}
		if here == 0 {
			return ErrNotFound
		}
		if elsewhere == 0 {
			return ErrDecided // it is the only file already
		}
		var as struct {
			Kind Kind   `db:"kind"`
			Name string `db:"raw_name"`
		}
		if err := tx.GetContext(ctx, &as, `
			SELECT e.kind, m.raw_name FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id
			WHERE m.entity_id = $1 AND m.document_id = $2 LIMIT 1`, entityID, documentID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO graph_entities (id, scope, kind, name, norm_name) VALUES ($1, $2, $3, $4, $5)`,
			newID, scope, as.Kind, as.Name, thing{names: NameForms(as.Kind, as.Name)}.main()); err != nil {
			return err
		}
		var moved []string
		if err := tx.SelectContext(ctx, &moved, `
			UPDATE graph_mentions SET entity_id = $1, matched_by = 'user' WHERE entity_id = $2 AND document_id = $3 RETURNING id`,
			newID, entityID, documentID); err != nil {
			return err
		}
		if err := copyMarks(ctx, tx, []string{entityID}, newID, time.Time{}); err != nil {
			return err
		}
		if err := forgetMoved(ctx, tx, moved, time.Time{}); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO graph_match_reviews (id, scope, entity_a, entity_b, reasons, status, decided_by)
			VALUES ($1, $2, $3, $4, '{"Separated by you"}', 'separate', 'user')`, uuid.NewString(), scope, entityID, newID); err != nil {
			return err
		}
		if err := rebuildKeys(ctx, tx, []string{entityID, newID}); err != nil {
			return err
		}
		if err := markChanged(ctx, tx, moved); err != nil {
			return err
		}
		return dropOrphans(ctx, tx, []string{entityID})
	})
	return newID, err
}

// lockEntity locks the scope of an entity and returns it.
func lockEntity(ctx context.Context, tx *sqlx.Tx, id string) (string, error) {
	var scope string
	err := tx.GetContext(ctx, &scope, `SELECT scope FROM graph_entities WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return scope, lockScope(ctx, tx, scope)
}

// Actions of a correction.
const (
	ActionHide    = "hide"
	ActionConfirm = "confirm"
	ActionClear   = "clear"
)

// Correct records that a connection is wrong or right, or takes that back. It
// is kept by entity, so reading the file again does not undo it.
func (s *Store) Correct(ctx context.Context, factID string, sections []string, action string) error {
	return s.inTx(ctx, func(tx *sqlx.Tx) error {
		var f struct {
			Scope   string `db:"scope"`
			Subject string `db:"subject"`
			Type    string `db:"type"`
			Object  string `db:"object"`
		}
		err := tx.GetContext(ctx, &f, `
			SELECT e.scope, a.entity_id AS subject, f.type, b.entity_id AS object
			FROM graph_facts f JOIN graph_mentions a ON a.id = f.subject_mention JOIN graph_mentions b ON b.id = f.object_mention
			JOIN graph_entities e ON e.id = a.entity_id
			WHERE f.id = $1 AND f.section_id = ANY($2)`, factID, pq.Array(sections))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if action == ActionClear {
			_, err = tx.ExecContext(ctx, `
				DELETE FROM graph_corrections WHERE subject_entity = $1 AND type = $2 AND object_entity = $3`, f.Subject, f.Type, f.Object)
		} else {
			_, err = tx.ExecContext(ctx, `
				INSERT INTO graph_corrections (scope, subject_entity, type, object_entity, action) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (subject_entity, type, object_entity) DO UPDATE SET action = EXCLUDED.action, from_review = '', created_at = now()`,
				f.Scope, f.Subject, f.Type, f.Object, action)
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE graph_documents SET in_graph = FALSE, revision = revision + 1 WHERE document_id IN (
				SELECT f.document_id FROM graph_facts f JOIN graph_mentions a ON a.id = f.subject_mention JOIN graph_mentions b ON b.id = f.object_mention
				WHERE a.entity_id = $1 AND f.type = $2 AND b.entity_id = $3)`, f.Subject, f.Type, f.Object)
		return err
	})
}
