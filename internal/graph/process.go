package graph

import (
	"context"
	"fmt"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// Builder turns a section's parsed documents into its graph.
type Builder struct {
	store *Store
	sync  *Syncer // nil without a graph database
	// confirmCalls is how many model calls a document may need before its
	// owner is asked; 0 never asks.
	confirmCalls int
}

func NewBuilder(store *Store, sync *Syncer, confirmCalls int) *Builder {
	return &Builder{store: store, sync: sync, confirmCalls: confirmCalls}
}

// Job is one document to read, with the owner's model.
type Job struct {
	DocumentID string
	SectionID  string
	Title      string
	Chunks     []*models.Chunk
	Client     llm.Client
	Model      string // "" for the provider's default
	Approved   bool   // the owner agreed to the cost
}

// NeedsApproval means a document needs more model calls than are made
// without asking its owner.
type NeedsApproval struct{ Calls int }

func (e *NeedsApproval) Error() string {
	return fmt.Sprintf("needs about %d model calls", e.Calls)
}

// Extract reads the document and keeps each part's result, so a retry pays
// only for what is missing.
func (b *Builder) Extract(ctx context.Context, job Job) (Extraction, error) {
	sec, err := b.store.SectionByID(ctx, job.SectionID)
	if err != nil {
		return Extraction{}, err
	}
	return b.read(ctx, sec, job)
}

func (b *Builder) read(ctx context.Context, sec Section, job Job) (Extraction, error) {
	parts := Windows(job.Chunks)
	if b.confirmCalls > 0 && !job.Approved && len(parts) > b.confirmCalls {
		done, err := b.store.CountWindows(ctx, job.DocumentID)
		if err != nil {
			return Extraction{}, err
		}
		if left := len(parts) - done; left > b.confirmCalls {
			return Extraction{}, &NeedsApproval{Calls: left}
		}
	}
	reader := Reader{Client: job.Client, Model: job.Model, Schema: sec.Schema}
	return reader.ReadDocument(ctx, job.Title, parts, windows{db: b.store.db, documentID: job.DocumentID})
}

// Connect matches what was read to what is known and saves it.
func (b *Builder) Connect(ctx context.Context, job Job) (SaveResult, error) {
	sec, err := b.store.SectionByID(ctx, job.SectionID)
	if err != nil {
		return SaveResult{}, err
	}
	e, err := b.read(ctx, sec, job) // the saved results of Extract
	if err != nil {
		return SaveResult{}, err
	}
	decisions, err := b.store.Decide(ctx, job.Client, job.Model, sec, job.DocumentID, e)
	if err != nil {
		return SaveResult{}, err
	}
	res, err := b.store.SaveDocument(ctx, sec, job.DocumentID, e, decisions)
	if err == nil {
		b.sync.Wake()
	}
	return res, err
}

// Forget drops what was read, so that the document is read anew.
func (b *Builder) Forget(ctx context.Context, documentID string) error {
	return b.store.ForgetWindows(ctx, documentID)
}

// Remove takes a deleted document out of the graph.
func (b *Builder) Remove(ctx context.Context, documentID string) error {
	err := b.store.RemoveDocument(ctx, documentID)
	if err == nil {
		b.sync.Wake()
	}
	return err
}

// Sweep removes what deleted documents left behind when their removal
// stopped halfway. It returns how many there were.
func (b *Builder) Sweep(ctx context.Context) (int, error) {
	var ids []string
	if err := b.store.db.SelectContext(ctx, &ids, `
		SELECT g.document_id FROM graph_documents g LEFT JOIN documents d ON d.id = g.document_id
		WHERE NOT g.removed AND (d.id IS NULL OR d.deleted_at IS NOT NULL)`); err != nil {
		return 0, err
	}
	// Parts of files that were deleted before they were saved.
	if _, err := b.store.db.ExecContext(ctx, `
		DELETE FROM graph_windows w WHERE NOT EXISTS (SELECT 1 FROM documents d WHERE d.id = w.document_id AND d.deleted_at IS NULL)`); err != nil {
		return 0, err
	}
	for i, id := range ids {
		if err := b.Remove(ctx, id); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}
