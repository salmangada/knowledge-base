package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

// FeedbackRepository stores what users think of answers, and the evaluation
// questions they make from it. Methods return ErrNotFound for rows that are
// missing or another user's.
type FeedbackRepository interface {
	Save(ctx context.Context, userID, messageID string, rating models.Rating, reason string) error
	Delete(ctx context.Context, userID, messageID string) error
	// ListToReview returns the answers rated down that are not in the golden
	// set yet, newest first.
	ListToReview(ctx context.Context, userID string) ([]*models.Feedback, error)
	// AddGolden saves q, made from the feedback on messageID.
	AddGolden(ctx context.Context, q *models.GoldenQuestion, messageID string) error
	ListGolden(ctx context.Context, userID string) ([]*models.GoldenQuestion, error)
	DeleteGolden(ctx context.Context, userID, id string) error
}

type feedbackRepository struct {
	db *sqlx.DB
}

func NewFeedbackRepository(db *sqlx.DB) FeedbackRepository {
	return &feedbackRepository{db: db}
}

// oneRow turns a statement that changed nothing into ErrNotFound.
func oneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNotFound
}

func (r *feedbackRepository) Save(ctx context.Context, userID, messageID string, rating models.Rating, reason string) error {
	return oneRow(r.db.ExecContext(ctx, FeedbackUpsert, userID, messageID, rating, reason))
}

func (r *feedbackRepository) Delete(ctx context.Context, userID, messageID string) error {
	return oneRow(r.db.ExecContext(ctx, FeedbackDelete, userID, messageID))
}

func (r *feedbackRepository) ListToReview(ctx context.Context, userID string) ([]*models.Feedback, error) {
	list := []*models.Feedback{}
	err := r.db.SelectContext(ctx, &list, FeedbackSelectToReview, userID)
	return list, err
}

func (r *feedbackRepository) AddGolden(ctx context.Context, q *models.GoldenQuestion, messageID string) error {
	err := r.db.QueryRowxContext(ctx, GoldenInsertFromFeedback, q.ID, q.UserID, q.Query, q.Evidence, messageID).
		Scan(&q.KnowledgeBaseIDs, &q.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (r *feedbackRepository) ListGolden(ctx context.Context, userID string) ([]*models.GoldenQuestion, error) {
	list := []*models.GoldenQuestion{}
	err := r.db.SelectContext(ctx, &list, GoldenSelectByUser, userID)
	return list, err
}

func (r *feedbackRepository) DeleteGolden(ctx context.Context, userID, id string) error {
	return oneRow(r.db.ExecContext(ctx, GoldenDelete, userID, id))
}
