package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/salman/knowledge-base/internal/trace"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/storage"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type DocumentService struct {
	// running maps a document ID to the *workerStop of this process's worker on it.
	running sync.Map

	docRepo   repository.DocumentRepository
	chunkRepo repository.ChunkRepository
	kbRepo    repository.KnowledgeBaseRepository
	// summaries stores document and section summaries (SetSummaries); nil
	// turns the summary stage off.
	summaries repository.SummaryRepository
	docReader *DocReaderClient
	embedding *EmbeddingService
	qdrant    *vectorstore.QdrantStore
	base      map[llm.Provider]llm.Client // server-level clients (Ollama only)
	keys      userKeys
	config    *config.Config
	files     storage.Store
	graph     graphBuilder // SetGraph; nil leaves Graph out

	// process runs the pipeline for one claimed document (runStages); tests
	// replace it.
	process func(ctx context.Context, doc *models.Document) error
	// wake tells idle ingest workers that a document became pending. It is a
	// no-op until StartIngest runs; idle workers also poll.
	wake func()
}

// userKeys is what the document service needs from the settings service.
type userKeys interface {
	WithUserKeys(ctx context.Context, userID string) (context.Context, error)
	Readiness(ctx context.Context, userID string) (Readiness, error)
}

var (
	// ErrDocNotFound means the document is missing or owned by someone else.
	ErrDocNotFound = errors.New("document not found")
	// ErrFileGone means the document's uploaded file is no longer stored.
	ErrFileGone = errors.New("the original file is no longer stored")
	// ErrKBNotFound means the knowledge base is missing or owned by someone else.
	ErrKBNotFound = errors.New("knowledge base not found")
	// ErrDocNotProcessable means the document is not in a state that can be (re)started.
	ErrDocNotProcessable = errors.New("This document is already being processed")
	// ErrDocNotPausable means the document is not queued or being processed.
	ErrDocNotPausable = errors.New("Only a queued or processing document can be paused")
	// ErrDocNotReady is returned for an action that needs a ready document.
	ErrDocNotReady = errors.New("Only a ready document can be summarized again")
	// ErrSummariesOff: summaries are turned off for the server or the user.
	ErrSummariesOff = errors.New("Summaries are turned off in Settings")
	// ErrNoSummaryInGraph: files of a Graph section are not summarized.
	ErrNoSummaryInGraph = errors.New("Files in Graph have no summary")
)

func NewDocumentService(
	docRepo repository.DocumentRepository,
	chunkRepo repository.ChunkRepository,
	kbRepo repository.KnowledgeBaseRepository,
	docReader *DocReaderClient,
	embedding *EmbeddingService,
	qdrant *vectorstore.QdrantStore,
	base map[llm.Provider]llm.Client,
	keys userKeys,
	cfg *config.Config,
) *DocumentService {
	local := storage.Local{Dir: cfg.Storage.UploadDir}
	s := &DocumentService{
		files:     storage.Router{Default: local, Local: local},
		docRepo:   docRepo,
		chunkRepo: chunkRepo,
		kbRepo:    kbRepo,
		docReader: docReader,
		embedding: embedding,
		qdrant:    qdrant,
		base:      base,
		keys:      keys,
		config:    cfg,
	}
	s.process = s.runStages
	s.wake = func() {}
	return s
}

// modelFor picks the model client for helper steps: the user's preferred
// provider (their own keys first, then the server's Ollama), or nil.
func (s *DocumentService) modelFor(ctx context.Context) llm.Client {
	provider, _ := applyPreferences(ctx, s.base, "", "")
	return llm.ResolveContext(ctx, s.base, provider)
}

// ErrInvalidUpload marks uploads rejected before any processing (bad type or size).
var ErrInvalidUpload = errors.New("invalid upload")

// ownedKB returns ErrKBNotFound unless the knowledge base exists and belongs to userID.
func (s *DocumentService) ownedKB(ctx context.Context, userID, kbID string) error {
	ok, err := kbOwnedBy(ctx, s.kbRepo, userID, kbID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrKBNotFound
	}
	return nil
}

// ownedDoc returns ErrDocNotFound unless the document exists and belongs to userID.
func (s *DocumentService) ownedDoc(ctx context.Context, userID, docID string) (*models.Document, error) {
	doc, err := s.docRepo.GetByID(ctx, docID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrDocNotFound
		}
		return nil, err
	}
	if doc.UserID != userID {
		return nil, ErrDocNotFound
	}
	return doc, nil
}

func (s *DocumentService) Upload(ctx context.Context, userID, kbID string, file multipart.File, header *multipart.FileHeader) (*models.Document, error) {
	if err := s.ownedKB(ctx, userID, kbID); err != nil {
		return nil, err
	}
	return s.add(ctx, userID, s.knowledgeBasePlace(kbID), newFile{header.Filename, header.Size, header.Header.Get("Content-Type"), file})
}

// place is where files are added: a knowledge base or a Graph section.
type place struct {
	id      string
	noun    string // in messages
	maxDocs int    // 0 means no limit
}

func (s *DocumentService) knowledgeBasePlace(id string) place {
	return place{id: id, noun: "knowledge base", maxDocs: s.config.Storage.MaxDocsPerKB}
}

// newFile is a file to add.
type newFile struct {
	name        string
	size        int64
	contentType string
	content     io.Reader
}

// add stores a file and queues it. The caller has checked the owner.
func (s *DocumentService) add(ctx context.Context, userID string, to place, file newFile) (*models.Document, error) {
	readiness, err := s.keys.Readiness(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to load settings: %w", err)
	}
	if strings.EqualFold(filepath.Ext(file.name), ".doc") {
		return nil, fmt.Errorf("%w: old Word files (.doc) can't be read; save it as .docx and upload that", ErrInvalidUpload)
	}
	if detectFileType(file.name) == "unknown" {
		return nil, fmt.Errorf("%w: unsupported file type %q", ErrInvalidUpload, filepath.Ext(file.name))
	}
	if maxMB := s.config.Storage.MaxFileSizeMB; maxMB > 0 && file.size > int64(maxMB)<<20 {
		return nil, fmt.Errorf("%w: file is larger than %d MB", ErrInvalidUpload, maxMB)
	}

	// Reject an upload that cannot fit before storing it. CreateChecked
	// checks again, atomically, once the file is saved.
	limits := s.uploadLimits(to)
	if err := s.docRepo.CheckUploadLimits(ctx, userID, to.id, file.size, limits); err != nil {
		return nil, s.limitError(err, to)
	}

	fileID := uuid.New().String()
	ext := filepath.Ext(file.name)
	// Object keys group files per user and knowledge base; local storage keeps
	// only the file name part.
	key := userID + "/" + to.id + "/" + fileID + strings.ToLower(ext)
	// Hash the file while it is saved, so it is read only once.
	hasher := sha256.New()
	filePath, err := s.files.Put(ctx, key, io.TeeReader(file.content, hasher), file.size, file.contentType)
	if err != nil {
		return nil, fmt.Errorf("failed to save file: %w", err)
	}

	fileType := detectFileType(file.name)

	doc := &models.Document{
		ID:              fileID,
		KnowledgeBaseID: to.id,
		UserID:          userID,
		Title:           strings.TrimSuffix(file.name, ext),
		FileName:        file.name,
		FileType:        fileType,
		FileSize:        file.size,
		FilePath:        filePath,
		ContentHash:     hex.EncodeToString(hasher.Sum(nil)),
		Status:          models.DocStatusPending,
	}
	// Without an embedding key the document waits; the user starts it later.
	if readiness.Require(CapEmbedding) != nil {
		doc.Status = models.DocStatusAwaitingKey
	}

	if err := s.docRepo.CreateChecked(ctx, doc, limits); err != nil {
		if derr := s.files.Delete(ctx, filePath); derr != nil {
			log.Printf("Failed to remove file after a rejected upload: %v", derr)
		}
		var dup *repository.DuplicateError
		if errors.As(err, &dup) {
			// A failed or paused copy of the same file is resumed.
			if resumable(dup.Existing.Status) && doc.Status == models.DocStatusPending {
				return s.resume(ctx, dup.Existing)
			}
			return nil, &DuplicateDocumentError{Existing: dup.Existing, In: to.noun}
		}
		if lerr := s.limitError(err, to); lerr != err {
			return nil, lerr
		}
		return nil, fmt.Errorf("failed to save document record: %w", err)
	}

	if doc.Status == models.DocStatusPending {
		s.wake()
	}

	return doc, nil
}

// DuplicateDocumentError means the knowledge base or section already holds
// this file. Existing is that document.
type DuplicateDocumentError struct {
	Existing *models.Document
	In       string // "knowledge base" or "section"
}

func (e *DuplicateDocumentError) Error() string {
	return fmt.Sprintf("This file is already in this %s as %q", cmp.Or(e.In, "knowledge base"), e.Existing.Title)
}

// uploadLimits are the configured limits in the form the repository takes.
func (s *DocumentService) uploadLimits(to place) repository.UploadLimits {
	return repository.UploadLimits{
		MaxDocsPerKB:    to.maxDocs,
		MaxBytesPerUser: int64(s.config.Storage.MaxStorageMBPerUser) << 20,
	}
}

// limitError turns a repository limit error into an invalid-upload error the
// user can read; other errors are returned unchanged.
func (s *DocumentService) limitError(err error, to place) error {
	switch {
	case errors.Is(err, repository.ErrKBDocLimit):
		return fmt.Errorf("%w: this %s already has the maximum of %d documents", ErrInvalidUpload, to.noun, to.maxDocs)
	case errors.Is(err, repository.ErrUserStorageLimit):
		return fmt.Errorf("%w: this file would take you over your %d MB storage limit", ErrInvalidUpload, s.config.Storage.MaxStorageMBPerUser)
	}
	return err
}

// Process starts (or restarts) a document that is waiting for a key or failed.
func (s *DocumentService) Process(ctx context.Context, userID, docID string) (*models.Document, error) {
	doc, err := s.ownedDoc(ctx, userID, docID)
	if err != nil {
		return nil, err
	}
	readiness, err := s.keys.Readiness(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to load settings: %w", err)
	}
	if err := readiness.Require(CapEmbedding); err != nil {
		return nil, err
	}
	return s.resume(ctx, doc)
}

// resumableStatuses are the statuses "try again" applies to.
var resumableStatuses = []models.DocumentStatus{models.DocStatusAwaitingKey, models.DocStatusFailed, models.DocStatusPaused}

func resumable(st models.DocumentStatus) bool {
	for _, r := range resumableStatuses {
		if st == r {
			return true
		}
	}
	return false
}

// resume queues a resumable document to continue after its last finished stage.
func (s *DocumentService) resume(ctx context.Context, doc *models.Document) (*models.Document, error) {
	ok, err := s.docRepo.ResumeIf(ctx, doc.ID, resumableStatuses, models.DocStatusPending)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrDocNotProcessable
	}
	out := *doc
	out.Status = models.DocStatusPending
	out.ErrorMessage = ""
	s.wake()
	return &out, nil
}

// Pause stops a queued or processing document until it is resumed.
func (s *DocumentService) Pause(ctx context.Context, userID, docID string) (*models.Document, error) {
	doc, err := s.ownedDoc(ctx, userID, docID)
	if err != nil {
		return nil, err
	}
	ok, err := s.docRepo.Pause(ctx, doc.ID, pausedByOwner)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrDocNotPausable
	}
	s.stopWorker(doc.ID)
	doc.Status = models.DocStatusPaused
	doc.ErrorMessage = pausedByOwner
	return doc, nil
}

// pausedByOwner is the reason shown for a document its owner paused.
const pausedByOwner = "Paused. Resume to continue where it stopped."

// StartOver processes a document again from scratch, discarding its chunks, vectors and summary.
func (s *DocumentService) StartOver(ctx context.Context, userID, docID string) (*models.Document, error) {
	doc, err := s.ownedDoc(ctx, userID, docID)
	if err != nil {
		return nil, err
	}
	readiness, err := s.keys.Readiness(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to load settings: %w", err)
	}
	if err := readiness.Require(CapEmbedding); err != nil {
		return nil, err
	}
	ok, err := s.docRepo.StartOver(ctx, doc.ID, []models.DocumentStatus{
		models.DocStatusReady, models.DocStatusFailed, models.DocStatusPaused, models.DocStatusAwaitingKey,
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrDocNotProcessable
	}
	doc.Status = models.DocStatusPending
	doc.Stage = models.StageNone
	doc.ErrorMessage = ""
	s.wake()
	return doc, nil
}

// Resummarize queues a ready document to have its summary written again.
func (s *DocumentService) Resummarize(ctx context.Context, userID, docID string) (*models.Document, error) {
	doc, err := s.ownedDoc(ctx, userID, docID)
	if err != nil {
		return nil, err
	}
	if !s.summariesEnabled() || !s.userWantsSummaries(ctx, userID) {
		return nil, ErrSummariesOff
	}
	if inGraph, err := s.inGraph(ctx, doc); err != nil {
		return nil, err
	} else if inGraph {
		return nil, ErrNoSummaryInGraph
	}
	readiness, err := s.keys.Readiness(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to load settings: %w", err)
	}
	if err := readiness.Require(CapEmbedding, CapModel); err != nil {
		return nil, err
	}
	ok, err := s.docRepo.RedoAfterEmbedding(ctx, doc.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrDocNotReady
	}
	doc.Status = models.DocStatusPending
	doc.Stage = models.StageEmbedded
	doc.Summary = ""
	doc.ErrorMessage = ""
	s.wake()
	return doc, nil
}

// ProcessPending starts every awaiting_key document of the user (optionally
// within one knowledge base or section) and returns how many were started.
func (s *DocumentService) ProcessPending(ctx context.Context, userID, kbID string) (int, error) {
	if kbID != "" {
		if kb, err := ownedPlace(ctx, s.kbRepo, userID, kbID); err != nil {
			return 0, err
		} else if kb == nil {
			return 0, ErrKBNotFound
		}
	}
	readiness, err := s.keys.Readiness(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("failed to load settings: %w", err)
	}
	if err := readiness.Require(CapEmbedding); err != nil {
		return 0, err
	}
	docs, err := s.docRepo.ListByUserAndStatus(ctx, userID, kbID, models.DocStatusAwaitingKey)
	if err != nil {
		return 0, err
	}
	started := 0
	for _, doc := range docs {
		ok, err := s.docRepo.ResumeIf(ctx, doc.ID,
			[]models.DocumentStatus{models.DocStatusAwaitingKey}, models.DocStatusPending)
		if err != nil {
			return started, err
		}
		if !ok {
			continue
		}
		doc.Status = models.DocStatusPending
		started++
	}
	if started > 0 {
		s.wake()
	}
	return started, nil
}

// RecoverOnStartup counts the documents a previous run left pending or
// processing. Nothing needs changing: the ingest queue resumes them, taking
// over a dead worker's document once its lease runs out.
func (s *DocumentService) RecoverOnStartup(ctx context.Context) (int64, error) {
	return s.docRepo.CountQueued(ctx)
}

// copyFromReadyCopy fills doc from a ready document of the same user with the
// same file contents (another knowledge base), copying its chunks, generated
// questions included, and their vectors. No parsing, embedding or question
// generation runs. It reports false, leaving nothing behind, when there is no
// usable copy (none ready, split by an older version, or its vectors are not
// in the current embedding collection); the caller then processes the file
// normally.
func (s *DocumentService) copyFromReadyCopy(ctx context.Context, doc *models.Document) ([]*models.Chunk, bool) {
	if doc.ContentHash == "" || s.qdrant == nil || s.embedding == nil {
		return nil, false
	}
	model := s.embeddingModelLabel()
	src, err := s.docRepo.FindReadyCopy(ctx, doc.UserID, doc.ContentHash, doc.ID, model)
	if err != nil {
		if !errors.Is(err, repository.ErrNotFound) {
			trace.Logf(ctx, "Looking for a ready copy of %s failed: %v", doc.ID, err)
		}
		return nil, false
	}
	srcChunks, err := s.chunkRepo.ListByDocumentID(ctx, src.ID)
	if err != nil || len(srcChunks) == 0 {
		trace.Logf(ctx, "Ready copy %s has no usable chunks (err=%v); processing %s normally", src.ID, err, doc.ID)
		return nil, false
	}
	if !fromCurrentSplitter(srcChunks) {
		trace.Logf(ctx, "Ready copy %s was split by an older version; processing %s normally", src.ID, doc.ID)
		return nil, false
	}
	ids := make([]string, len(srcChunks))
	for i, c := range srcChunks {
		ids[i] = c.ID
	}
	dimension := s.embedding.Dimension()
	vectors, err := s.qdrant.GetVectors(ctx, dimension, ids)
	if err != nil || len(vectors) != len(srcChunks) {
		trace.Logf(ctx, "Ready copy %s has %d of %d vectors (err=%v); processing %s normally", src.ID, len(vectors), len(srcChunks), err, doc.ID)
		return nil, false
	}

	chunks, srcOf := cloneChunks(srcChunks, doc)
	if err := s.chunkRepo.BatchCreate(ctx, chunks); err != nil {
		trace.Logf(ctx, "Copying chunks into %s failed: %v", doc.ID, err)
		s.purgeCopy(ctx, doc)
		return nil, false
	}
	if err := s.qdrant.EnsureCollection(ctx, dimension); err != nil {
		trace.Logf(ctx, "Copying vectors into %s failed: %v", doc.ID, err)
		s.purgeCopy(ctx, doc)
		return nil, false
	}
	points := make([]*vectorstore.VectorPoint, len(chunks))
	for i, c := range chunks {
		points[i] = &vectorstore.VectorPoint{
			ID:              c.ID,
			Vector:          vectors[srcOf[c.ID]],
			DocumentID:      doc.ID,
			KnowledgeBaseID: doc.KnowledgeBaseID,
			ChunkID:         c.ID,
			ChunkIndex:      c.ChunkIndex,
		}
	}
	for start := 0; start < len(points); start += 40 {
		end := min(start+40, len(points))
		if err := s.qdrant.Upsert(ctx, dimension, points[start:end]); err != nil {
			trace.Logf(ctx, "Copying vectors into %s failed: %v", doc.ID, err)
			s.purgeCopy(ctx, doc)
			return nil, false
		}
	}
	if err := s.docRepo.SetEmbeddingModel(ctx, doc.ID, doc.LeaseToken, model); err != nil {
		trace.Logf(ctx, "Recording the embedding model of %s failed: %v", doc.ID, err)
		s.purgeCopy(ctx, doc)
		return nil, false
	}
	doc.EmbeddingModel = model
	trace.Logf(ctx, "Copied %d chunks and vectors into %s from %s (same file, knowledge base %s)",
		len(chunks), doc.ID, src.ID, src.KnowledgeBaseID)
	return chunks, true
}

// embeddingModelLabel names the embedding model and size vectors are made
// with now, as stored in documents.embedding_model.
func (s *DocumentService) embeddingModelLabel() string {
	if s.embedding == nil {
		return ""
	}
	return fmt.Sprintf("%s@%d", s.embedding.Label(), s.embedding.Dimension())
}

// purgeCopy removes a half-finished copy before normal processing takes over.
func (s *DocumentService) purgeCopy(ctx context.Context, doc *models.Document) {
	if err := s.qdrant.DeleteByDocumentID(ctx, s.embedding.Dimension(), doc.ID); err != nil {
		trace.Logf(ctx, "Failed to remove copied vectors of %s: %v", doc.ID, err)
	}
	if err := s.chunkRepo.DeleteByDocumentID(ctx, doc.ID); err != nil {
		trace.Logf(ctx, "Failed to remove copied chunks of %s: %v", doc.ID, err)
	}
}

// splitterVersion is SPLITTER_VERSION in docreader/splitter.py.
const splitterVersion = 2

// fromCurrentSplitter reports whether a document's chunks were cut the way
// DocReader cuts them now.
func fromCurrentSplitter(chunks []*models.Chunk) bool {
	if len(chunks) == 0 {
		return false
	}
	var m struct {
		Splitter int `json:"splitter"`
	}
	return json.Unmarshal([]byte(chunks[0].Metadata), &m) == nil && m.Splitter == splitterVersion
}

// cloneChunks copies src into doc with new IDs, keeping order, text, metadata
// and the prev/next links (remapped to the new IDs). srcOf maps each new chunk
// ID to the source chunk ID it was copied from.
func cloneChunks(src []*models.Chunk, doc *models.Document) (chunks []*models.Chunk, srcOf map[string]string) {
	newID := make(map[string]string, len(src))
	for _, c := range src {
		newID[c.ID] = uuid.New().String()
	}
	srcOf = make(map[string]string, len(src))
	chunks = make([]*models.Chunk, len(src))
	for i, c := range src {
		chunks[i] = &models.Chunk{
			ID:              newID[c.ID],
			DocumentID:      doc.ID,
			KnowledgeBaseID: doc.KnowledgeBaseID,
			Content:         c.Content,
			ChunkIndex:      c.ChunkIndex,
			TokenCount:      c.TokenCount,
			Metadata:        c.Metadata,
			PrevChunkID:     newID[c.PrevChunkID], // "" stays ""
			NextChunkID:     newID[c.NextChunkID],
			Embedded:        true, // the copied vectors are stored with them
		}
		srcOf[chunks[i].ID] = c.ID
	}
	return chunks, srcOf
}

func (s *DocumentService) List(ctx context.Context, userID, kbID string, page, pageSize int) ([]*models.Document, int64, error) {
	if err := s.ownedKB(ctx, userID, kbID); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	return s.docRepo.ListByKnowledgeBase(ctx, kbID, page, pageSize)
}

func (s *DocumentService) Get(ctx context.Context, userID, id string) (*models.Document, error) {
	return s.ownedDoc(ctx, userID, id)
}

// OpenFile opens a document's uploaded file. The caller closes it.
func (s *DocumentService) OpenFile(ctx context.Context, userID, id string) (*models.Document, io.ReadCloser, error) {
	doc, err := s.ownedDoc(ctx, userID, id)
	if err != nil {
		return nil, nil, err
	}
	file, err := s.files.Open(ctx, doc.FilePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrFileGone
	}
	if err != nil {
		return nil, nil, err
	}
	return doc, file, nil
}

// MaxChunkPage caps the chunks one ChunkPage call returns.
const MaxChunkPage = 200

// ChunkPage returns a page of a document's chunks and the total; contains filters by text.
func (s *DocumentService) ChunkPage(ctx context.Context, userID, docID, contains string, offset, limit int) ([]*models.Chunk, int, error) {
	if _, err := s.ownedDoc(ctx, userID, docID); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > MaxChunkPage {
		limit = MaxChunkPage
	}
	return s.chunkRepo.ListPage(ctx, docID, strings.TrimSpace(contains), max(offset, 0), limit)
}

// DocumentOverview is a document's summary, processing trace and chunk progress.
type DocumentOverview struct {
	Document *models.Document          `json:"document"`
	Summary  string                    `json:"summary"`
	Sections []*models.DocumentSection `json:"sections"`
	// Trace lists each stage run in order, retries included.
	Trace    []models.IngestStep      `json:"trace"`
	Progress repository.ChunkProgress `json:"progress"`
}

// Overview returns the summary, processing trace and chunk progress of one of
// the user's documents.
func (s *DocumentService) Overview(ctx context.Context, userID, docID string) (*DocumentOverview, error) {
	doc, err := s.ownedDoc(ctx, userID, docID)
	if err != nil {
		return nil, err
	}
	out := &DocumentOverview{Document: doc, Summary: doc.Summary, Sections: []*models.DocumentSection{}, Trace: []models.IngestStep{}}
	if len(doc.IngestTrace) > 0 {
		if err := json.Unmarshal(doc.IngestTrace, &out.Trace); err != nil {
			log.Printf("Document %s: unreadable processing trace: %v", doc.ID, err)
		}
		if out.Trace == nil {
			out.Trace = []models.IngestStep{}
		}
	}
	if s.summaries != nil {
		if sections, err := s.summaries.ListSections(ctx, doc.ID); err != nil {
			log.Printf("Document %s: could not load section summaries: %v", doc.ID, err)
		} else if sections != nil {
			out.Sections = sections
		}
	}
	if out.Progress, err = s.chunkRepo.CountProgress(ctx, doc.ID); err != nil {
		return nil, err
	}
	return out, nil
}

// purgeDocumentData removes a document's vectors, summaries and chunks. Each failure is logged; the chunk delete's is also
// returned, for callers that must not go on with old chunks in place.
func (s *DocumentService) purgeDocumentData(ctx context.Context, doc *models.Document) error {
	if s.qdrant != nil && s.embedding != nil {
		if err := s.qdrant.DeleteByDocumentID(ctx, s.embedding.Dimension(), doc.ID); err != nil {
			trace.Logf(ctx, "Failed to delete vectors from qdrant: %v", err)
		}
	}
	if s.summaries != nil {
		if err := s.summaries.DeleteByDocumentID(ctx, doc.ID); err != nil {
			trace.Logf(ctx, "Failed to delete summaries: %v", err)
		}
	}
	if err := s.chunkRepo.DeleteByDocumentID(ctx, doc.ID); err != nil {
		trace.Logf(ctx, "Failed to delete chunks: %v", err)
		return err
	}
	return nil
}

// purgeDeleted removes everything derived from a deleted document. Failures
// are logged.
func (s *DocumentService) purgeDeleted(ctx context.Context, doc *models.Document) {
	_ = s.purgeDocumentData(ctx, doc)
	if s.graph != nil {
		if err := s.graph.Remove(ctx, doc.ID); err != nil {
			trace.Logf(ctx, "Failed to take %s out of the graph: %v", doc.ID, err)
		}
	}
}

func (s *DocumentService) Delete(ctx context.Context, userID, id string) error {
	doc, err := s.ownedDoc(ctx, userID, id)
	if err != nil {
		return err
	}
	if err := s.removeDocument(ctx, doc); err != nil {
		return err
	}
	// The count only rises when processing succeeds, so only a ready
	// document takes one away.
	if doc.Status == models.DocStatusReady {
		if err := s.kbRepo.IncrementDocCount(ctx, doc.KnowledgeBaseID, -1); err != nil {
			trace.Logf(ctx, "Failed to decrement KB doc count: %v", err)
		}
	}
	return nil
}

// removeDocument deletes a document and everything derived from it. The row
// is marked deleted first: from then on the ingest queue skips it, a worker
// holding it loses its lease at its next write, and no upload copies from
// it. Then its vectors, graph data, summaries, chunks and
// stored file are removed. Running it again on a removed document is safe.
func (s *DocumentService) removeDocument(ctx context.Context, doc *models.Document) error {
	if !doc.DeletedAt.Valid {
		if err := s.docRepo.Delete(ctx, doc.ID); err != nil {
			return err
		}
	}
	// Stop this process's worker on it now.
	s.stopWorker(doc.ID)
	s.purgeDeleted(ctx, doc)
	if doc.FilePath != "" {
		if err := s.files.Delete(ctx, doc.FilePath); err != nil {
			trace.Logf(ctx, "Failed to delete file for document %s: %v", doc.ID, err)
		}
	}
	return nil
}

// DeleteKnowledgeBase deletes a knowledge base of the user and every document
// in it, with all their data. The knowledge base is hidden first, so no
// upload, search or chat reaches it while its documents are removed; a
// removal that stops halfway is finished by PurgeDeletedKnowledgeBases.
func (s *DocumentService) DeleteKnowledgeBase(ctx context.Context, userID, kbID string) error {
	if err := s.ownedKB(ctx, userID, kbID); err != nil {
		return err
	}
	return s.deletePlace(ctx, kbID)
}

// deletePlace deletes a knowledge base or section with its documents. The
// caller has checked the owner.
func (s *DocumentService) deletePlace(ctx context.Context, kbID string) error {
	if err := s.kbRepo.Delete(ctx, kbID); err != nil {
		return err
	}
	// Finish even if the client goes away.
	ctx = context.WithoutCancel(ctx)
	docs, err := s.docRepo.ListAllByKnowledgeBase(ctx, kbID)
	if err != nil {
		trace.Logf(ctx, "Listing documents of deleted knowledge base %s: %v", kbID, err)
		return nil // the knowledge base is gone; the startup sweep removes the rest
	}
	for _, doc := range docs {
		if err := s.removeDocument(ctx, doc); err != nil {
			trace.Logf(ctx, "Removing document %s of deleted knowledge base %s: %v", doc.ID, kbID, err)
		}
	}
	trace.Logf(ctx, "Deleted knowledge base %s and its %d documents", kbID, len(docs))
	return nil
}

// PurgeDeletedKnowledgeBases removes the documents, with all their data, of
// knowledge bases that were deleted without them: by a delete that stopped
// halfway, or before knowledge base deletes removed their documents. It runs
// at startup and returns how many documents it removed.
func (s *DocumentService) PurgeDeletedKnowledgeBases(ctx context.Context) (int, error) {
	removed := 0
	seen := map[string]bool{}
	for {
		docs, err := s.docRepo.ListInDeletedKnowledgeBases(ctx, 100)
		if err != nil {
			return removed, err
		}
		progress := false
		for _, doc := range docs {
			if seen[doc.ID] {
				continue // its chunks would not go; don't loop on it
			}
			seen[doc.ID] = true
			progress = true
			if err := s.removeDocument(ctx, doc); err != nil {
				trace.Logf(ctx, "Removing document %s of a deleted knowledge base: %v", doc.ID, err)
				continue
			}
			removed++
		}
		if !progress {
			return removed, nil
		}
	}
}

// DetectFileType maps a file name to the type DocReader parses it as
// ("pdf", "markdown", ...), or "unknown".
func DetectFileType(filename string) string { return detectFileType(filename) }

func detectFileType(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".pdf":
		return "pdf"
	case ".docx":
		return "docx"
	case ".xlsx", ".xls":
		return "xlsx"
	case ".txt":
		return "txt"
	case ".md", ".markdown":
		return "markdown"
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp":
		return "image"
	case ".csv":
		return "csv"
	default:
		return "unknown"
	}
}

// buildEmbeddingText enriches a chunk with document and section context before
// embedding, while the original chunk text is preserved for storage/display.
func buildEmbeddingText(title, content, metadata string) string {
	var b strings.Builder
	b.WriteString("Document: ")
	b.WriteString(title)
	b.WriteString("\n")
	if section := sectionPathFromMetadata(metadata); section != "" {
		b.WriteString("Section: ")
		b.WriteString(section)
		b.WriteString("\n")
	}
	if questions := questionsFromMetadata(metadata); len(questions) > 0 {
		b.WriteString("Questions:\n")
		for _, q := range questions {
			b.WriteString("- ")
			b.WriteString(q)
			b.WriteString("\n")
		}
	}
	b.WriteString(content)
	return b.String()
}

func sectionFromMetadata(metadata string) string {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(metadata), &parsed); err != nil {
		return ""
	}
	if section, ok := parsed["section"].(string); ok {
		return section
	}
	return ""
}

// sectionPathFromMetadata is the section with the headings above it
// ("Enterprise plan > Limits"), or the section alone when no path is known.
func sectionPathFromMetadata(metadata string) string {
	var m struct {
		Path string `json:"section_path"`
	}
	if json.Unmarshal([]byte(metadata), &m) == nil && m.Path != "" {
		return m.Path
	}
	return sectionFromMetadata(metadata)
}

func questionsFromMetadata(metadata string) []string {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(metadata), &parsed); err != nil {
		return nil
	}
	raw, ok := parsed["questions"]
	if !ok {
		return nil
	}
	list, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	questions := make([]string, 0, len(list))
	for _, item := range list {
		if q, ok := item.(string); ok && q != "" {
			questions = append(questions, q)
		}
	}
	return questions
}

// questionBatchSize is how many chunks one question-generation call covers.
const questionBatchSize = 10

// questionChunkChars is how much of each chunk the model reads for its
// questions: all of it, except for a few long code blocks and table rows.
const questionChunkChars = 700

// defaultQuestionConcurrency is how many question-generation calls run at
// once when knowledge_base.question_concurrency is not set.
const defaultQuestionConcurrency = 8

// questionRetryWait is the first wait before retrying a refused call; it doubles after.
var questionRetryWait = 2 * time.Second

// enrichChunksWithQuestions asks the model for 1-3 questions per chunk (ten chunks per call,
// several calls at once) and saves them per batch. It skips answered chunks and fails if any stay unanswered.
func (s *DocumentService) enrichChunksWithQuestions(ctx context.Context, doc *models.Document, chunks []*models.Chunk, save func([]*models.Chunk) error) error {
	model := s.modelFor(ctx)
	if model == nil {
		return nil
	}
	todo := chunksWithoutQuestions(chunks)
	if len(todo) < len(chunks) {
		trace.Logf(ctx, "Questions already exist for %d of %d chunks of %s", len(chunks)-len(todo), len(chunks), doc.FileName)
		noteStep(ctx, "already_done", len(chunks)-len(todo))
	}
	concurrency := s.config.KnowledgeBase.QuestionConcurrency
	if concurrency <= 0 {
		concurrency = defaultQuestionConcurrency
	}
	noteStep(ctx, "chunks", len(todo))
	noteStep(ctx, "concurrency", concurrency)
	noteStep(ctx, "provider", string(model.Provider()))

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error // a failed save: stops the stage
		missing  int   // chunks of batches whose model call failed
		callErr  error // the last such failure
	)
	sem := make(chan struct{}, concurrency)
	for start := 0; start < len(todo); start += questionBatchSize {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		batch := todo[start:min(start+questionBatchSize, len(todo))]
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			failed, err := s.questionBatch(ctx, model, doc, batch, save)
			mu.Lock()
			defer mu.Unlock()
			if failed != nil {
				missing += len(batch)
				callErr = failed
			}
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				cancel()
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if missing > 0 {
		err := fmt.Errorf("questions are missing for %d of %d chunks after model errors (last: %v); a retry asks only for those",
			missing, len(todo), callErr)
		if isQuotaError(callErr) {
			return permanent(fmt.Errorf("the model provider says your quota is used up: %w", err))
		}
		return err
	}
	return nil
}

// chunksWithoutQuestions returns the chunks not yet answered (an empty list counts as answered).
func chunksWithoutQuestions(chunks []*models.Chunk) []*models.Chunk {
	var todo []*models.Chunk
	for _, c := range chunks {
		var parsed map[string]json.RawMessage
		if json.Unmarshal([]byte(c.Metadata), &parsed) != nil || parsed["questions"] == nil {
			todo = append(todo, c)
		}
	}
	return todo
}

// questionBatch generates and saves one batch's questions; failed is the model error, err a save error.
func (s *DocumentService) questionBatch(ctx context.Context, model llm.Client, doc *models.Document, batch []*models.Chunk, save func([]*models.Chunk) error) (failed, err error) {
	var prompt strings.Builder
	prompt.WriteString("For each chunk below, generate 1-3 short questions a user might ask that the chunk answers.\n")
	prompt.WriteString("Return ONLY a JSON object with this exact shape: {\"chunks\":[{\"index\":0,\"questions\":[\"...\"]}]}.\n\n")
	for i, c := range batch {
		fmt.Fprintf(&prompt, "[%d] %s\n\n", i, truncate(c.Content, questionChunkChars))
	}

	resp, err := chatWithRetry(ctx, model, []llm.Message{
		{Role: "user", Content: prompt.String()},
	}, llm.Options{Temperature: 0.2, MaxTokens: 1024})
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil // stopped: the stage returns ctx's error
		}
		trace.Logf(ctx, "Question generation failed for %s: %v", doc.FileName, err)
		addStepCount(ctx, "failed_batches", 1)
		return err, nil
	}

	questionMap := parseGeneratedQuestions(resp)
	answered := 0
	for i, chunk := range batch {
		questions := questionMap[i]
		if len(questions) > 0 {
			answered++
		} else {
			questions = []string{}
		}
		chunk.Metadata = mergeChunkMetadata(chunk.Metadata, "questions", questions)
	}
	if err := save(batch); err != nil {
		return nil, fmt.Errorf("failed to save generated questions: %w", err)
	}
	addStepCount(ctx, "with_questions", answered)
	if answered < len(batch) {
		addStepCount(ctx, "without_questions", len(batch)-answered)
	}
	return nil, nil
}

// chatWithRetry calls the model, retrying twice on a rate limit or server error.
func chatWithRetry(ctx context.Context, model llm.Client, messages []llm.Message, opts llm.Options) (string, error) {
	wait := questionRetryWait
	for attempt := 0; ; attempt++ {
		resp, err := model.Chat(ctx, messages, opts)
		if err == nil || attempt == 2 || !transientModelError(err) {
			return resp, err
		}
		addStepCount(ctx, "retries", 1)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return "", ctx.Err()
		}
		wait *= 2
	}
}

// transientModelError reports a rate limit, overload or server error (matched on the error text).
func transientModelError(err error) bool {
	if isQuotaError(err) {
		return false // a 429 too, but waiting does not bring quota back
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"429", "rate limit", "rate_limit", "too many requests", "overloaded",
		"500", "502", "503", "504", "529", "temporarily unavailable"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// isQuotaError reports whether a provider refused because the account's
// quota or credit is used up (OpenAI sends this as a 429 too).
func isQuotaError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "insufficient_quota") || strings.Contains(msg, "exceeded your current quota") ||
		strings.Contains(msg, "credit balance is too low")
}

func parseGeneratedQuestions(response string) map[int][]string {
	response = strings.TrimSpace(response)
	response = strings.TrimPrefix(response, "```json")
	response = strings.TrimPrefix(response, "```")
	response = strings.TrimSuffix(response, "```")
	response = strings.TrimSpace(response)

	start := strings.Index(response, "{")
	end := strings.LastIndex(response, "}")
	if start == -1 || end <= start {
		return nil
	}

	var parsed struct {
		Chunks []struct {
			Index     int      `json:"index"`
			Questions []string `json:"questions"`
		} `json:"chunks"`
	}
	if err := json.Unmarshal([]byte(response[start:end+1]), &parsed); err != nil {
		return nil
	}

	result := make(map[int][]string, len(parsed.Chunks))
	for _, c := range parsed.Chunks {
		if len(c.Questions) > 0 {
			result[c.Index] = c.Questions
		}
	}
	return result
}

func mergeChunkMetadata(metadata, key string, value interface{}) string {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(metadata), &parsed); err != nil || parsed == nil {
		parsed = map[string]interface{}{}
	}
	parsed[key] = value
	out, err := json.Marshal(parsed)
	if err != nil {
		return metadata
	}
	return string(out)
}

// SetStorage replaces where uploaded files are kept (default: local disk).
func (s *DocumentService) SetStorage(files storage.Store) {
	s.files = files
}
