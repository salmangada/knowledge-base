package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

type DocumentRepository interface {
	Create(ctx context.Context, doc *models.Document) error
	GetByID(ctx context.Context, id string) (*models.Document, error)
	ListByKnowledgeBase(ctx context.Context, kbID string, page, pageSize int) ([]*models.Document, int64, error)
	UpdateStatus(ctx context.Context, id string, status models.DocumentStatus, errMsg string) error
	UpdateChunkCount(ctx context.Context, id string, count int) error
	Delete(ctx context.Context, id string) error
}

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
