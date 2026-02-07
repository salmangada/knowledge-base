package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

type ChunkRepository interface {
	BatchCreate(ctx context.Context, chunks []*models.Chunk) error
	GetByID(ctx context.Context, id string) (*models.Chunk, error)
	ListByDocumentID(ctx context.Context, docID string) ([]*models.Chunk, error)
	ListByIDs(ctx context.Context, ids []string) ([]*models.Chunk, error)
	DeleteByDocumentID(ctx context.Context, docID string) error
}

type chunkRepository struct {
	db *sqlx.DB
}

func NewChunkRepository(db *sqlx.DB) ChunkRepository {
	return &chunkRepository{db: db}
}

func (r *chunkRepository) BatchCreate(ctx context.Context, chunks []*models.Chunk) error {
	if len(chunks) == 0 {
		return nil
	}

	now := time.Now()
	for _, chunk := range chunks {
		chunk.CreatedAt = now
	}

	_, err := r.db.NamedExecContext(ctx, ChunkInsert, chunks)
	return err
}

func (r *chunkRepository) GetByID(ctx context.Context, id string) (*models.Chunk, error) {
	var chunk models.Chunk
	err := r.db.GetContext(ctx, &chunk, ChunkSelectByID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &chunk, nil
}

func (r *chunkRepository) ListByDocumentID(ctx context.Context, docID string) ([]*models.Chunk, error) {
	var chunks []*models.Chunk
	err := r.db.SelectContext(ctx, &chunks, ChunkSelectByDocID, docID)
	return chunks, err
}

func (r *chunkRepository) ListByIDs(ctx context.Context, ids []string) ([]*models.Chunk, error) {
	if len(ids) == 0 {
		return []*models.Chunk{}, nil
	}

	query, args, err := sqlx.In(ChunkSelectByIDs, ids)
	if err != nil {
		return nil, err
	}
	query = r.db.Rebind(query)

	var chunks []*models.Chunk
	err = r.db.SelectContext(ctx, &chunks, query, args...)
	return chunks, err
}

func (r *chunkRepository) DeleteByDocumentID(ctx context.Context, docID string) error {
	_, err := r.db.ExecContext(ctx, ChunkDeleteByDocID, docID)
	return err
}
