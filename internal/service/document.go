package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type DocumentService struct {
	docRepo   repository.DocumentRepository
	chunkRepo repository.ChunkRepository
	kbRepo    repository.KnowledgeBaseRepository
	docReader *DocReaderClient
	embedding *EmbeddingService
	qdrant    *vectorstore.QdrantStore
	neo4j     *vectorstore.Neo4jStore
	llm       llm.Client
	config    *config.Config
}

func NewDocumentService(
	docRepo repository.DocumentRepository,
	chunkRepo repository.ChunkRepository,
	kbRepo repository.KnowledgeBaseRepository,
	docReader *DocReaderClient,
	embedding *EmbeddingService,
	qdrant *vectorstore.QdrantStore,
	neo4j *vectorstore.Neo4jStore,
	l llm.Client,
	cfg *config.Config,
) *DocumentService {
	return &DocumentService{
		docRepo:   docRepo,
		chunkRepo: chunkRepo,
		kbRepo:    kbRepo,
		docReader: docReader,
		embedding: embedding,
		qdrant:    qdrant,
		neo4j:     neo4j,
		llm:       l,
		config:    cfg,
	}
}

func (s *DocumentService) Upload(ctx context.Context, userID, kbID string, file multipart.File, header *multipart.FileHeader) (*models.Document, error) {
	uploadDir := s.config.Storage.UploadDir
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create upload dir: %w", err)
	}

	fileID := uuid.New().String()
	ext := filepath.Ext(header.Filename)
	filePath := filepath.Join(uploadDir, fileID+ext)

	dst, err := os.Create(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to create file: %w", err)
	}
	defer dst.Close()

	if _, err := io.Copy(dst, file); err != nil {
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

	if err := s.docRepo.Create(ctx, doc); err != nil {
		os.Remove(filePath)
		return nil, fmt.Errorf("failed to save document record: %w", err)
	}

	// Process asynchronously
	go func() {
		bgCtx := context.Background()
		s.processDocument(bgCtx, doc)
	}()

	return doc, nil
}

func (s *DocumentService) processDocument(ctx context.Context, doc *models.Document) {
	log.Printf("Processing document: %s (%s)", doc.FileName, doc.ID)

	// Update status to processing
	if err := s.docRepo.UpdateStatus(ctx, doc.ID, models.DocStatusProcessing, ""); err != nil {
		log.Printf("Failed to update document status: %v", err)
		return
	}

	// Step 1: Read file content
	fileContent, err := os.ReadFile(doc.FilePath)
	if err != nil {
		s.failDocument(ctx, doc.ID, fmt.Sprintf("failed to read file: %v", err))
		return
	}

	// Step 2: Parse document via DocReader gRPC
	chunkSize := s.config.KnowledgeBase.ChunkSize
	chunkOverlap := s.config.KnowledgeBase.ChunkOverlap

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
	chunkContents := make([]string, 0, len(parsedChunks))

	for i, pc := range parsedChunks {
		chunk := &models.Chunk{
			ID:              uuid.New().String(),
			DocumentID:      doc.ID,
			KnowledgeBaseID: doc.KnowledgeBaseID,
			Content:         pc.Content,
			ChunkIndex:      i,
			TokenCount:      len(strings.Fields(pc.Content)),
			Metadata:        "{}",
		}
		chunks = append(chunks, chunk)
		chunkContents = append(chunkContents, pc.Content)
	}

	if err := s.chunkRepo.BatchCreate(ctx, chunks); err != nil {
		s.failDocument(ctx, doc.ID, fmt.Sprintf("failed to save chunks: %v", err))
		return
	}

	// Step 4: Generate embeddings
	log.Printf("Generating embeddings for %d chunks", len(chunkContents))
	embeddings, err := s.embedding.BatchEmbedWithPool(ctx, chunkContents)
	if err != nil {
		s.failDocument(ctx, doc.ID, fmt.Sprintf("embedding generation failed: %v", err))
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
	log.Printf("Neo4j entity extraction check: neo4j=%v, enable=%v, llm=%v", s.neo4j != nil, s.config.Neo4j.Enable, s.llm != nil)
	if s.neo4j != nil && s.config.Neo4j.Enable {
		if s.llm == nil {
			log.Printf("Skipping entity extraction: no LLM client configured")
		} else {
			s.extractAndStoreEntities(ctx, doc, chunks)
		}
	} else {
		log.Printf("Skipping entity extraction: neo4j_nil=%v, neo4j_enable=%v", s.neo4j == nil, s.config.Neo4j.Enable)
	}

	// Step 7: Update document status
	if err := s.docRepo.UpdateChunkCount(ctx, doc.ID, len(chunks)); err != nil {
		log.Printf("Failed to update chunk count: %v", err)
	}
	if err := s.docRepo.UpdateStatus(ctx, doc.ID, models.DocStatusReady, ""); err != nil {
		log.Printf("Failed to update document status: %v", err)
	}
	if err := s.kbRepo.IncrementDocCount(ctx, doc.KnowledgeBaseID, 1); err != nil {
		log.Printf("Failed to increment KB doc count: %v", err)
	}

	log.Printf("Document processed successfully: %s (%d chunks)", doc.FileName, len(chunks))
}

func (s *DocumentService) extractAndStoreEntities(ctx context.Context, doc *models.Document, chunks []*models.Chunk) {
	log.Printf("Extracting entities for document: %s", doc.FileName)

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

	resp, err := s.llm.Chat(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, llm.Options{Temperature: 0.1, MaxTokens: 2048})
	if err != nil {
		log.Printf("Entity extraction failed: %v", err)
		return
	}

	// Parse entities from response
	entities := parseEntities(resp, doc.ID, chunks)
	if len(entities) > 0 {
		if err := s.neo4j.AddEntities(ctx, doc.KnowledgeBaseID, entities); err != nil {
			log.Printf("Failed to store entities in neo4j: %v", err)
		} else {
			log.Printf("Stored %d entities in neo4j for document %s", len(entities), doc.ID)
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

func (s *DocumentService) List(ctx context.Context, kbID string, page, pageSize int) ([]*models.Document, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	return s.docRepo.ListByKnowledgeBase(ctx, kbID, page, pageSize)
}

func (s *DocumentService) Get(ctx context.Context, id string) (*models.Document, error) {
	return s.docRepo.GetByID(ctx, id)
}

func (s *DocumentService) GetChunks(ctx context.Context, docID string) ([]*models.Chunk, error) {
	return s.chunkRepo.ListByDocumentID(ctx, docID)
}

func (s *DocumentService) Delete(ctx context.Context, id string) error {
	doc, err := s.docRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}

	// Delete vectors from Qdrant
	dimension := s.embedding.Dimension()
	if err := s.qdrant.DeleteByDocumentID(ctx, dimension, id); err != nil {
		log.Printf("Failed to delete vectors from qdrant: %v", err)
	}

	// Delete entities from Neo4j
	if s.neo4j != nil && s.config.Neo4j.Enable {
		if err := s.neo4j.DeleteByDocumentID(ctx, doc.KnowledgeBaseID, id); err != nil {
			log.Printf("Failed to delete entities from neo4j: %v", err)
		}
	}

	// Delete chunks from DB
	if err := s.chunkRepo.DeleteByDocumentID(ctx, id); err != nil {
		log.Printf("Failed to delete chunks: %v", err)
	}

	// Delete file from disk
	if doc.FilePath != "" {
		os.Remove(doc.FilePath)
	}

	// Decrement KB doc count
	if err := s.kbRepo.IncrementDocCount(ctx, doc.KnowledgeBaseID, -1); err != nil {
		log.Printf("Failed to decrement KB doc count: %v", err)
	}

	return s.docRepo.Delete(ctx, id)
}

func (s *DocumentService) failDocument(ctx context.Context, docID, errMsg string) {
	log.Printf("Document processing failed [%s]: %s", docID, errMsg)
	if err := s.docRepo.UpdateStatus(ctx, docID, models.DocStatusFailed, errMsg); err != nil {
		log.Printf("Failed to update document status to failed: %v", err)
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
