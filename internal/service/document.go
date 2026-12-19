package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/salman/knowledge-base/internal/trace"
	"log"
	"mime/multipart"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/storage"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type DocumentService struct {
	docRepo           repository.DocumentRepository
	chunkRepo         repository.ChunkRepository
	kbRepo            repository.KnowledgeBaseRepository
	resumeProfileRepo repository.ResumeProfileRepository
	docReader         *DocReaderClient
	embedding         *EmbeddingService
	qdrant            *vectorstore.QdrantStore
	neo4j             *vectorstore.Neo4jStore
	base              map[llm.Provider]llm.Client // server-level clients (Ollama only)
	keys              userKeys
	config            *config.Config
	files             storage.Store

	// process runs the pipeline for one document; tests replace it.
	process func(ctx context.Context, doc *models.Document)
}

// userKeys is what the document service needs from the settings service.
type userKeys interface {
	WithUserKeys(ctx context.Context, userID string) (context.Context, error)
	Readiness(ctx context.Context, userID string) (Readiness, error)
}

var (
	// ErrDocNotFound means the document is missing or owned by someone else.
	ErrDocNotFound = errors.New("document not found")
	// ErrKBNotFound means the knowledge base is missing or owned by someone else.
	ErrKBNotFound = errors.New("knowledge base not found")
	// ErrDocNotProcessable means the document is not in a state that can be (re)started.
	ErrDocNotProcessable = errors.New("This document is already being processed")
)

func NewDocumentService(
	docRepo repository.DocumentRepository,
	chunkRepo repository.ChunkRepository,
	kbRepo repository.KnowledgeBaseRepository,
	resumeProfileRepo repository.ResumeProfileRepository,
	docReader *DocReaderClient,
	embedding *EmbeddingService,
	qdrant *vectorstore.QdrantStore,
	neo4j *vectorstore.Neo4jStore,
	base map[llm.Provider]llm.Client,
	keys userKeys,
	cfg *config.Config,
) *DocumentService {
	local := storage.Local{Dir: cfg.Storage.UploadDir}
	s := &DocumentService{
		files:             storage.Router{Default: local, Local: local},
		docRepo:           docRepo,
		chunkRepo:         chunkRepo,
		kbRepo:            kbRepo,
		resumeProfileRepo: resumeProfileRepo,
		docReader:         docReader,
		embedding:         embedding,
		qdrant:            qdrant,
		neo4j:             neo4j,
		base:              base,
		keys:              keys,
		config:            cfg,
	}
	s.process = s.processDocument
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
	readiness, err := s.keys.Readiness(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to load settings: %w", err)
	}
	if detectFileType(header.Filename) == "unknown" {
		return nil, fmt.Errorf("%w: unsupported file type %q", ErrInvalidUpload, filepath.Ext(header.Filename))
	}
	if maxMB := s.config.Storage.MaxFileSizeMB; maxMB > 0 && header.Size > int64(maxMB)<<20 {
		return nil, fmt.Errorf("%w: file is larger than %d MB", ErrInvalidUpload, maxMB)
	}

	fileID := uuid.New().String()
	ext := filepath.Ext(header.Filename)
	// Object keys group files per user and knowledge base; local storage keeps
	// only the file name part.
	key := userID + "/" + kbID + "/" + fileID + strings.ToLower(ext)
	filePath, err := s.files.Put(ctx, key, file, header.Size, header.Header.Get("Content-Type"))
	if err != nil {
		return nil, fmt.Errorf("failed to save file: %w", err)
	}

	fileType := detectFileType(header.Filename)

	doc := &models.Document{
		ID:              fileID,
		KnowledgeBaseID: kbID,
		UserID:          userID,
		Title:           strings.TrimSuffix(header.Filename, ext),
		FileName:        header.Filename,
		FileType:        fileType,
		FileSize:        header.Size,
		FilePath:        filePath,
		Status:          models.DocStatusPending,
	}
	// Without an embedding key the document waits; the user starts it later.
	if readiness.Require(CapEmbedding) != nil {
		doc.Status = models.DocStatusAwaitingKey
	}

	if err := s.docRepo.Create(ctx, doc); err != nil {
		if derr := s.files.Delete(ctx, filePath); derr != nil {
			trace.Logf(ctx, "Failed to remove file after a failed upload: %v", derr)
		}
		return nil, fmt.Errorf("failed to save document record: %w", err)
	}

	if doc.Status == models.DocStatusPending {
		s.start(doc, false)
	}

	return doc, nil
}

// start runs the pipeline in the background with the document owner's keys.
// cleanup removes artifacts of an earlier attempt first (reprocessing).
func (s *DocumentService) start(doc *models.Document, cleanup bool) {
	go func() {
		ctx := trace.Ensure(context.Background(), "doc", doc.ID)
		trace.Logf(ctx, "Processing document %s (%s)", doc.ID, doc.FileName)
		ctx, err := s.keys.WithUserKeys(ctx, doc.UserID)
		if err != nil {
			trace.Logf(ctx, "load user keys for document %s: %v", doc.ID, err)
			s.failDocument(context.Background(), doc.ID, "Could not load your settings")
			return
		}
		if cleanup {
			s.purgeDocumentData(ctx, doc)
		}
		s.process(ctx, doc)
	}()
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
	ok, err := s.docRepo.SetStatusIf(ctx, doc.ID,
		[]models.DocumentStatus{models.DocStatusAwaitingKey, models.DocStatusFailed}, models.DocStatusPending)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrDocNotProcessable
	}
	doc.Status = models.DocStatusPending
	doc.ErrorMessage = ""
	s.start(doc, true)
	return doc, nil
}

// ProcessPending starts every awaiting_key document of the user (optionally
// within one knowledge base) and returns how many were started.
func (s *DocumentService) ProcessPending(ctx context.Context, userID, kbID string) (int, error) {
	if kbID != "" {
		if err := s.ownedKB(ctx, userID, kbID); err != nil {
			return 0, err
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
		ok, err := s.docRepo.SetStatusIf(ctx, doc.ID,
			[]models.DocumentStatus{models.DocStatusAwaitingKey}, models.DocStatusPending)
		if err != nil {
			return started, err
		}
		if !ok {
			continue
		}
		doc.Status = models.DocStatusPending
		s.start(doc, true)
		started++
	}
	return started, nil
}

// RecoverOnStartup fails documents a previous server run left pending or processing.
func (s *DocumentService) RecoverOnStartup(ctx context.Context) (int64, error) {
	return s.docRepo.MarkInterrupted(ctx)
}

func (s *DocumentService) processDocument(ctx context.Context, doc *models.Document) {
	trace.Logf(ctx, "Processing document: %s (%s)", doc.FileName, doc.ID)

	// Update status to processing
	if err := s.docRepo.UpdateStatus(ctx, doc.ID, models.DocStatusProcessing, ""); err != nil {
		trace.Logf(ctx, "Failed to update document status: %v", err)
		return
	}

	// Step 1: Read file content
	fileContent, err := s.files.Get(ctx, doc.FilePath)
	if err != nil {
		s.failDocument(ctx, doc.ID, fmt.Sprintf("failed to read file: %v", err))
		return
	}

	// Step 2: Parse document via DocReader gRPC
	chunkSize := s.config.KnowledgeBase.ChunkSize
	chunkOverlap := s.config.KnowledgeBase.ChunkOverlap

	if s.docReader == nil {
		s.failDocument(ctx, doc.ID, "document parser is not available")
		return
	}

	parsedChunks, err := s.docReader.Parse(ctx, fileContent, doc.FileName, doc.FileType, chunkSize, chunkOverlap)
	if err != nil {
		s.failDocument(ctx, doc.ID, fmt.Sprintf("document parsing failed: %v", err))
		return
	}

	if len(parsedChunks) == 0 {
		s.failDocument(ctx, doc.ID, "no content extracted from document")
		return
	}

	// Step 3: Create chunk records
	chunks := make([]*models.Chunk, 0, len(parsedChunks))

	for i, pc := range parsedChunks {
		metadata := pc.Metadata
		if metadata == "" {
			metadata = "{}"
		}
		chunk := &models.Chunk{
			ID:              uuid.New().String(),
			DocumentID:      doc.ID,
			KnowledgeBaseID: doc.KnowledgeBaseID,
			Content:         pc.Content,
			ChunkIndex:      i,
			TokenCount:      len(strings.Fields(pc.Content)),
			Metadata:        metadata,
		}
		chunks = append(chunks, chunk)
	}

	// Link chunks in document order so context expansion can walk neighbors.
	for i := range chunks {
		if i > 0 {
			chunks[i].PrevChunkID = chunks[i-1].ID
		}
		if i < len(chunks)-1 {
			chunks[i].NextChunkID = chunks[i+1].ID
		}
	}

	// Enrich each chunk with LLM-generated questions (HyDE at index time).
	s.enrichChunksWithQuestions(ctx, doc, chunks)

	chunkContents := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		chunkContents = append(chunkContents, buildEmbeddingText(doc.Title, chunk.Content, chunk.Metadata))
	}

	if err := s.chunkRepo.BatchCreate(ctx, chunks); err != nil {
		s.failDocument(ctx, doc.ID, fmt.Sprintf("failed to save chunks: %v", err))
		return
	}

	// Step 4: Generate embeddings
	trace.Logf(ctx, "Generating embeddings for %d chunks", len(chunkContents))
	embeddings, err := s.embedding.BatchEmbedWithPool(ctx, chunkContents)
	if err != nil {
		if errors.Is(err, ErrEmbeddingKeyRejected) {
			s.failDocument(ctx, doc.ID, ErrEmbeddingKeyRejected.Error())
		} else if errors.Is(err, ErrNoEmbeddingKey) {
			s.failDocument(ctx, doc.ID, ErrNoEmbeddingKey.Error())
		} else {
			s.failDocument(ctx, doc.ID, fmt.Sprintf("embedding generation failed: %v", err))
		}
		return
	}

	// Step 5: Store in Qdrant
	dimension := s.embedding.Dimension()
	if err := s.qdrant.EnsureCollection(ctx, dimension); err != nil {
		s.failDocument(ctx, doc.ID, fmt.Sprintf("qdrant collection setup failed: %v", err))
		return
	}

	points := make([]*vectorstore.VectorPoint, 0, len(chunks))
	for i, chunk := range chunks {
		if i < len(embeddings) && embeddings[i] != nil {
			points = append(points, &vectorstore.VectorPoint{
				ID:              chunk.ID,
				Vector:          embeddings[i],
				Content:         chunk.Content,
				DocumentID:      doc.ID,
				KnowledgeBaseID: doc.KnowledgeBaseID,
				ChunkID:         chunk.ID,
				ChunkIndex:      chunk.ChunkIndex,
				Metadata:        chunk.Metadata,
			})
		}
	}

	// Batch upsert in groups of 40
	for i := 0; i < len(points); i += 40 {
		end := i + 40
		if end > len(points) {
			end = len(points)
		}
		if err := s.qdrant.Upsert(ctx, dimension, points[i:end]); err != nil {
			s.failDocument(ctx, doc.ID, fmt.Sprintf("qdrant upsert failed: %v", err))
			return
		}
	}

	// Step 6: (Optional) Extract entities for Neo4j
	hasModel := s.modelFor(ctx) != nil
	if !hasModel {
		trace.Logf(ctx, "No model available for %s: skipping question generation, entity and resume extraction", doc.FileName)
	}
	if s.neo4j != nil && s.config.Neo4j.Enable {
		if !hasModel {
			trace.Logf(ctx, "Skipping entity extraction: no LLM client configured")
		} else {
			s.extractAndStoreEntities(ctx, doc, chunks)
		}
	} else {
		trace.Logf(ctx, "Skipping entity extraction: neo4j_nil=%v, neo4j_enable=%v", s.neo4j == nil, s.config.Neo4j.Enable)
	}

	// Step 6.5: Type-specific processing
	kb, err := s.kbRepo.GetByID(ctx, doc.KnowledgeBaseID)
	if err == nil {
		switch kb.Type {
		case "resume":
			s.processResumeDocument(ctx, doc, chunks)
		}
	}

	// Step 7: Update document status
	if err := s.docRepo.UpdateChunkCount(ctx, doc.ID, len(chunks)); err != nil {
		trace.Logf(ctx, "Failed to update chunk count: %v", err)
	}
	if err := s.docRepo.UpdateStatus(ctx, doc.ID, models.DocStatusReady, ""); err != nil {
		trace.Logf(ctx, "Failed to update document status: %v", err)
	}
	if err := s.kbRepo.IncrementDocCount(ctx, doc.KnowledgeBaseID, 1); err != nil {
		trace.Logf(ctx, "Failed to increment KB doc count: %v", err)
	}

	trace.Logf(ctx, "Document processed successfully: %s (%d chunks)", doc.FileName, len(chunks))
}

// processResumeDocument extracts structured resume data and creates resume-specific Neo4j entities.
func (s *DocumentService) processResumeDocument(ctx context.Context, doc *models.Document, chunks []*models.Chunk) {
	model := s.modelFor(ctx)
	if model == nil || s.resumeProfileRepo == nil {
		return
	}

	trace.Logf(ctx, "Processing resume document: %s", doc.FileName)

	// Combine all chunk contents (resumes are typically short)
	var combinedText strings.Builder
	for _, chunk := range chunks {
		combinedText.WriteString(chunk.Content)
		combinedText.WriteString("\n\n")
	}

	// Extract structured resume data via LLM
	prompt := strings.Replace(s.config.Prompts.ResumeExtraction, "{{.Text}}", combinedText.String(), 1)
	resp, err := model.Chat(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, llm.Options{Temperature: 0.1, MaxTokens: 4096})
	if err != nil {
		trace.Logf(ctx, "Resume extraction failed: %v", err)
		return
	}

	// Parse the structured response
	profile := parseResumeProfile(resp, doc.ID, doc.KnowledgeBaseID)
	if profile == nil {
		trace.Logf(ctx, "Failed to parse resume profile from LLM response")
		return
	}

	// Store in resume_profiles table
	if err := s.resumeProfileRepo.Create(ctx, profile); err != nil {
		trace.Logf(ctx, "Failed to store resume profile: %v", err)
		return
	}
	trace.Logf(ctx, "Stored resume profile for candidate: %s (doc: %s)", profile.CandidateName, doc.ID)

	// Create resume-specific Neo4j entities with typed relationships
	if s.neo4j != nil && s.config.Neo4j.Enable {
		s.extractResumeEntities(ctx, doc, profile)
	}
}

// resumeExtracted is the expected JSON structure from the LLM resume
// extraction. Models do not always follow the requested types (a year comes
// back as 2022, a phone number as a number, skills as one string), so every
// field accepts the near-miss shapes instead of failing the whole profile.
type resumeExtracted struct {
	CandidateName flexString  `json:"candidate_name"`
	Email         flexString  `json:"email"`
	Phone         flexString  `json:"phone"`
	Summary       flexString  `json:"summary"`
	Skills        flexStrings `json:"skills"`
	Experience    []struct {
		Company     flexString `json:"company"`
		Role        flexString `json:"role"`
		Duration    flexString `json:"duration"`
		Description flexString `json:"description"`
	} `json:"experience"`
	Education []struct {
		Institution flexString `json:"institution"`
		Degree      flexString `json:"degree"`
		Year        flexString `json:"year"`
	} `json:"education"`
	Certifications flexStrings `json:"certifications"`
}

// flexString decodes a JSON string, number or boolean as text; null and any
// other shape (object, array) decode as "". It encodes as a plain string.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	raw := strings.TrimSpace(string(b))
	switch {
	case raw == "null" || raw == "":
		*f = ""
	case raw[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(strings.TrimSpace(s))
	case raw[0] == '{' || raw[0] == '[':
		*f = ""
	default: // number or boolean: keep its literal text (2022, 3.5, true)
		*f = flexString(raw)
	}
	return nil
}

// flexStrings decodes a JSON array of scalars, or a single comma-separated
// string, as a list of non-empty strings. It encodes as a JSON string array.
type flexStrings []string

func (f *flexStrings) UnmarshalJSON(b []byte) error {
	raw := strings.TrimSpace(string(b))
	var out []string
	switch {
	case raw == "null" || raw == "":
	case raw[0] == '[':
		var items []flexString
		if err := json.Unmarshal(b, &items); err != nil {
			return err
		}
		for _, it := range items {
			if it != "" {
				out = append(out, string(it))
			}
		}
	default:
		var one flexString
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		for _, part := range strings.Split(string(one), ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	*f = out
	return nil
}

func parseResumeProfile(response string, documentID, kbID string) *models.ResumeProfile {
	response = strings.TrimSpace(response)

	// Remove markdown code blocks if present
	response = strings.TrimPrefix(response, "```json")
	response = strings.TrimPrefix(response, "```")
	response = strings.TrimSuffix(response, "```")
	response = strings.TrimSpace(response)

	// Find JSON object
	start := strings.Index(response, "{")
	end := strings.LastIndex(response, "}")
	if start == -1 || end == -1 || end <= start {
		log.Printf("Resume extraction response has no JSON object")
		return nil
	}
	jsonStr := response[start : end+1]

	var extracted resumeExtracted
	if err := json.Unmarshal([]byte(jsonStr), &extracted); err != nil {
		log.Printf("Failed to parse resume JSON: %v", err)
		return nil
	}

	if extracted.CandidateName == "" {
		log.Printf("Resume extraction returned empty candidate name")
		return nil
	}

	// Marshal structured fields to JSON strings for DB storage
	skillsJSON, _ := json.Marshal(extracted.Skills)
	expJSON, _ := json.Marshal(extracted.Experience)
	eduJSON, _ := json.Marshal(extracted.Education)
	certJSON, _ := json.Marshal(extracted.Certifications)
	rawJSON, _ := json.Marshal(extracted)

	return &models.ResumeProfile{
		ID:              uuid.New().String(),
		DocumentID:      documentID,
		KnowledgeBaseID: kbID,
		CandidateName:   string(extracted.CandidateName),
		Email:           string(extracted.Email),
		Phone:           string(extracted.Phone),
		Summary:         string(extracted.Summary),
		Skills:          string(skillsJSON),
		Experience:      string(expJSON),
		Education:       string(eduJSON),
		Certifications:  string(certJSON),
		RawExtracted:    string(rawJSON),
	}
}

// extractResumeEntities creates typed Neo4j entities from structured resume data
func (s *DocumentService) extractResumeEntities(ctx context.Context, doc *models.Document, profile *models.ResumeProfile) {
	trace.Logf(ctx, "Creating resume Neo4j entities for: %s", profile.CandidateName)

	// Create the candidate entity
	entities := []*vectorstore.GraphEntity{
		{
			Name:        profile.CandidateName,
			Type:        "candidate",
			Description: profile.Summary,
			DocumentID:  doc.ID,
		},
	}

	// Parse skills and create skill entities
	var skills []string
	json.Unmarshal([]byte(profile.Skills), &skills)
	for _, skill := range skills {
		entities = append(entities, &vectorstore.GraphEntity{
			Name:       skill,
			Type:       "skill",
			DocumentID: doc.ID,
		})
	}

	// Parse experience and create company entities
	var experience []struct {
		Company     string `json:"company"`
		Role        string `json:"role"`
		Duration    string `json:"duration"`
		Description string `json:"description"`
	}
	json.Unmarshal([]byte(profile.Experience), &experience)
	for _, exp := range experience {
		if exp.Company != "" {
			entities = append(entities, &vectorstore.GraphEntity{
				Name:        exp.Company,
				Type:        "company",
				Description: fmt.Sprintf("%s (%s)", exp.Role, exp.Duration),
				DocumentID:  doc.ID,
			})
		}
	}

	// Parse education and create institution entities
	var education []struct {
		Institution string `json:"institution"`
		Degree      string `json:"degree"`
		Year        string `json:"year"`
	}
	json.Unmarshal([]byte(profile.Education), &education)
	for _, edu := range education {
		if edu.Institution != "" {
			entities = append(entities, &vectorstore.GraphEntity{
				Name:        edu.Institution,
				Type:        "institution",
				Description: fmt.Sprintf("%s (%s)", edu.Degree, edu.Year),
				DocumentID:  doc.ID,
			})
		}
	}

	// Store all entities
	if err := s.neo4j.AddEntities(ctx, doc.KnowledgeBaseID, entities); err != nil {
		trace.Logf(ctx, "Failed to store resume entities in Neo4j: %v", err)
		return
	}

	// Create typed relationships
	var relations []*vectorstore.GraphRelation

	for _, skill := range skills {
		relations = append(relations, &vectorstore.GraphRelation{
			SourceName: profile.CandidateName,
			TargetName: skill,
			Relation:   "HAS_SKILL",
		})
	}

	for _, exp := range experience {
		if exp.Company != "" {
			relations = append(relations, &vectorstore.GraphRelation{
				SourceName:  profile.CandidateName,
				TargetName:  exp.Company,
				Relation:    "WORKED_AT",
				Description: fmt.Sprintf("%s (%s)", exp.Role, exp.Duration),
			})
		}
	}

	for _, edu := range education {
		if edu.Institution != "" {
			relations = append(relations, &vectorstore.GraphRelation{
				SourceName:  profile.CandidateName,
				TargetName:  edu.Institution,
				Relation:    "STUDIED_AT",
				Description: fmt.Sprintf("%s (%s)", edu.Degree, edu.Year),
			})
		}
	}

	// Parse certifications
	var certifications []string
	json.Unmarshal([]byte(profile.Certifications), &certifications)
	for _, cert := range certifications {
		entities = append(entities, &vectorstore.GraphEntity{
			Name:       cert,
			Type:       "certification",
			DocumentID: doc.ID,
		})
		relations = append(relations, &vectorstore.GraphRelation{
			SourceName: profile.CandidateName,
			TargetName: cert,
			Relation:   "HAS_CERTIFICATION",
		})
	}

	// Store certification entities (they were appended but not yet stored)
	if len(certifications) > 0 {
		certEntities := make([]*vectorstore.GraphEntity, 0, len(certifications))
		for _, cert := range certifications {
			certEntities = append(certEntities, &vectorstore.GraphEntity{
				Name:       cert,
				Type:       "certification",
				DocumentID: doc.ID,
			})
		}
		if err := s.neo4j.AddEntities(ctx, doc.KnowledgeBaseID, certEntities); err != nil {
			trace.Logf(ctx, "Failed to store certification entities: %v", err)
		}
	}

	if len(relations) > 0 {
		if err := s.neo4j.AddTypedRelations(ctx, doc.KnowledgeBaseID, relations); err != nil {
			trace.Logf(ctx, "Failed to store resume relations in Neo4j: %v", err)
		} else {
			trace.Logf(ctx, "Stored %d typed relations for candidate %s", len(relations), profile.CandidateName)
		}
	}
}

func (s *DocumentService) extractAndStoreEntities(ctx context.Context, doc *models.Document, chunks []*models.Chunk) {
	model := s.modelFor(ctx)
	if model == nil {
		return
	}
	trace.Logf(ctx, "Extracting entities for document: %s", doc.FileName)

	// Combine a sample of chunks for entity extraction
	var combinedText strings.Builder
	maxChunks := 10
	if len(chunks) < maxChunks {
		maxChunks = len(chunks)
	}
	for i := 0; i < maxChunks; i++ {
		combinedText.WriteString(chunks[i].Content)
		combinedText.WriteString("\n\n")
	}

	prompt := strings.Replace(s.config.Prompts.EntityExtraction, "{{.Text}}", combinedText.String(), 1)

	resp, err := model.Chat(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, llm.Options{Temperature: 0.1, MaxTokens: 2048})
	if err != nil {
		trace.Logf(ctx, "Entity extraction failed: %v", err)
		return
	}

	// Parse entities from response
	entities := parseEntities(resp, doc.ID, chunks)
	if len(entities) > 0 {
		if err := s.neo4j.AddEntities(ctx, doc.KnowledgeBaseID, entities); err != nil {
			trace.Logf(ctx, "Failed to store entities in neo4j: %v", err)
		} else {
			trace.Logf(ctx, "Stored %d entities in neo4j for document %s", len(entities), doc.ID)
		}
	}
}

func parseEntities(response string, documentID string, chunks []*models.Chunk) []*vectorstore.GraphEntity {
	// Try to extract JSON array from response
	response = strings.TrimSpace(response)
	start := strings.Index(response, "[")
	end := strings.LastIndex(response, "]")
	if start == -1 || end == -1 || end <= start {
		return nil
	}
	jsonStr := response[start : end+1]

	var rawEntities []struct {
		Name        string `json:"name"`
		Type        string `json:"type"`
		Description string `json:"description"`
	}

	if err := json.Unmarshal([]byte(jsonStr), &rawEntities); err != nil {
		log.Printf("Failed to parse entities JSON: %v", err)
		return nil
	}

	chunkIDs := make([]string, 0, len(chunks))
	for _, c := range chunks {
		chunkIDs = append(chunkIDs, c.ID)
	}

	entities := make([]*vectorstore.GraphEntity, 0, len(rawEntities))
	for _, e := range rawEntities {
		entities = append(entities, &vectorstore.GraphEntity{
			Name:        e.Name,
			Type:        e.Type,
			Description: e.Description,
			DocumentID:  documentID,
			ChunkIDs:    chunkIDs,
		})
	}

	return entities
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

func (s *DocumentService) GetChunks(ctx context.Context, userID, docID string) ([]*models.Chunk, error) {
	if _, err := s.ownedDoc(ctx, userID, docID); err != nil {
		return nil, err
	}
	return s.chunkRepo.ListByDocumentID(ctx, docID)
}

// purgeDocumentData removes everything derived from a document: vectors, graph
// entities, resume profile and chunks. Failures are logged, not fatal.
func (s *DocumentService) purgeDocumentData(ctx context.Context, doc *models.Document) {
	if s.qdrant != nil && s.embedding != nil {
		if err := s.qdrant.DeleteByDocumentID(ctx, s.embedding.Dimension(), doc.ID); err != nil {
			trace.Logf(ctx, "Failed to delete vectors from qdrant: %v", err)
		}
	}
	if s.neo4j != nil && s.config.Neo4j.Enable {
		if err := s.neo4j.DeleteByDocumentID(ctx, doc.KnowledgeBaseID, doc.ID); err != nil {
			trace.Logf(ctx, "Failed to delete entities from neo4j: %v", err)
		}
	}
	if s.resumeProfileRepo != nil {
		if err := s.resumeProfileRepo.DeleteByDocumentID(ctx, doc.ID); err != nil {
			trace.Logf(ctx, "Failed to delete resume profile: %v", err)
		}
	}
	if err := s.chunkRepo.DeleteByDocumentID(ctx, doc.ID); err != nil {
		trace.Logf(ctx, "Failed to delete chunks: %v", err)
	}
}

func (s *DocumentService) Delete(ctx context.Context, userID, id string) error {
	doc, err := s.ownedDoc(ctx, userID, id)
	if err != nil {
		return err
	}

	s.purgeDocumentData(ctx, doc)

	// Delete the stored file (disk or object storage, wherever it was saved).
	if err := s.files.Delete(ctx, doc.FilePath); err != nil {
		trace.Logf(ctx, "Failed to delete file for document %s: %v", doc.ID, err)
	}

	// The count only rises when processing succeeds, so only a ready
	// document takes one away.
	if doc.Status == models.DocStatusReady {
		if err := s.kbRepo.IncrementDocCount(ctx, doc.KnowledgeBaseID, -1); err != nil {
			trace.Logf(ctx, "Failed to decrement KB doc count: %v", err)
		}
	}

	return s.docRepo.Delete(ctx, id)
}

func (s *DocumentService) failDocument(ctx context.Context, docID, errMsg string) {
	trace.Logf(ctx, "Document processing failed [%s]: %s", docID, errMsg)
	if err := s.docRepo.UpdateStatus(ctx, docID, models.DocStatusFailed, errMsg); err != nil {
		trace.Logf(ctx, "Failed to update document status to failed: %v", err)
	}
}

func detectFileType(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".pdf":
		return "pdf"
	case ".docx", ".doc":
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
	if section := sectionFromMetadata(metadata); section != "" {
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

// enrichChunksWithQuestions generates likely user questions for each chunk and
// stores them in the chunk metadata. These questions are embedded and used to
// enrich rerank passages, narrowing the gap between query wording and content.
func (s *DocumentService) enrichChunksWithQuestions(ctx context.Context, doc *models.Document, chunks []*models.Chunk) {
	model := s.modelFor(ctx)
	if model == nil || len(chunks) == 0 {
		return
	}

	const batchSize = 10
	for start := 0; start < len(chunks); start += batchSize {
		end := start + batchSize
		if end > len(chunks) {
			end = len(chunks)
		}
		batch := chunks[start:end]

		var prompt strings.Builder
		prompt.WriteString("For each chunk below, generate 1-3 short questions a user might ask that the chunk answers.\n")
		prompt.WriteString("Return ONLY a JSON object with this exact shape: {\"chunks\":[{\"index\":0,\"questions\":[\"...\"]}]}.\n\n")
		for i, c := range batch {
			fmt.Fprintf(&prompt, "[%d] %s\n\n", i, truncate(c.Content, 400))
		}

		resp, err := model.Chat(ctx, []llm.Message{
			{Role: "user", Content: prompt.String()},
		}, llm.Options{Temperature: 0.2, MaxTokens: 1024})
		if err != nil {
			trace.Logf(ctx, "Question generation failed for %s: %v", doc.FileName, err)
			continue
		}

		questionMap := parseGeneratedQuestions(resp)
		for i, chunk := range batch {
			if questions, ok := questionMap[i]; ok && len(questions) > 0 {
				chunk.Metadata = mergeChunkMetadata(chunk.Metadata, "questions", questions)
			}
		}
	}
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
