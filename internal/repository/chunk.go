package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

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
	// CountProgress counts a document's chunks, those embedded and those
	// with generated questions.
	CountProgress(ctx context.Context, docID string) (ChunkProgress, error)
	// ListPage returns a page of a document's chunks and the total; contains filters by text.
	ListPage(ctx context.Context, docID, contains string, offset, limit int) ([]*models.Chunk, int, error)
	MarkEmbedded(ctx context.Context, ids []string) error
	// ResetEmbedded marks every chunk of the document as needing a vector.
	ResetEmbedded(ctx context.Context, documentID string) error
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
	// NameSearch finds the chunks that contain a name the query mentions
	// ("billing-api", "Site A-12") exactly, so not "billing-api-v2", ranked by
	// keyword match. Nothing when the query has no name the documents have.
	NameSearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) ([]FullTextResult, error)
	// FuzzySearch matches the query's words that no chunk of the knowledge
	// bases contains (typos, partial words) by trigram similarity. It returns
	// those words and the chunks containing a similar word, best first.
	FuzzySearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) ([]string, []FullTextResult, error)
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

// ChunkProgress is how far a document's chunks have been processed.
type ChunkProgress struct {
	Total         int `db:"total" json:"chunks"`
	Embedded      int `db:"embedded" json:"embedded"`
	WithQuestions int `db:"with_questions" json:"with_questions"`
}

func (r *chunkRepository) CountProgress(ctx context.Context, docID string) (ChunkProgress, error) {
	var p ChunkProgress
	err := r.db.GetContext(ctx, &p, ChunkCountProgress, docID)
	return p, err
}

// likeEscaper escapes the ILIKE wildcards of a search string.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (r *chunkRepository) ListPage(ctx context.Context, docID, contains string, offset, limit int) ([]*models.Chunk, int, error) {
	pattern := likeEscaper.Replace(contains)
	var total int
	if err := r.db.GetContext(ctx, &total, ChunkCountPage, docID, pattern); err != nil {
		return nil, 0, err
	}
	var chunks []*models.Chunk
	if total > offset {
		if err := r.db.SelectContext(ctx, &chunks, ChunkSelectPage, docID, pattern, limit, offset); err != nil {
			return nil, 0, err
		}
	}
	return chunks, total, nil
}

func (r *chunkRepository) ResetEmbedded(ctx context.Context, documentID string) error {
	_, err := r.db.ExecContext(ctx, ChunkResetEmbedded, documentID)
	return err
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

func (r *chunkRepository) NameSearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) ([]FullTextResult, error) {
	candidates := nameCandidates(query)
	if len(candidates) == 0 || len(kbIDs) == 0 {
		return nil, nil
	}
	var names []string
	if err := r.db.SelectContext(ctx, &names, ChunkRareNames, pq.Array(candidates), pq.Array(kbIDs), maxNameChunks); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, nil
	}
	if docIDs == nil {
		docIDs = []string{}
	}
	var results []FullTextResult
	err := r.db.SelectContext(ctx, &results, ChunkNameSearch, query, pq.Array(kbIDs), topK, pq.Array(docIDs), keywordCompounds(query), pq.Array(longestNames(names)))
	return results, err
}

func (r *chunkRepository) FuzzySearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) ([]string, []FullTextResult, error) {
	terms := fuzzyTerms(query)
	if len(terms) == 0 || len(kbIDs) == 0 {
		return nil, nil, nil
	}
	var unknown []string
	if err := r.db.SelectContext(ctx, &unknown, ChunkUnknownTerms, pq.Array(terms), pq.Array(kbIDs)); err != nil {
		return nil, nil, err
	}
	if len(unknown) == 0 {
		return nil, nil, nil
	}
	if docIDs == nil {
		docIDs = []string{}
	}
	// One "content %> $n" per word, OR-ed: each is a scan of
	// idx_chunks_content_trgm. Scoring every match is what costs (a word
	// similar to one in most chunks matched 100k chunks in 7.8 s), so at most
	// fuzzyCandidates matches are scored: 0.24 s in that worst case, ~10 ms
	// for a word in a few chunks.
	args := []any{pq.Array(kbIDs), pq.Array(docIDs), topK, fuzzyCandidates}
	conds := make([]string, 0, len(unknown))
	sims := make([]string, 0, len(unknown))
	for _, t := range unknown {
		args = append(args, t)
		conds = append(conds, fmt.Sprintf("c.content %%> $%d", len(args)))
		sims = append(sims, fmt.Sprintf("word_similarity($%d, c.content)", len(args)))
	}
	q := `SELECT ` + strings.ReplaceAll(chunkSelectColumnsC, "c.", "m.") + `, GREATEST(` + strings.ReplaceAll(strings.Join(sims, ", "), "c.content", "m.content") + `) AS rank
		FROM (
			SELECT c.* FROM chunks c` + searchableDocJoin + `
			WHERE (` + strings.Join(conds, " OR ") + `)
				AND c.knowledge_base_id = ANY($1)
				AND (cardinality($2::text[]) = 0 OR c.document_id = ANY($2))
			LIMIT $4
		) m
		ORDER BY rank DESC, m.chunk_index, m.document_id
		LIMIT $3`
	var results []FullTextResult
	if err := r.db.SelectContext(ctx, &results, q, args...); err != nil {
		return unknown, nil, err
	}
	return unknown, results, nil
}

// maxFuzzyTerms caps the words one query matches by similarity.
const maxFuzzyTerms = 6

// fuzzyCandidates caps the matching chunks scored per fuzzy search.
const fuzzyCandidates = 300

// fuzzyTerms returns the query's words worth matching by similarity: letters
// and digits only, at least 4 characters (shorter words match too much), not
// question words or fillers, each once.
func fuzzyTerms(query string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if len(w) < 4 || compoundSkip[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) == maxFuzzyTerms {
			break
		}
	}
	return out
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

const (
	// maxNameChunks: a "name" in more chunks than this is an ordinary word
	// ("on-call", "same-day"), which says little about where the answer is.
	maxNameChunks = 200
	// maxNameCandidates caps the names looked up for one query.
	maxNameCandidates = 24
	// maxNameWords is the longest name recognised when typed with spaces.
	maxNameWords = 4
)

var nameToken = regexp.MustCompile(`[\p{L}\p{N}]+(?:[-_.][\p{L}\p{N}]+)*`)

// nameCandidates returns what could be a name in query: words joined by "-",
// "_" or ".", as typed, and runs of 2 to 4 plain words joined by "-", so
// "ora 9" also finds "ORA-9". Which of them are names is up to the documents.
func nameCandidates(query string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(name string) {
		first, _, _ := strings.Cut(name, "-")
		if len(out) < maxNameCandidates && !seen[name] && !compoundSkip[first] && strings.ContainsFunc(name, unicode.IsLetter) {
			seen[name] = true
			out = append(out, name)
		}
	}
	var runs [][]string
	var run []string
	end := func() { runs, run = append(runs, run), nil }
	for _, w := range nameToken.FindAllString(strings.ToLower(query), -1) {
		switch {
		case strings.ContainsAny(w, "-_."):
			add(w)
			end()
		case compoundSkip[w]:
			end()
		default:
			run = append(run, w)
		}
	}
	end()
	for n := 2; n <= maxNameWords; n++ {
		for _, words := range runs {
			for i := 0; i+n <= len(words); i++ {
				add(strings.Join(words[i:i+n], "-"))
			}
		}
	}
	return out
}

// longestNames drops the names that are part of a longer one: a question
// about "cargo-archiver-ng" is not about "cargo-archiver".
func longestNames(names []string) []string {
	var out []string
	for _, name := range names {
		part := slices.ContainsFunc(names, func(longer string) bool {
			return longer != name && strings.Contains("-"+longer+"-", "-"+name+"-")
		})
		if !part {
			out = append(out, name)
		}
	}
	return out
}
