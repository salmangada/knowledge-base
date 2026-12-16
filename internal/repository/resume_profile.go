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

type ResumeProfileRepository interface {
	Create(ctx context.Context, profile *models.ResumeProfile) error
	GetByDocumentID(ctx context.Context, docID string) (*models.ResumeProfile, error)
	ListByKnowledgeBaseID(ctx context.Context, kbID string) ([]*models.ResumeProfile, error)
	SearchByName(ctx context.Context, kbIDs []string, name string) ([]*models.ResumeProfile, error)
	Delete(ctx context.Context, id string) error
	DeleteByDocumentID(ctx context.Context, docID string) error
}

type resumeProfileRepository struct {
	db *sqlx.DB
}

func NewResumeProfileRepository(db *sqlx.DB) ResumeProfileRepository {
	return &resumeProfileRepository{db: db}
}

func (r *resumeProfileRepository) Create(ctx context.Context, profile *models.ResumeProfile) error {
	now := time.Now()
	profile.CreatedAt = now
	profile.UpdatedAt = now
	_, err := r.db.ExecContext(ctx, ResumeProfileInsert,
		profile.ID, profile.DocumentID, profile.KnowledgeBaseID,
		profile.CandidateName, profile.Email, profile.Phone, profile.Summary,
		profile.Skills, profile.Experience, profile.Education, profile.Certifications,
		profile.RawExtracted, profile.CreatedAt, profile.UpdatedAt,
	)
	return err
}

func (r *resumeProfileRepository) GetByDocumentID(ctx context.Context, docID string) (*models.ResumeProfile, error) {
	var profile models.ResumeProfile
	err := r.db.GetContext(ctx, &profile, ResumeProfileSelectByDocID, docID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &profile, nil
}

func (r *resumeProfileRepository) ListByKnowledgeBaseID(ctx context.Context, kbID string) ([]*models.ResumeProfile, error) {
	var profiles []*models.ResumeProfile
	err := r.db.SelectContext(ctx, &profiles, ResumeProfileSelectByKBID, kbID)
	return profiles, err
}

func (r *resumeProfileRepository) SearchByName(ctx context.Context, kbIDs []string, name string) ([]*models.ResumeProfile, error) {
	if len(kbIDs) == 0 || name == "" {
		return nil, nil
	}
	var profiles []*models.ResumeProfile
	err := r.db.SelectContext(ctx, &profiles, ResumeProfileSearchByName, pq.Array(kbIDs), name)
	return profiles, err
}

func (r *resumeProfileRepository) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, ResumeProfileDelete, id)
	return err
}

func (r *resumeProfileRepository) DeleteByDocumentID(ctx context.Context, docID string) error {
	_, err := r.db.ExecContext(ctx, ResumeProfileDeleteByDocID, docID)
	return err
}
