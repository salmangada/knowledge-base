package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

type EvalJobRepository interface {
	Create(ctx context.Context, job *models.EvalJob) error
	GetByID(ctx context.Context, id string) (*models.EvalJob, error)
	ListByUserID(ctx context.Context, userID string) ([]*models.EvalJob, error)
	Update(ctx context.Context, job *models.EvalJob) error
	// Delete removes a finished (completed or failed) job of the user. It
	// reports false when there is no such job.
	Delete(ctx context.Context, id, userID string) (bool, error)
	// FailInterrupted marks queued or running jobs failed and returns how many.
	FailInterrupted(ctx context.Context, reason string) (int64, error)
}

type evalJobRepository struct {
	db *sqlx.DB
}

func NewEvalJobRepository(db *sqlx.DB) EvalJobRepository {
	return &evalJobRepository{db: db}
}

const evalJobColumns = `id, user_id, kb_ids, dataset, status, COALESCE(report::text, '') AS report, error,
	dataset_name, query_count, kb_names::text AS kb_names, created_at, updated_at`

func (r *evalJobRepository) Create(ctx context.Context, job *models.EvalJob) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO eval_jobs (id, user_id, kb_ids, dataset, status, report, error,
		                       dataset_name, query_count, kb_names, created_at, updated_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, NULL, '', $6, $7, COALESCE(NULLIF($8, ''), '[]')::jsonb, NOW(), NOW())`,
		job.ID, job.UserID, job.KBIDs, job.Dataset, job.Status, job.DatasetName, job.QueryCount, job.KBNames)
	return err
}

func (r *evalJobRepository) GetByID(ctx context.Context, id string) (*models.EvalJob, error) {
	var job models.EvalJob
	err := r.db.GetContext(ctx, &job,
		`SELECT `+evalJobColumns+` FROM eval_jobs WHERE id = $1`, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &job, nil
}

func (r *evalJobRepository) ListByUserID(ctx context.Context, userID string) ([]*models.EvalJob, error) {
	var jobs []*models.EvalJob
	err := r.db.SelectContext(ctx, &jobs,
		`SELECT `+evalJobColumns+` FROM eval_jobs WHERE user_id = $1 ORDER BY created_at DESC LIMIT 20`, userID)
	return jobs, err
}

func (r *evalJobRepository) Update(ctx context.Context, job *models.EvalJob) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE eval_jobs
		   SET status = $1, report = NULLIF($2, '')::jsonb, error = $3, updated_at = NOW()
		 WHERE id = $4`,
		job.Status, job.Report, job.Error, job.ID)
	return err
}

func (r *evalJobRepository) Delete(ctx context.Context, id, userID string) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM eval_jobs WHERE id = $1 AND user_id = $2 AND status IN ('completed', 'failed')`, id, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *evalJobRepository) FailInterrupted(ctx context.Context, reason string) (int64, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE eval_jobs
		   SET status = 'failed', error = $1, updated_at = NOW()
		 WHERE status IN ('pending', 'processing')`, reason)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
