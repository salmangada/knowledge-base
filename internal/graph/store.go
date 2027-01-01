package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Store keeps sections, mentions, entities and facts in Postgres.
type Store struct{ db *sqlx.DB }

func NewStore(db *sqlx.DB) *Store { return &Store{db: db} }

// inTx runs fn in a transaction.
func (s *Store) inTx(ctx context.Context, fn func(tx *sqlx.Tx) error) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // after a commit this does nothing
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// lockScope makes changes to one owner's entities wait for each other, so two
// files processed at once agree on which entity a name is.
func lockScope(ctx context.Context, tx *sqlx.Tx, scope string) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('graph:' || $1))`, scope)
	return err
}

type sectionRow struct {
	Section
	SchemaJSON []byte `db:"schema_json"`
}

const sectionSelect = `
	SELECT k.id, k.user_id AS userid, k.name, k.description, k.created_at AS createdat,
		s.template, s.schema AS schema_json, s.schema_version AS schemaversion, s.link_across AS linkacross
	FROM knowledge_bases k JOIN graph_sections s ON s.section_id = k.id
	WHERE k.type = 'graph' AND k.deleted_at IS NULL`

func (r sectionRow) section() (Section, error) {
	out := r.Section
	if err := json.Unmarshal(r.SchemaJSON, &out.Schema); err != nil {
		return out, fmt.Errorf("types of section %s: %w", out.ID, err)
	}
	out.Counts = map[string]int{}
	return out, nil
}

// CreateSection stores a new section.
func (s *Store) CreateSection(ctx context.Context, sec Section) error {
	schema, err := json.Marshal(sec.Schema)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_bases (id, user_id, name, description, type, doc_count, created_at, updated_at)
			VALUES ($1, $2, $3, $4, 'graph', 0, now(), now())`, sec.ID, sec.UserID, sec.Name, sec.Description); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO graph_sections (section_id, template, schema, schema_version, link_across)
			VALUES ($1, $2, $3, 1, $4)`, sec.ID, sec.Template, schema, sec.LinkAcross)
		return err
	})
}

// SectionByID returns a section whoever owns it, for background work.
func (s *Store) SectionByID(ctx context.Context, id string) (Section, error) {
	var row sectionRow
	err := s.db.GetContext(ctx, &row, sectionSelect+` AND k.id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Section{}, ErrNotFound
	}
	if err != nil {
		return Section{}, err
	}
	return row.section()
}

// ListSections returns the given sections with their counts, newest first.
// allowed is every section the user may see: a question can have its other
// side in one that is not listed.
func (s *Store) ListSections(ctx context.Context, allowed, ids []string) ([]Section, error) {
	var rows []sectionRow
	if err := s.db.SelectContext(ctx, &rows, sectionSelect+` AND k.id = ANY($1) ORDER BY k.created_at DESC`, pq.Array(ids)); err != nil {
		return nil, err
	}
	out := make([]Section, len(rows))
	at := map[string]*Section{}
	for i, row := range rows {
		sec, err := row.section()
		if err != nil {
			return nil, err
		}
		out[i] = sec
		at[sec.ID] = &out[i]
	}

	var files []struct {
		ID       string `db:"id"`
		Files    int    `db:"files"`
		Outdated int    `db:"outdated"`
		Calls    int    `db:"calls"`
	}
	if err := s.db.SelectContext(ctx, &files, `
		SELECT d.knowledge_base_id AS id, count(*) AS files,
			count(*) FILTER (WHERE g.schema_version < s.schema_version) AS outdated,
			COALESCE(sum((SELECT count(*) FROM graph_windows w WHERE w.document_id = d.id)) FILTER (WHERE g.schema_version < s.schema_version), 0) AS calls
		FROM documents d JOIN graph_sections s ON s.section_id = d.knowledge_base_id
		LEFT JOIN graph_documents g ON g.document_id = d.id AND NOT g.removed
		WHERE d.knowledge_base_id = ANY($1) AND d.deleted_at IS NULL
		GROUP BY d.knowledge_base_id`, pq.Array(ids)); err != nil {
		return nil, err
	}
	for _, f := range files {
		if sec := at[f.ID]; sec != nil {
			sec.Files, sec.Outdated, sec.OutdatedCalls = f.Files, f.Outdated, f.Calls
		}
	}

	var counts []struct {
		ID   string `db:"section_id"`
		Type string `db:"type"`
		N    int    `db:"n"`
	}
	if err := s.db.SelectContext(ctx, &counts, `
		SELECT section_id, type, count(DISTINCT entity_id) AS n
		FROM graph_mentions WHERE section_id = ANY($1) GROUP BY section_id, type`, pq.Array(ids)); err != nil {
		return nil, err
	}
	for _, c := range counts {
		if sec := at[c.ID]; sec != nil {
			sec.Counts[c.Type] = c.N
		}
	}

	var reviews []struct {
		ID string `db:"section_id"`
		N  int    `db:"n"`
	}
	if err := s.db.SelectContext(ctx, &reviews, `
		SELECT m.section_id, count(DISTINCT r.id) AS n
		FROM graph_match_reviews r JOIN graph_mentions m ON m.entity_id IN (r.entity_a, r.entity_b)
		WHERE r.status = 'open' AND m.section_id = ANY($1)
			AND EXISTS (SELECT 1 FROM graph_mentions a WHERE a.entity_id = r.entity_a)
			AND EXISTS (SELECT 1 FROM graph_mentions b WHERE b.entity_id = r.entity_b)
			AND NOT EXISTS (SELECT 1 FROM graph_mentions o WHERE o.entity_id IN (r.entity_a, r.entity_b) AND o.section_id <> ALL($2))
		GROUP BY m.section_id`, pq.Array(ids), pq.Array(allowed)); err != nil {
		return nil, err
	}
	for _, r := range reviews {
		if sec := at[r.ID]; sec != nil {
			sec.Reviews = r.N
		}
	}
	return out, nil
}

// UpdateSection changes a section's name, description and sharing. Sharing
// decides where its entities live, so it can change only while it is empty.
func (s *Store) UpdateSection(ctx context.Context, id, name, description string, linkAcross bool) error {
	return s.inTx(ctx, func(tx *sqlx.Tx) error {
		var now bool
		if err := tx.GetContext(ctx, &now, `SELECT link_across FROM graph_sections WHERE section_id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		if now != linkAcross {
			var files int
			if err := tx.GetContext(ctx, &files, `SELECT count(*) FROM documents WHERE knowledge_base_id = $1 AND deleted_at IS NULL`, id); err != nil {
				return err
			}
			if files > 0 {
				return ErrSectionInUse
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE knowledge_bases SET name = $2, description = $3, updated_at = now() WHERE id = $1`, id, name, description); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE graph_sections SET link_across = $2, updated_at = now() WHERE section_id = $1`, id, linkAcross)
		return err
	})
}

// UpdateSchema saves new types; the files read so far become outdated.
func (s *Store) UpdateSchema(ctx context.Context, id string, schema Schema) error {
	data, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE graph_sections SET schema = $2, schema_version = schema_version + 1, updated_at = now()
		WHERE section_id = $1 AND schema <> $2::jsonb`, id, data)
	return err
}

// OutdatedDocuments lists the section's finished files read with older types.
func (s *Store) OutdatedDocuments(ctx context.Context, sectionID string) ([]string, error) {
	var ids []string
	err := s.db.SelectContext(ctx, &ids, `
		SELECT d.id FROM documents d JOIN graph_documents g ON g.document_id = d.id JOIN graph_sections s ON s.section_id = d.knowledge_base_id
		WHERE d.knowledge_base_id = $1 AND d.deleted_at IS NULL AND d.status = 'ready' AND g.schema_version < s.schema_version`, sectionID)
	return ids, err
}

// windows keeps the model's results for one document (WindowStore).
type windows struct {
	db         *sqlx.DB
	documentID string
}

func (w windows) LoadWindow(ctx context.Context, no int, hash string) (*Extraction, error) {
	var data []byte
	err := w.db.GetContext(ctx, &data, `
		SELECT result FROM graph_windows WHERE document_id = $1 AND window_no = $2 AND input_hash = $3`, w.documentID, no, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var e Extraction
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

func (w windows) SaveWindow(ctx context.Context, no int, hash string, e Extraction) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = w.db.ExecContext(ctx, `
		INSERT INTO graph_windows (document_id, window_no, input_hash, result) VALUES ($1, $2, $3, $4)
		ON CONFLICT (document_id, window_no) DO UPDATE SET input_hash = EXCLUDED.input_hash, result = EXCLUDED.result`,
		w.documentID, no, hash, data)
	return err
}

// ForgetWindows drops the saved results, so the document is read again.
func (s *Store) ForgetWindows(ctx context.Context, documentID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM graph_windows WHERE document_id = $1`, documentID)
	return err
}

// CountWindows returns how many windows of a document are read.
func (s *Store) CountWindows(ctx context.Context, documentID string) (int, error) {
	var n int
	err := s.db.GetContext(ctx, &n, `SELECT count(*) FROM graph_windows WHERE document_id = $1`, documentID)
	return n, err
}
