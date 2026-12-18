package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/models"
)

type DocumentRepository interface {
	Create(ctx context.Context, doc *models.Document) error
	GetByID(ctx context.Context, id string) (*models.Document, error)
	ListByKnowledgeBase(ctx context.Context, kbID string, page, pageSize int) ([]*models.Document, int64, error)
	UpdateStatus(ctx context.Context, id string, status models.DocumentStatus, errMsg string) error
	UpdateChunkCount(ctx context.Context, id string, count int) error
	Delete(ctx context.Context, id string) error
	// ListByUserAndStatus lists a user's documents in a status; kbID "" means all knowledge bases.
	ListByUserAndStatus(ctx context.Context, userID, kbID string, status models.DocumentStatus) ([]*models.Document, error)
	// SetStatusIf atomically moves a document to `to` only if its status is one of `from`.
	// It reports whether the transition happened.
	SetStatusIf(ctx context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error)
	// MarkInterrupted fails every pending or processing document, returning how many.
	MarkInterrupted(ctx context.Context) (int64, error)
}

// InterruptedMessage is stored on documents cut off by a server restart.
const InterruptedMessage = "Interrupted by a server restart"

type documentRepository struct {
	db *sqlx.DB
}

func NewDocumentRepository(db *sqlx.DB) DocumentRepository {
	return &documentRepository{db: db}
}

func (r *documentRepository) Create(ctx context.Context, doc *models.Document) error {
	now := time.Now()
	doc.CreatedAt = now
	doc.UpdatedAt = now
	_, err := r.db.ExecContext(ctx, DocInsert, doc.ID, doc.KnowledgeBaseID, doc.UserID, doc.Title, doc.FileName, doc.FileType, doc.FileSize, doc.FilePath, doc.Status, doc.ErrorMessage, doc.ChunkCount, doc.CreatedAt, doc.UpdatedAt)
	return err
}

func (r *documentRepository) GetByID(ctx context.Context, id string) (*models.Document, error) {
	var doc models.Document
	err := r.db.GetContext(ctx, &doc, DocSelectByID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &doc, nil
}

func (r *documentRepository) ListByKnowledgeBase(ctx context.Context, kbID string, page, pageSize int) ([]*models.Document, int64, error) {
	var total int64
	err := r.db.GetContext(ctx, &total, DocCountByKB, kbID)
	if err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	var docs []*models.Document
	err = r.db.SelectContext(ctx, &docs, DocSelectByKB, kbID, pageSize, offset)
	return docs, total, err
}

func (r *documentRepository) UpdateStatus(ctx context.Context, id string, status models.DocumentStatus, errMsg string) error {
	_, err := r.db.ExecContext(ctx, DocUpdateStatus, status, errMsg, time.Now(), id)
	return err
}

func (r *documentRepository) UpdateChunkCount(ctx context.Context, id string, count int) error {
	_, err := r.db.ExecContext(ctx, DocUpdateChunkCount, count, time.Now(), id)
	return err
}

func (r *documentRepository) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, DocSoftDelete, time.Now(), id)
	return err
}

func (r *documentRepository) ListByUserAndStatus(ctx context.Context, userID, kbID string, status models.DocumentStatus) ([]*models.Document, error) {
	var docs []*models.Document
	err := r.db.SelectContext(ctx, &docs, DocSelectByUserAndStatus, userID, status, kbID)
	return docs, err
}

func (r *documentRepository) SetStatusIf(ctx context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error) {
	froms := make([]string, len(from))
	for i, f := range from {
		froms[i] = string(f)
	}
	res, err := r.db.ExecContext(ctx, DocSetStatusIf, to, time.Now(), id, pq.Array(froms))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *documentRepository) MarkInterrupted(ctx context.Context) (int64, error) {
	res, err := r.db.ExecContext(ctx, DocMarkInterrupted, InterruptedMessage, time.Now())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
