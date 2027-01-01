package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/models"
)

// CostPause starts the message of a document paused because of what it costs.
const CostPause = "Paused before "

type DocumentRepository interface {
	Create(ctx context.Context, doc *models.Document) error
	GetByID(ctx context.Context, id string) (*models.Document, error)
	ListByKnowledgeBase(ctx context.Context, kbID string, page, pageSize int) ([]*models.Document, int64, error)
	UpdateStatus(ctx context.Context, id string, status models.DocumentStatus, errMsg string) error
	UpdateChunkCount(ctx context.Context, id string, count int) error
	Delete(ctx context.Context, id string) error
	// AddLLMCalls adds n model calls to the document's count.
	AddLLMCalls(ctx context.Context, id string, n int64) error
	// ListAllByKnowledgeBase lists every document of a knowledge base, in any status.
	ListAllByKnowledgeBase(ctx context.Context, kbID string) ([]*models.Document, error)
	// ListInDeletedKnowledgeBases lists up to limit documents whose knowledge
	// base was deleted but whose data is still there.
	ListInDeletedKnowledgeBases(ctx context.Context, limit int) ([]*models.Document, error)
	// ListByUserAndStatus lists a user's documents in a status; kbID "" means all knowledge bases.
	ListByUserAndStatus(ctx context.Context, userID, kbID string, status models.DocumentStatus) ([]*models.Document, error)
	// SetStatusIf atomically moves a document to `to` only if its status is one of `from`.
	// It reports whether the transition happened.
	SetStatusIf(ctx context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error)
	// ResumeIf queues the document again, keeping its stage and progress.
	ResumeIf(ctx context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error)
	// StartOver queues the document to be processed from scratch.
	StartOver(ctx context.Context, id string, from []models.DocumentStatus) (bool, error)
	// RedoAfterEmbedding queues a ready document for the stages after embedding:
	// its summary, or its part of the graph.
	RedoAfterEmbedding(ctx context.Context, id string) (bool, error)
	// Pause pauses a pending or processing document with a reason.
	Pause(ctx context.Context, id, reason string) (bool, error)
	// PauseIngest is the worker holding the lease pausing the document, or
	// leaving it to wait for a key.
	PauseIngest(ctx context.Context, id, token string, status models.DocumentStatus, reason string) error
	// SetEmbeddingModel records the model the document's vectors are made with.
	SetEmbeddingModel(ctx context.Context, id, token, model string) error

	// Ingest queue. Writes that take a lease token succeed only while that
	// claim is current; otherwise they return ErrLeaseLost.

	// ClaimNext leases the next document to process for leaseFor, or returns
	// ErrNotFound when none is due. maxPerUser > 0 skips users who already
	// have that many documents processing.
	ClaimNext(ctx context.Context, leaseFor time.Duration, maxPerUser int) (*models.Document, error)
	// RenewLease extends a held lease; false means it was lost (the document
	// was deleted, restarted or taken over).
	RenewLease(ctx context.Context, id, token string, leaseFor time.Duration) (bool, error)
	SetStage(ctx context.Context, id, token string, stage models.IngestStage) error
	// AppendIngestStep adds a step to the processing trace of a document the
	// caller still leases.
	AppendIngestStep(ctx context.Context, id, token string, step models.IngestStep) error
	// CompleteIngest marks the document ready, adds it to its knowledge base's count
	// and sets notice as its message ("" = none).
	CompleteIngest(ctx context.Context, id, token string, chunkCount int, notice string) error
	// RetryIngest returns the document to pending, due again after `after`.
	RetryIngest(ctx context.Context, id, token string, after time.Duration, errMsg string) error
	FailIngest(ctx context.Context, id, token, errMsg string) error
	// ReleaseIngest returns the document to pending at once without counting
	// the attempt (graceful shutdown).
	ReleaseIngest(ctx context.Context, id, token string) error
	// CountQueued counts documents waiting for or in processing.
	CountQueued(ctx context.Context) (int64, error)

	// CheckUploadLimits reports whether one more document of size bytes fits
	// the limits. It is a quick early check and takes no lock: CreateChecked
	// checks again atomically.
	CheckUploadLimits(ctx context.Context, userID, kbID string, size int64, limits UploadLimits) error
	// CreateChecked inserts doc if it fits the limits and its content hash is
	// not already in the knowledge base. A failed document with the same hash
	// is soft-deleted and returned as replaced, so the caller can clean up its
	// chunks, vectors and file. Errors: *DuplicateError, ErrKBDocLimit,
	// ErrUserStorageLimit.
	CreateChecked(ctx context.Context, doc *models.Document, limits UploadLimits) error
	// FindReadyCopy returns the user's most recent ready document with this
	// content hash, other than excludeID, or ErrNotFound.
	FindReadyCopy(ctx context.Context, userID, contentHash, excludeID, embeddingModel string) (*models.Document, error)
}

// UploadLimits caps what a user may upload. Zero means no limit.
type UploadLimits struct {
	MaxDocsPerKB    int
	MaxBytesPerUser int64
}

var (
	// ErrKBDocLimit means the knowledge base already holds MaxDocsPerKB documents.
	ErrKBDocLimit = errors.New("knowledge base document limit reached")
	// ErrUserStorageLimit means the upload would take the user past MaxBytesPerUser.
	ErrUserStorageLimit = errors.New("user storage limit reached")
)

// DuplicateError means the knowledge base already holds a file with the same
// content. Existing is that document.
type DuplicateError struct {
	Existing *models.Document
}

func (e *DuplicateError) Error() string { return "document already exists in this knowledge base" }

// uniqueViolation is the Postgres error code for a unique index conflict.
const uniqueViolation = "23505"

// ErrLeaseLost means a worker's write was refused because it no longer holds
// the document: it was deleted, restarted, or taken over after the lease ran out.
var ErrLeaseLost = errors.New("document lease lost")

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
	return insertDoc(ctx, r.db, doc)
}

func insertDoc(ctx context.Context, ex sqlx.ExecerContext, doc *models.Document) error {
	_, err := ex.ExecContext(ctx, DocInsert, doc.ID, doc.KnowledgeBaseID, doc.UserID, doc.Title, doc.FileName, doc.FileType, doc.FileSize, doc.FilePath, doc.Status, doc.ErrorMessage, doc.ChunkCount, doc.ContentHash, doc.CreatedAt, doc.UpdatedAt)
	return err
}

func (r *documentRepository) CheckUploadLimits(ctx context.Context, userID, kbID string, size int64, limits UploadLimits) error {
	return checkUploadLimits(ctx, r.db, userID, kbID, size, limits)
}

// checkUploadLimits runs the limit queries on q, a pool or a transaction.
func checkUploadLimits(ctx context.Context, q sqlx.QueryerContext, userID, kbID string, size int64, limits UploadLimits) error {
	if limits.MaxDocsPerKB > 0 {
		var count int
		if err := sqlx.GetContext(ctx, q, &count, DocCountByKB, kbID); err != nil {
			return err
		}
		if count >= limits.MaxDocsPerKB {
			return ErrKBDocLimit
		}
	}
	if limits.MaxBytesPerUser > 0 {
		var used int64
		if err := sqlx.GetContext(ctx, q, &used, DocSumSizeByUser, userID); err != nil {
			return err
		}
		if used+size > limits.MaxBytesPerUser {
			return ErrUserStorageLimit
		}
	}
	return nil
}

func (r *documentRepository) CreateChecked(ctx context.Context, doc *models.Document, limits UploadLimits) error {
	now := time.Now()
	doc.CreatedAt = now
	doc.UpdatedAt = now

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, DocLockUserUploads, doc.UserID); err != nil {
		return err
	}

	// Any copy of the same file in the knowledge base is a duplicate.
	if doc.ContentHash != "" {
		var existing models.Document
		err := tx.GetContext(ctx, &existing, DocSelectByKBAndHash, doc.KnowledgeBaseID, doc.ContentHash)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			return &DuplicateError{Existing: &existing}
		}
	}

	if err := checkUploadLimits(ctx, tx, doc.UserID, doc.KnowledgeBaseID, doc.FileSize, limits); err != nil {
		return err
	}

	if err := insertDoc(ctx, tx, doc); err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == uniqueViolation {
			// Only reachable if a row was written without taking the lock.
			var existing models.Document
			if gerr := r.db.GetContext(ctx, &existing, DocSelectByKBAndHash, doc.KnowledgeBaseID, doc.ContentHash); gerr == nil {
				return &DuplicateError{Existing: &existing}
			}
		}
		return err
	}
	return tx.Commit()
}

func (r *documentRepository) FindReadyCopy(ctx context.Context, userID, contentHash, excludeID, embeddingModel string) (*models.Document, error) {
	if contentHash == "" || embeddingModel == "" {
		return nil, ErrNotFound
	}
	var doc models.Document
	err := r.db.GetContext(ctx, &doc, DocSelectReadyCopy, userID, contentHash, excludeID, embeddingModel)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &doc, nil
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

func (r *documentRepository) AddLLMCalls(ctx context.Context, id string, n int64) error {
	_, err := r.db.ExecContext(ctx, DocAddLLMCalls, id, n)
	return err
}

func (r *documentRepository) ListAllByKnowledgeBase(ctx context.Context, kbID string) ([]*models.Document, error) {
	var docs []*models.Document
	err := r.db.SelectContext(ctx, &docs, DocSelectAllByKB, kbID)
	return docs, err
}

func (r *documentRepository) ListInDeletedKnowledgeBases(ctx context.Context, limit int) ([]*models.Document, error) {
	var docs []*models.Document
	err := r.db.SelectContext(ctx, &docs, DocSelectInDeletedKBs, limit)
	return docs, err
}

func (r *documentRepository) ListByUserAndStatus(ctx context.Context, userID, kbID string, status models.DocumentStatus) ([]*models.Document, error) {
	var docs []*models.Document
	err := r.db.SelectContext(ctx, &docs, DocSelectByUserAndStatus, userID, status, kbID)
	return docs, err
}

func (r *documentRepository) RedoAfterEmbedding(ctx context.Context, id string) (bool, error) {
	var n int
	if err := r.db.GetContext(ctx, &n, DocRedoAfterEmbedding, id, time.Now()); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *documentRepository) StartOver(ctx context.Context, id string, from []models.DocumentStatus) (bool, error) {
	froms := make([]string, len(from))
	for i, f := range from {
		froms[i] = string(f)
	}
	var n int
	if err := r.db.GetContext(ctx, &n, DocStartOver, id, time.Now(), pq.Array(froms)); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *documentRepository) Pause(ctx context.Context, id, reason string) (bool, error) {
	res, err := r.db.ExecContext(ctx, DocPause, id, reason)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *documentRepository) PauseIngest(ctx context.Context, id, token string, status models.DocumentStatus, reason string) error {
	return r.execLeased(ctx, DocPauseIngest, id, token, reason, status)
}

func (r *documentRepository) SetEmbeddingModel(ctx context.Context, id, token, model string) error {
	return r.execLeased(ctx, DocSetEmbeddingModel, id, token, model)
}

func (r *documentRepository) ResumeIf(ctx context.Context, id string, from []models.DocumentStatus, to models.DocumentStatus) (bool, error) {
	froms := make([]string, len(from))
	for i, f := range from {
		froms[i] = string(f)
	}
	res, err := r.db.ExecContext(ctx, DocResumeIf, to, time.Now(), id, pq.Array(froms), CostPause)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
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

func (r *documentRepository) ClaimNext(ctx context.Context, leaseFor time.Duration, maxPerUser int) (*models.Document, error) {
	var doc models.Document
	err := r.db.GetContext(ctx, &doc, DocClaimNext, uuid.NewString(), leaseFor.Seconds(), maxPerUser)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &doc, nil
}

func (r *documentRepository) RenewLease(ctx context.Context, id, token string, leaseFor time.Duration) (bool, error) {
	err := r.execLeased(ctx, DocRenewLease, id, token, leaseFor.Seconds())
	if errors.Is(err, ErrLeaseLost) {
		return false, nil
	}
	return err == nil, err
}

func (r *documentRepository) SetStage(ctx context.Context, id, token string, stage models.IngestStage) error {
	return r.execLeased(ctx, DocSetStage, id, token, stage)
}

func (r *documentRepository) AppendIngestStep(ctx context.Context, id, token string, step models.IngestStep) error {
	b, err := json.Marshal(step)
	if err != nil {
		return err
	}
	return r.execLeased(ctx, DocAppendIngestStep, id, token, string(b), models.MaxIngestSteps)
}

func (r *documentRepository) CompleteIngest(ctx context.Context, id, token string, chunkCount int, notice string) error {
	var n int
	if err := r.db.GetContext(ctx, &n, DocCompleteIngest, id, token, chunkCount, notice); err != nil {
		return err
	}
	if n == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (r *documentRepository) RetryIngest(ctx context.Context, id, token string, after time.Duration, errMsg string) error {
	return r.execLeased(ctx, DocRetryIngest, id, token, errMsg, after.Seconds())
}

func (r *documentRepository) FailIngest(ctx context.Context, id, token, errMsg string) error {
	return r.execLeased(ctx, DocFailIngest, id, token, errMsg)
}

func (r *documentRepository) ReleaseIngest(ctx context.Context, id, token string) error {
	return r.execLeased(ctx, DocReleaseIngest, id, token)
}

func (r *documentRepository) CountQueued(ctx context.Context) (int64, error) {
	var n int64
	err := r.db.GetContext(ctx, &n, DocCountQueued)
	return n, err
}

// execLeased runs a write guarded by leaseHeld ($1 id, $2 token, then args)
// and returns ErrLeaseLost when no row matched.
func (r *documentRepository) execLeased(ctx context.Context, query, id, token string, args ...any) error {
	res, err := r.db.ExecContext(ctx, query, append([]any{id, token}, args...)...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLeaseLost
	}
	return nil
}
