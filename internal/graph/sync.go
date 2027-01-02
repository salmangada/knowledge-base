package graph

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

const (
	syncEvery = 30 * time.Second
	syncBatch = 100
)

// Syncer copies changed documents from Postgres to the graph database. With
// the graph database down it waits and catches up later.
type Syncer struct {
	store     *Store
	index     Index
	wake      chan struct{}
	one       sync.Mutex // one pass at a time
	connected atomic.Bool
}

func NewSyncer(store *Store, index Index) *Syncer {
	return &Syncer{store: store, index: index, wake: make(chan struct{}, 1)}
}

// Connected reports whether the last pass reached the graph database.
func (y *Syncer) Connected() bool { return y != nil && y.connected.Load() }

// Finder returns what follows connections, when the graph database answers.
// It is safe on a nil Syncer.
func (y *Syncer) Finder() (Finder, bool) {
	if !y.Connected() {
		return nil, false
	}
	f, ok := y.index.(Finder)
	return f, ok
}

// Wake starts a pass now. It is safe on a nil Syncer (no graph database).
func (y *Syncer) Wake() {
	if y == nil {
		return
	}
	select {
	case y.wake <- struct{}{}:
	default: // one is already waiting
	}
}

// Run copies changes until ctx ends.
func (y *Syncer) Run(ctx context.Context) {
	tick := time.NewTicker(syncEvery)
	defer tick.Stop()
	first := true
	for {
		was := y.Connected()
		err := y.Sync(ctx)
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil && (was || first):
			log.Printf("Graph database not reachable; files are added to it later: %v", err)
		case err == nil && !was:
			log.Printf("Graph database connected")
		}
		first = false
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-y.wake:
		}
	}
}

// Sync copies every waiting document. A document that fails is left for the
// next pass; an error means the graph database itself does not answer.
func (y *Syncer) Sync(ctx context.Context) error {
	y.one.Lock()
	defer y.one.Unlock()
	if err := y.index.Prepare(ctx); err != nil {
		y.connected.Store(false)
		return err
	}
	y.connected.Store(true)
	for last := ""; ; {
		var batch []waiting
		if err := y.store.db.SelectContext(ctx, &batch, `
			SELECT document_id, removed, revision FROM graph_documents
			WHERE NOT in_graph AND document_id > $1 ORDER BY document_id LIMIT $2`, last, syncBatch); err != nil {
			log.Printf("Graph database: reading the waiting files: %v", err)
			return nil
		}
		for _, w := range batch {
			if err := y.copy(ctx, w); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if down := y.index.Prepare(ctx); down != nil {
					y.connected.Store(false)
					return down
				}
				log.Printf("Graph database: file %s: %v", w.DocumentID, err)
			}
			last = w.DocumentID
		}
		if len(batch) < syncBatch {
			return nil
		}
	}
}

type waiting struct {
	DocumentID string `db:"document_id"`
	Removed    bool   `db:"removed"`
	Revision   int    `db:"revision"`
}

// copy brings one document up to date. A change made meanwhile has a new
// revision, so the document stays waiting.
func (y *Syncer) copy(ctx context.Context, w waiting) error {
	if w.Removed {
		if err := y.index.RemoveDocument(ctx, w.DocumentID); err != nil {
			return err
		}
		_, err := y.store.db.ExecContext(ctx, `DELETE FROM graph_documents WHERE document_id = $1 AND removed AND revision = $2`, w.DocumentID, w.Revision)
		return err
	}
	d, err := y.store.indexDocument(ctx, w.DocumentID)
	if err != nil {
		return err
	}
	if err := y.index.ReplaceDocument(ctx, d); err != nil {
		return err
	}
	_, err = y.store.db.ExecContext(ctx, `UPDATE graph_documents SET in_graph = TRUE WHERE document_id = $1 AND revision = $2`, w.DocumentID, w.Revision)
	return err
}

// indexDocument loads what the graph database stores of a document: without
// connections the user marked as wrong, and without those of an entity to itself.
func (s *Store) indexDocument(ctx context.Context, id string) (IndexDocument, error) {
	d := IndexDocument{ID: id}
	tx, err := s.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return d, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowxContext(ctx, `
		SELECT g.section_id, COALESCE(NULLIF(d.title, ''), d.file_name, '') FROM graph_documents g LEFT JOIN documents d ON d.id = g.document_id
		WHERE g.document_id = $1`, id).Scan(&d.SectionID, &d.Title); err != nil {
		return d, err
	}
	if err := tx.SelectContext(ctx, &d.Entities, `
		SELECT DISTINCT e.id, e.scope, e.kind, COALESCE(NULLIF(e.chosen_name, ''), e.name) AS name FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id WHERE m.document_id = $1`, id); err != nil {
		return d, err
	}
	err = tx.SelectContext(ctx, &d.Facts, `
		SELECT f.id, a.entity_id AS subject, b.entity_id AS object, f.type, f.confidence,
			COALESCE(f.valid_from::text, '') AS valid_from, COALESCE(f.valid_to::text, '') AS valid_to, f.ongoing
		FROM graph_facts f JOIN graph_mentions a ON a.id = f.subject_mention JOIN graph_mentions b ON b.id = f.object_mention
		LEFT JOIN graph_corrections c ON c.subject_entity = a.entity_id AND c.type = f.type AND c.object_entity = b.entity_id AND c.action = 'hide'
		WHERE f.document_id = $1 AND a.entity_id <> b.entity_id AND c.action IS NULL`, id)
	return d, err
}

// Waiting counts the files the graph database does not have yet.
func (s *Store) Waiting(ctx context.Context, sections []string) (int, error) {
	var n int
	err := s.db.GetContext(ctx, &n, `
		SELECT count(*) FROM graph_documents WHERE NOT in_graph AND NOT removed AND section_id = ANY($1)`, pq.Array(sections))
	return n, err
}

// Rebuild empties the graph database and fills it again from Postgres. It
// returns how many files it holds and how many failed.
func (y *Syncer) Rebuild(ctx context.Context) (copied, failed int, err error) {
	if err := y.index.Prepare(ctx); err != nil {
		return 0, 0, err
	}
	if err := y.index.Clear(ctx); err != nil {
		return 0, 0, err
	}
	if _, err := y.store.db.ExecContext(ctx, `UPDATE graph_documents SET in_graph = FALSE, revision = revision + 1`); err != nil {
		return 0, 0, err
	}
	if err := y.Sync(ctx); err != nil {
		return 0, 0, err
	}
	err = y.store.db.QueryRowxContext(ctx, `
		SELECT count(*) FILTER (WHERE in_graph), count(*) FILTER (WHERE NOT in_graph) FROM graph_documents`).Scan(&copied, &failed)
	return copied, failed, err
}
