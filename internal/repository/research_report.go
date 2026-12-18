package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

type ResearchReportRepository interface {
	Create(ctx context.Context, r *models.ResearchReport) error
	GetByID(ctx context.Context, id string) (*models.ResearchReport, error)
	// ListByUserID returns newest first; ReportMD is left empty.
	ListByUserID(ctx context.Context, userID string, limit int) ([]*models.ResearchReport, error)
	// SetStatus sets completed_at for completed, failed and cancelled.
	SetStatus(ctx context.Context, id, status, errMsg string) error
	SaveOutline(ctx context.Context, id, title, outlineJSON string) error
	// SaveResult also sets status to completed.
	SaveResult(ctx context.Context, id, title, md, sourcesJSON, statsJSON string) error
	Delete(ctx context.Context, id string) error
	// MarkInterrupted fails every queued or running report (server restart).
	MarkInterrupted(ctx context.Context) (int64, error)
	AppendEvent(ctx context.Context, e *models.ResearchEvent) error
	// EventsAfter returns events with seq > after, ascending.
	EventsAfter(ctx context.Context, reportID string, after int) ([]*models.ResearchEvent, error)
}

type researchReportRepository struct {
	db *sqlx.DB
}

func NewResearchReportRepository(db *sqlx.DB) ResearchReportRepository {
	return &researchReportRepository{db: db}
}

func researchCols(reportMD string) string {
	return `id, user_id, query, title, preset, sources_mode, kb_ids::text AS kb_ids,
	search_provider, llm_provider, llm_model, status, COALESCE(outline::text, '') AS outline,
	` + reportMD + ` AS report_md, sources::text AS sources, stats::text AS stats, error,
	created_at, updated_at, completed_at`
}

func (r *researchReportRepository) Create(ctx context.Context, rep *models.ResearchReport) error {
	kb := rep.KBIDs
	if kb == "" {
		kb = "[]"
	}
	// The database clock is the source of truth for the timestamps.
	return r.db.QueryRowContext(ctx, `
		INSERT INTO research_reports
		  (id, user_id, query, preset, sources_mode, kb_ids, search_provider, llm_provider, llm_model, status)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, 'queued')
		RETURNING created_at, updated_at`,
		rep.ID, rep.UserID, rep.Query, rep.Preset, rep.SourcesMode, kb,
		rep.SearchProvider, rep.LLMProvider, rep.LLMModel).Scan(&rep.CreatedAt, &rep.UpdatedAt)
}

func (r *researchReportRepository) GetByID(ctx context.Context, id string) (*models.ResearchReport, error) {
	var rep models.ResearchReport
	err := r.db.GetContext(ctx, &rep,
		`SELECT `+researchCols("report_md")+` FROM research_reports WHERE id = $1`, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &rep, nil
}

func (r *researchReportRepository) ListByUserID(ctx context.Context, userID string, limit int) ([]*models.ResearchReport, error) {
	var reps []*models.ResearchReport
	err := r.db.SelectContext(ctx, &reps,
		`SELECT `+researchCols("''")+` FROM research_reports
		  WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2`, userID, limit)
	return reps, err
}

func (r *researchReportRepository) SetStatus(ctx context.Context, id, status, errMsg string) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE research_reports
		   SET status = $1::text, error = $2, updated_at = NOW(),
		       completed_at = CASE WHEN $1::text IN ('completed','failed','cancelled') THEN NOW() ELSE completed_at END
		 WHERE id = $3`, status, errMsg, id)
	return err
}

func (r *researchReportRepository) SaveOutline(ctx context.Context, id, title, outlineJSON string) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE research_reports SET title = $1, outline = $2::jsonb, updated_at = NOW() WHERE id = $3`,
		title, outlineJSON, id)
	return err
}

func (r *researchReportRepository) SaveResult(ctx context.Context, id, title, md, sourcesJSON, statsJSON string) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE research_reports
		   SET title = $1, report_md = $2, sources = $3::jsonb, stats = $4::jsonb,
		       status = 'completed', completed_at = NOW(), updated_at = NOW()
		 WHERE id = $5`, title, md, sourcesJSON, statsJSON, id)
	return err
}

func (r *researchReportRepository) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM research_reports WHERE id = $1`, id)
	return err
}

func (r *researchReportRepository) MarkInterrupted(ctx context.Context) (int64, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE research_reports
		   SET status = 'failed', error = 'Interrupted by a server restart',
		       completed_at = NOW(), updated_at = NOW()
		 WHERE status IN ('queued','running')`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r *researchReportRepository) AppendEvent(ctx context.Context, e *models.ResearchEvent) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO research_events (report_id, seq, type, data) VALUES ($1, $2, $3, $4::jsonb)`,
		e.ReportID, e.Seq, e.Type, e.Data)
	return err
}

func (r *researchReportRepository) EventsAfter(ctx context.Context, reportID string, after int) ([]*models.ResearchEvent, error) {
	var evs []*models.ResearchEvent
	err := r.db.SelectContext(ctx, &evs, `
		SELECT report_id, seq, type, data::text AS data, created_at
		  FROM research_events WHERE report_id = $1 AND seq > $2 ORDER BY seq ASC`, reportID, after)
	return evs, err
}
