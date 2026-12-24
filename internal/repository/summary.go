package repository

import (
	"context"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

// SummaryRepository stores document summaries: one per document (in
// documents.summary) and one per section (document_sections).
type SummaryRepository interface {
	// ListSections returns a document's section summaries in order.
	ListSections(ctx context.Context, docID string) ([]*models.DocumentSection, error)
	// SaveSection stores one section summary; an existing one is kept, so a
	// resumed stage never rewrites finished sections.
	SaveSection(ctx context.Context, sec *models.DocumentSection) error
	// SaveDocumentSummary stores the document summary while the caller still
	// holds the processing lease, else ErrLeaseLost.
	SaveDocumentSummary(ctx context.Context, docID, token, summary string) error
	// CopyFrom gives dst (leased with token) the sections and summary of
	// src, a ready copy of the same file. It reports false, copying nothing,
	// when src has no summary.
	CopyFrom(ctx context.Context, srcID, dstID, token string) (bool, error)
	// DeleteByDocumentID removes a document's sections and clears its summary.
	DeleteByDocumentID(ctx context.Context, docID string) error
}

type summaryRepository struct {
	db *sqlx.DB
}

func NewSummaryRepository(db *sqlx.DB) SummaryRepository {
	return &summaryRepository{db: db}
}

const (
	sectionColumns = "document_id, seq, title, first_chunk, last_chunk, summary, created_at"

	SectionSelectByDoc = `SELECT ` + sectionColumns + ` FROM document_sections WHERE document_id = $1 ORDER BY seq`

	SectionInsert = `
		INSERT INTO document_sections (document_id, seq, title, first_chunk, last_chunk, summary)
		VALUES (:document_id, :seq, :title, :first_chunk, :last_chunk, :summary)
		ON CONFLICT (document_id, seq) DO NOTHING`

	DocSetSummary = `UPDATE documents SET summary = $3, updated_at = now() WHERE ` + leaseHeld

	// DocCopySummary copies the summary of $3 to the leased document $1; it
	// updates nothing when $3 has none.
	DocCopySummary = `
		UPDATE documents d SET summary = src.summary, updated_at = now()
		FROM documents src
		WHERE src.id = $3 AND src.summary <> ''
			AND d.id = $1 AND d.lease_token = $2 AND d.status = 'processing' AND d.deleted_at IS NULL`

	SectionCopy = `
		INSERT INTO document_sections (document_id, seq, title, first_chunk, last_chunk, summary)
		SELECT $2, seq, title, first_chunk, last_chunk, summary FROM document_sections WHERE document_id = $1
		ON CONFLICT (document_id, seq) DO NOTHING`

	SectionDeleteByDoc = `DELETE FROM document_sections WHERE document_id = $1`
	DocClearSummary    = `UPDATE documents SET summary = '' WHERE id = $1`
)

func (r *summaryRepository) ListSections(ctx context.Context, docID string) ([]*models.DocumentSection, error) {
	var out []*models.DocumentSection
	err := r.db.SelectContext(ctx, &out, SectionSelectByDoc, docID)
	return out, err
}

func (r *summaryRepository) SaveSection(ctx context.Context, sec *models.DocumentSection) error {
	_, err := r.db.NamedExecContext(ctx, SectionInsert, sec)
	return err
}

func (r *summaryRepository) SaveDocumentSummary(ctx context.Context, docID, token, summary string) error {
	res, err := r.db.ExecContext(ctx, DocSetSummary, docID, token, summary)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (r *summaryRepository) CopyFrom(ctx context.Context, srcID, dstID, token string) (bool, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	// The summary first: it fails for a lost lease, and reports whether the
	// source has a summary at all.
	res, err := tx.ExecContext(ctx, DocCopySummary, dstID, token, srcID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		var held bool
		if err := tx.GetContext(ctx, &held, `SELECT EXISTS (SELECT 1 FROM documents WHERE `+leaseHeld+`)`, dstID, token); err != nil {
			return false, err
		}
		if !held {
			return false, ErrLeaseLost
		}
		return false, nil // the source has no summary
	}
	if _, err := tx.ExecContext(ctx, SectionCopy, srcID, dstID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (r *summaryRepository) DeleteByDocumentID(ctx context.Context, docID string) error {
	if _, err := r.db.ExecContext(ctx, SectionDeleteByDoc, docID); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, DocClearSummary, docID)
	return err
}
