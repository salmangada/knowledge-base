package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

type KnowledgeBaseRepository interface {
	Create(ctx context.Context, kb *models.KnowledgeBase) error
	GetByID(ctx context.Context, id string) (*models.KnowledgeBase, error)
	ListByUserID(ctx context.Context, userID string) ([]*models.KnowledgeBase, error)
	Update(ctx context.Context, kb *models.KnowledgeBase) error
	Delete(ctx context.Context, id string) error
	IncrementDocCount(ctx context.Context, id string, delta int) error
}

type knowledgeBaseRepository struct {
	db *sqlx.DB
}

func NewKnowledgeBaseRepository(db *sqlx.DB) KnowledgeBaseRepository {
	return &knowledgeBaseRepository{db: db}
}

func (r *knowledgeBaseRepository) Create(ctx context.Context, kb *models.KnowledgeBase) error {
	now := time.Now()
	kb.CreatedAt = now
	kb.UpdatedAt = now
	_, err := r.db.ExecContext(ctx, KBInsert, kb.ID, kb.UserID, kb.Name, kb.Description, kb.DocCount, kb.CreatedAt, kb.UpdatedAt)
	return err
}

func (r *knowledgeBaseRepository) GetByID(ctx context.Context, id string) (*models.KnowledgeBase, error) {
	var kb models.KnowledgeBase
	err := r.db.GetContext(ctx, &kb, KBSelectByID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &kb, nil
}

func (r *knowledgeBaseRepository) ListByUserID(ctx context.Context, userID string) ([]*models.KnowledgeBase, error) {
	var kbs []*models.KnowledgeBase
	err := r.db.SelectContext(ctx, &kbs, KBSelectByUserID, userID)
	return kbs, err
}

func (r *knowledgeBaseRepository) Update(ctx context.Context, kb *models.KnowledgeBase) error {
	kb.UpdatedAt = time.Now()
	_, err := r.db.ExecContext(ctx, KBUpdate, kb.Name, kb.Description, kb.DocCount, kb.UpdatedAt, kb.ID)
	return err
}

func (r *knowledgeBaseRepository) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, KBSoftDelete, time.Now(), id)
	return err
}

func (r *knowledgeBaseRepository) IncrementDocCount(ctx context.Context, id string, delta int) error {
	_, err := r.db.ExecContext(ctx, KBIncrementDocCount, delta, time.Now(), id)
	return err
}
