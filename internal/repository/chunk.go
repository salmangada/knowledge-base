package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/models"
)

type FullTextResult struct {
	models.Chunk
	Rank float64 `db:"rank"`
}

type ChunkRepository interface {
	BatchCreate(ctx context.Context, chunks []*models.Chunk) error
	GetByID(ctx context.Context, id string) (*models.Chunk, error)
	ListByDocumentID(ctx context.Context, docID string) ([]*models.Chunk, error)
	ListByIDs(ctx context.Context, ids []string) ([]*models.Chunk, error)
	// ListSearchableByIDs is ListByIDs limited to chunks of ready, non-deleted
	// documents: the chunks search may show.
	ListSearchableByIDs(ctx context.Context, ids []string) ([]*models.Chunk, error)
	DeleteByDocumentID(ctx context.Context, docID string) error
	// ListUnembedded returns up to limit chunks of a document whose vectors
	// are not stored yet, in document order.
	ListUnembedded(ctx context.Context, docID string, limit int) ([]*models.Chunk, error)
	MarkEmbedded(ctx context.Context, ids []string) error
	// UpdateMetadata stores the Metadata of each given chunk.
	UpdateMetadata(ctx context.Context, chunks []*models.Chunk) error
	// ListWindows returns each given chunk together with the chunks up to
	// radius positions before and after it in its document, in one query.
	// Overlapping windows share rows; the result is ordered by document and
	// chunk_index. Unknown IDs are skipped.
	ListWindows(ctx context.Context, ids []string, radius int) ([]*models.Chunk, error)
	// FullTextSearch ranks chunks of the given knowledge bases by keyword
	// match. A non-empty docIDs limits it to those documents.
	FullTextSearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) ([]FullTextResult, error)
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
	return r.listIn(ctx, ChunkSelectByIDs, ids)
}

func (r *chunkRepository) ListSearchableByIDs(ctx context.Context, ids []string) ([]*models.Chunk, error) {
	return r.listIn(ctx, ChunkSelectSearchableByIDs, ids)
}

// listIn runs a chunk query whose single "IN (?)" placeholder takes ids.
func (r *chunkRepository) listIn(ctx context.Context, q string, ids []string) ([]*models.Chunk, error) {
	if len(ids) == 0 {
		return []*models.Chunk{}, nil
	}

	query, args, err := sqlx.In(q, ids)
	if err != nil {
		return nil, err
	}
	query = r.db.Rebind(query)

	var chunks []*models.Chunk
	err = r.db.SelectContext(ctx, &chunks, query, args...)
	return chunks, err
}

func (r *chunkRepository) ListUnembedded(ctx context.Context, docID string, limit int) ([]*models.Chunk, error) {
	var chunks []*models.Chunk
	err := r.db.SelectContext(ctx, &chunks, ChunkSelectUnembedded, docID, limit)
	return chunks, err
}

func (r *chunkRepository) MarkEmbedded(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := r.db.ExecContext(ctx, ChunkMarkEmbedded, pq.Array(ids))
	return err
}

func (r *chunkRepository) UpdateMetadata(ctx context.Context, chunks []*models.Chunk) error {
	if len(chunks) == 0 {
		return nil
	}
	ids := make([]string, len(chunks))
	metas := make([]string, len(chunks))
	for i, c := range chunks {
		ids[i] = c.ID
		metas[i] = c.Metadata
		if metas[i] == "" {
			metas[i] = "{}"
		}
	}
	_, err := r.db.ExecContext(ctx, ChunkUpdateMetadata, pq.Array(ids), pq.Array(metas))
	return err
}

func (r *chunkRepository) DeleteByDocumentID(ctx context.Context, docID string) error {
	_, err := r.db.ExecContext(ctx, ChunkDeleteByDocID, docID)
	return err
}

func (r *chunkRepository) ListWindows(ctx context.Context, ids []string, radius int) ([]*models.Chunk, error) {
	if len(ids) == 0 {
		return []*models.Chunk{}, nil
	}
	if radius < 0 {
		radius = 0
	}
	var chunks []*models.Chunk
	err := r.db.SelectContext(ctx, &chunks, ChunkSelectWindows, pq.Array(ids), radius)
	return chunks, err
}

func (r *chunkRepository) FullTextSearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) ([]FullTextResult, error) {
	if len(kbIDs) == 0 || query == "" {
		return nil, nil
	}
	if docIDs == nil {
		docIDs = []string{} // cardinality(NULL) is NULL, not 0
	}

	var results []FullTextResult
	err := r.db.SelectContext(ctx, &results, ChunkFullTextSearch, query, pq.Array(kbIDs), topK, pq.Array(docIDs), keywordCompounds(query))
	return results, err
}

// compoundSkip are words never joined into a compound: question words and
// fillers that only add terms no document contains.
var compoundSkip = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "was": true, "were": true, "be": true,
	"what": true, "which": true, "who": true, "how": true, "why": true, "when": true, "where": true,
	"do": true, "does": true, "did": true, "can": true, "of": true, "for": true, "to": true, "in": true,
	"on": true, "at": true, "by": true, "with": true, "and": true, "or": true, "it": true, "this": true,
	"that": true, "me": true, "my": true, "i": true, "you": true, "about": true, "from": true,
}

// maxCompounds caps the compound terms added to one keyword query.
const maxCompounds = 8

// keywordCompounds returns adjacent query words joined ("big table" ->
// "bigtable"), as a to_tsquery OR list, so a search for two words also finds
// a document that writes them as one. Only letters and digits are kept, so
// the result is always valid to_tsquery input; "" when there are none.
func keywordCompounds(query string) string {
	var words []string
	for _, w := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if !compoundSkip[w] {
			words = append(words, w)
		}
	}
	var out []string
	for i := 0; i+1 < len(words) && len(out) < maxCompounds; i++ {
		out = append(out, words[i]+words[i+1])
	}
	return strings.Join(out, " | ")
}
