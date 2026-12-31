package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/salman/knowledge-base/internal/trace"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// ErrSearchUnavailable means a search found nothing because a source failed.
var ErrSearchUnavailable = errors.New("Couldn't search your knowledge base. Please try again.")

// vectorIndex finds the chunks nearest to a query vector (Qdrant).
type vectorIndex interface {
	Search(ctx context.Context, dimension int, queryVector []float32, topK int, threshold float64, kbID string, docIDs ...string) ([]*vectorstore.SearchResult, error)
}

type SearchService struct {
	embedding         *EmbeddingService
	qdrant            vectorIndex
	neo4j             *vectorstore.Neo4jStore
	chunkRepo         repository.ChunkRepository
	resumeProfileRepo repository.ResumeProfileRepository
	config            *config.Config
}

func NewSearchService(
	embedding *EmbeddingService,
	qdrant *vectorstore.QdrantStore,
	neo4j *vectorstore.Neo4jStore,
	chunkRepo repository.ChunkRepository,
	resumeProfileRepo repository.ResumeProfileRepository,
	cfg *config.Config,
) *SearchService {
	return &SearchService{
		embedding:         embedding,
		qdrant:            qdrant,
		neo4j:             neo4j,
		chunkRepo:         chunkRepo,
		resumeProfileRepo: resumeProfileRepo,
		config:            cfg,
	}
}

type SearchRequest struct {
	Query            string   `json:"query"`
	KnowledgeBaseIDs []string `json:"knowledge_base_ids"`
	TopK             int      `json:"top_k,omitempty"`
}

func (s *SearchService) HybridSearch(ctx context.Context, query string, kbIDs []string, topK int) ([]*vectorstore.SearchResult, error) {
	return s.HybridSearchInDocs(ctx, query, kbIDs, nil, topK)
}

// HybridSearchInDocs is HybridSearch limited to the documents in docIDs; an
// empty docIDs searches the whole knowledge bases. Every source (vector,
// keyword, graph and query expansion) applies the same scope. A failing
// source is an error only when the others find nothing.
func (s *SearchService) HybridSearchInDocs(ctx context.Context, query string, kbIDs, docIDs []string, topK int) ([]*vectorstore.SearchResult, error) {
	if topK <= 0 {
		topK = s.config.Conversation.EmbeddingTopK
	}

	trace.Logf(ctx, "HybridSearch: query=%q, kbIDs=%v, docIDs=%v, topK=%d", query, kbIDs, docIDs, topK)

	// Step 1: Embed the query
	queryVector, err := s.embedding.Embed(ctx, query)
	if err != nil {
		return nil, err
	}

	var vectorResults []*vectorstore.SearchResult
	var keywordResults []*vectorstore.SearchResult
	var nameResults []*vectorstore.SearchResult
	var fuzzyResults []*vectorstore.SearchResult
	var graphResults []*vectorstore.SearchResult
	var mu sync.Mutex
	var wg sync.WaitGroup
	failed := false // a main source (vectors, keywords, chunk text) failed; under mu

	dimension := s.embedding.Dimension()
	threshold := s.config.Conversation.VectorThreshold
	trace.Logf(ctx, "HybridSearch: dimension=%d, threshold=%f", dimension, threshold)

	// Step 1.5: Resolve candidate document IDs (for resume-type KBs). They
	// narrow only the vector search, as before; the caller's docIDs scope
	// applies to every source.
	candidateDocIDs := scopeDocIDs(s.resolveCandidateDocIDs(ctx, query, kbIDs), docIDs)
	if len(candidateDocIDs) > 0 {
		trace.Logf(ctx, "HybridSearch: resolved candidate doc IDs: %v", candidateDocIDs)
	}

	// Step 2: Search Qdrant (vector) + PostgreSQL (keyword) + Neo4j (graph) in parallel
	for _, kbID := range kbIDs {
		wg.Add(1)
		go func(kb string) {
			defer wg.Done()
			var results []*vectorstore.SearchResult
			var err error
			if len(candidateDocIDs) > 0 {
				results, err = s.qdrant.Search(ctx, dimension, queryVector, topK, threshold, kb, candidateDocIDs...)
			} else {
				results, err = s.qdrant.Search(ctx, dimension, queryVector, topK, threshold, kb)
			}
			if err != nil {
				trace.Logf(ctx, "Qdrant search error for KB %s: %v", kb, err)
				mu.Lock()
				failed = true
				mu.Unlock()
				return
			}
			trace.Logf(ctx, "Qdrant returned %d results for KB %s", len(results), kb)
			mu.Lock()
			vectorResults = append(vectorResults, results...)
			mu.Unlock()
		}(kbID)
	}

	// Step 3: Keyword search via PostgreSQL full-text
	if s.chunkRepo != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if keywordResults, err = s.keywordSearch(ctx, query, kbIDs, docIDs, topK); err != nil {
				trace.Logf(ctx, "Keyword search error: %v", err)
				mu.Lock()
				failed = true
				mu.Unlock()
			}
			if len(keywordResults) > 0 {
				trace.Logf(ctx, "Keyword search returned %d results", len(keywordResults))
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			nameResults = s.nameSearch(ctx, query, kbIDs, docIDs, topK)
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			fuzzyResults = s.fuzzySearch(ctx, query, kbIDs, docIDs, topK)
		}()
	}

	// Step 4: Search Neo4j if enabled (entity-based search)
	if s.neo4j != nil && s.config.Neo4j.Enable {
		wg.Add(1)
		go func() {
			defer wg.Done()
			graphResults = inDocs(s.searchGraph(ctx, query, kbIDs), docIDs)
		}()
	}

	wg.Wait()

	// Step 5: Query expansion if vector recall is low
	if s.config.Conversation.EnableQueryExpansion && QueryExpansionAllowed(ctx) && len(vectorResults) < max(1, topK/2) {
		trace.Logf(ctx, "Low recall (%d < %d), expanding query", len(vectorResults), topK/2)
		expansionResults := s.expandAndSearch(ctx, query, kbIDs, docIDs, topK, dimension, threshold)
		if len(expansionResults) > 0 {
			trace.Logf(ctx, "Query expansion added %d results", len(expansionResults))
			vectorResults = append(vectorResults, expansionResults...)
		}
	}

	// Step 6: Reciprocal Rank Fusion across vector, keyword, name, fuzzy and
	// graph sources.
	allResults := fuseRRF(vectorResults, keywordResults, nameResults, fuzzyResults, graphResults)

	// Step 7: Vector hits carry only IDs; fetch their text from Postgres. This
	// runs before the topK cut so dropped hits do not leave the list short.
	allResults, err = s.hydrateResults(ctx, allResults)
	failed = failed || err != nil
	if len(allResults) == 0 && failed {
		return nil, ErrSearchUnavailable
	}

	// Limit to topK
	if len(allResults) > topK {
		allResults = allResults[:topK]
	}

	return allResults, nil
}

// scopeDocIDs combines the resume candidates found from the query with the
// caller's document scope. With a scope, candidates outside it are dropped;
// if none remain, the scope itself is used, so a scoped search never widens.
func scopeDocIDs(candidates, scope []string) []string {
	if len(scope) == 0 {
		return candidates
	}
	in := make(map[string]bool, len(scope))
	for _, id := range scope {
		in[id] = true
	}
	var both []string
	for _, id := range candidates {
		if in[id] {
			both = append(both, id)
		}
	}
	if len(both) > 0 {
		return both
	}
	return scope
}

// inDocs keeps the results of the given documents; an empty docIDs keeps all.
func inDocs(results []*vectorstore.SearchResult, docIDs []string) []*vectorstore.SearchResult {
	if len(docIDs) == 0 {
		return results
	}
	in := make(map[string]bool, len(docIDs))
	for _, id := range docIDs {
		in[id] = true
	}
	kept := results[:0]
	for _, r := range results {
		if in[r.DocumentID] {
			kept = append(kept, r)
		}
	}
	return kept
}

// hydrateResults fills the text, metadata and position of vector hits from Postgres,
// the only place chunk text is stored, with one query for all of them. A hit
// whose chunk is gone, or whose document is not ready (still processing,
// failed or deleted), is dropped. Keyword hits already carry their text, and
// graph hits have no chunk ID; both pass through unchanged.
func (s *SearchService) hydrateResults(ctx context.Context, results []*vectorstore.SearchResult) ([]*vectorstore.SearchResult, error) {
	if s.chunkRepo == nil {
		return results, nil
	}
	var ids []string
	for _, r := range results {
		if needsHydration(r) {
			ids = append(ids, r.ChunkID)
		}
	}
	if len(ids) == 0 {
		return results, nil
	}

	chunks, err := s.chunkRepo.ListSearchableByIDs(ctx, ids)
	if err != nil {
		// Without the text these hits are useless to the caller; keep the rest.
		trace.Logf(ctx, "Loading chunk text for %d vector hits failed: %v", len(ids), err)
		chunks = nil
	}
	byID := make(map[string]*models.Chunk, len(chunks))
	for _, c := range chunks {
		byID[c.ID] = c
	}

	kept := results[:0]
	dropped := 0
	for _, r := range results {
		if needsHydration(r) {
			c, ok := byID[r.ChunkID]
			if !ok {
				dropped++
				continue
			}
			r.Content = c.Content
			r.Metadata = c.Metadata
			r.ChunkIndex = c.ChunkIndex
		}
		kept = append(kept, r)
	}
	if dropped > 0 {
		trace.Logf(ctx, "Dropped %d vector hits whose chunk is gone or not ready", dropped)
	}
	return kept, err
}

// needsHydration reports whether r is a vector hit still waiting for its text.
func needsHydration(r *vectorstore.SearchResult) bool {
	return r.ChunkID != "" && r.Content == ""
}

// fuseRRF combines multiple ranked result lists with Reciprocal Rank Fusion.
// It ignores the raw score magnitudes (which are not comparable across sources)
// and only uses each result's rank within its source list.
func fuseRRF(sources ...[]*vectorstore.SearchResult) []*vectorstore.SearchResult {
	const k = 60

	type entry struct {
		result *vectorstore.SearchResult
		score  float64
	}
	fused := map[string]*entry{}
	var order []*entry // first seen first, so ties keep the source order

	for _, source := range sources {
		ranked := append([]*vectorstore.SearchResult(nil), source...)
		sort.SliceStable(ranked, func(i, j int) bool {
			return ranked[i].Score > ranked[j].Score
		})
		for rank, r := range ranked {
			key := r.ChunkID
			if key == "" {
				key = r.Content
			}
			e := fused[key]
			if e == nil {
				e = &entry{result: r}
				fused[key] = e
				order = append(order, e)
			}
			e.score += 1.0 / (k + float64(rank+1))
		}
	}

	results := make([]*vectorstore.SearchResult, 0, len(order))
	for _, e := range order {
		r := e.result
		r.Score = e.score
		r.OriginalScore = e.score
		results = append(results, r)
	}

	sort.SliceStable(results, func(i, j int) bool {
		return results[i].Score > results[j].Score
	})

	return results
}

// keywordSearch performs PostgreSQL full-text search and converts results to SearchResult
func (s *SearchService) keywordSearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) ([]*vectorstore.SearchResult, error) {
	ftResults, err := s.chunkRepo.FullTextSearch(ctx, query, kbIDs, docIDs, topK)
	if err != nil || len(ftResults) == 0 {
		return nil, err
	}

	normalized := normalizeKeywordScores(ftResults)

	results := make([]*vectorstore.SearchResult, 0, len(ftResults))
	for i, r := range ftResults {
		results = append(results, &vectorstore.SearchResult{
			ID:              r.ID,
			Content:         r.Content,
			Score:           normalized[i],
			OriginalScore:   normalized[i],
			DocumentID:      r.DocumentID,
			KnowledgeBaseID: r.KnowledgeBaseID,
			ChunkID:         r.ID,
			ChunkIndex:      r.ChunkIndex,
			MatchType:       "keyword",
			Metadata:        r.Metadata,
		})
	}
	return results, nil
}

// fuzzySearch matches query words that no chunk contains (typos, partial
// words) by trigram similarity. It is its own list in the fusion, so these
// matches add to the keyword list instead of competing with its ranks.
func (s *SearchService) fuzzySearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) []*vectorstore.SearchResult {
	terms, rows, err := s.chunkRepo.FuzzySearch(ctx, query, kbIDs, docIDs, topK)
	if err != nil {
		trace.Logf(ctx, "Fuzzy keyword search error: %v", err)
		return nil
	}
	if len(terms) == 0 {
		return nil
	}
	trace.Logf(ctx, "Fuzzy keyword search for unknown words %v returned %d results", terms, len(rows))
	return rankedResults(rows, "fuzzy")
}

// nameSearch finds the chunks about exactly the things query names. As its
// own list in the fusion it puts "billing-api" before "billing-api-v2".
func (s *SearchService) nameSearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int) []*vectorstore.SearchResult {
	rows, err := s.chunkRepo.NameSearch(ctx, query, kbIDs, docIDs, topK)
	if err != nil {
		trace.Logf(ctx, "Name search error: %v", err)
		return nil
	}
	if len(rows) > 0 {
		trace.Logf(ctx, "Name search returned %d results", len(rows))
	}
	return rankedResults(rows, "keyword")
}

func rankedResults(rows []repository.FullTextResult, matchType string) []*vectorstore.SearchResult {
	results := make([]*vectorstore.SearchResult, 0, len(rows))
	for _, r := range rows {
		results = append(results, &vectorstore.SearchResult{
			ID:              r.ID,
			Content:         r.Content,
			Score:           r.Rank,
			OriginalScore:   r.Rank,
			DocumentID:      r.DocumentID,
			KnowledgeBaseID: r.KnowledgeBaseID,
			ChunkID:         r.ID,
			ChunkIndex:      r.ChunkIndex,
			MatchType:       matchType,
			Metadata:        r.Metadata,
		})
	}
	return results
}

// normalizeKeywordScores normalizes full-text ranks to 0..1 using robust
// percentile bounds (5th/95th) instead of a single max value, so a few
// outlier scores do not squash the rest of the distribution.
func normalizeKeywordScores(results []repository.FullTextResult) []float64 {
	out := make([]float64, len(results))
	if len(results) == 0 {
		return out
	}
	if len(results) == 1 {
		out[0] = 1.0
		return out
	}

	minS := results[0].Rank
	maxS := minS
	ranks := make([]float64, len(results))
	for i, r := range results {
		ranks[i] = r.Rank
		if r.Rank < minS {
			minS = r.Rank
		}
		if r.Rank > maxS {
			maxS = r.Rank
		}
	}

	normalizeMin := minS
	normalizeMax := maxS
	if len(ranks) >= 10 {
		sorted := append([]float64(nil), ranks...)
		sort.Float64s(sorted)
		normalizeMin = sorted[len(sorted)*5/100]
		normalizeMax = sorted[len(sorted)*95/100]
	}

	span := normalizeMax - normalizeMin
	if span <= 0 {
		for i := range out {
			out[i] = 1.0
		}
		return out
	}

	for i, rank := range ranks {
		v := rank
		if v < normalizeMin {
			v = normalizeMin
		} else if v > normalizeMax {
			v = normalizeMax
		}
		out[i] = (v - normalizeMin) / span
	}
	return out
}

// expandAndSearch generates query variants and re-searches with relaxed threshold
func (s *SearchService) expandAndSearch(ctx context.Context, query string, kbIDs, docIDs []string, topK int, dimension int, threshold float64) []*vectorstore.SearchResult {
	expansions := expandQueries(query)
	if len(expansions) == 0 {
		return nil
	}

	relaxedThreshold := threshold * 0.7
	if relaxedThreshold < 0.1 {
		relaxedThreshold = 0.1
	}

	var allResults []*vectorstore.SearchResult
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, expQuery := range expansions {
		wg.Add(1)
		go func(q string) {
			defer wg.Done()

			// Embed the expanded query
			vec, err := s.embedding.Embed(ctx, q)
			if err != nil {
				trace.Logf(ctx, "Expansion embed error for %q: %v", q, err)
				return
			}

			// Search each KB
			for _, kbID := range kbIDs {
				results, err := s.qdrant.Search(ctx, dimension, vec, topK, relaxedThreshold, kbID, docIDs...)
				if err != nil {
					trace.Logf(ctx, "Expansion search error for KB %s: %v", kbID, err)
					continue
				}
				if len(results) > 0 {
					for _, r := range results {
						r.OriginalScore = r.Score
					}
					mu.Lock()
					allResults = append(allResults, results...)
					mu.Unlock()
				}
			}
		}(expQuery)
	}

	wg.Wait()
	return allResults
}

func (s *SearchService) searchGraph(ctx context.Context, query string, kbIDs []string) []*vectorstore.SearchResult {
	// Extract potential entity names from the query (simple approach: use the query words)
	words := extractQueryTerms(query)
	if len(words) == 0 {
		return nil
	}

	var results []*vectorstore.SearchResult
	for _, kbID := range kbIDs {
		entities, err := s.neo4j.SearchEntities(ctx, kbID, words, 10)
		if err != nil {
			trace.Logf(ctx, "Neo4j search error for KB %s: %v", kbID, err)
			continue
		}

		for _, entity := range entities {
			// Build rich content including entity info and its relations
			var content strings.Builder
			content.WriteString(fmt.Sprintf("[Entity: %s (%s)] %s", entity.Name, entity.Type, entity.Description))

			// Include relations in the context so the LLM can reason about connections
			if len(entity.Relations) > 0 {
				content.WriteString("\nRelations:")
				for _, rel := range entity.Relations {
					content.WriteString(fmt.Sprintf("\n  - %s %s %s", entity.Name, rel.Relation, rel.Name))
				}
			}

			results = append(results, &vectorstore.SearchResult{
				Content:         content.String(),
				Score:           0.7, // Graph matches with relations get a higher base score
				KnowledgeBaseID: kbID,
				DocumentID:      entity.DocumentID,
				MatchType:       "graph",
			})
		}
	}

	return results
}

// --- Query Expansion (No LLM) ---

// Common English stopwords
var stopwords = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "was": true, "were": true,
	"be": true, "been": true, "being": true, "have": true, "has": true, "had": true,
	"do": true, "does": true, "did": true, "will": true, "would": true, "could": true,
	"should": true, "may": true, "might": true, "must": true, "can": true,
	"to": true, "of": true, "in": true, "for": true, "on": true, "with": true, "at": true,
	"by": true, "from": true, "as": true, "into": true, "through": true, "about": true,
	"what": true, "how": true, "why": true, "when": true, "where": true, "which": true,
	"who": true, "whom": true, "whose": true, "that": true, "this": true, "these": true,
	"those": true, "it": true, "its": true, "and": true, "or": true, "but": true,
	"not": true, "no": true, "if": true, "then": true, "so": true,
}

var questionWordPattern = regexp.MustCompile(`(?i)^(what\s+is|what\s+are|how\s+to|how\s+does|how\s+do|how\s+can|why\s+does|why\s+do|why\s+is|where\s+is|where\s+are|when\s+did|when\s+does|who\s+is|who\s+are|tell\s+me\s+about|explain|describe|list)\s+`)

// expandQueries generates query variants locally without LLM
func expandQueries(query string) []string {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}

	seen := map[string]bool{strings.ToLower(query): true}
	var expansions []string

	addIfNew := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || len(s) < 3 {
			return
		}
		key := strings.ToLower(s)
		if seen[key] {
			return
		}
		seen[key] = true
		expansions = append(expansions, s)
	}

	// 1. Remove stopwords → keyword-only variant
	keywords := extractKeywords(query)
	if len(keywords) >= 2 {
		addIfNew(strings.Join(keywords, " "))
	}

	// 2. Remove leading question words
	cleaned := questionWordPattern.ReplaceAllString(query, "")
	if cleaned != query {
		addIfNew(cleaned)
	}

	// 3. Extract quoted phrases
	for _, phrase := range extractPhrases(query) {
		addIfNew(phrase)
	}

	// 4. Split by delimiters and use longer segments
	for _, seg := range splitByDelimiters(query) {
		if len(seg) > 5 {
			addIfNew(seg)
		}
	}

	// Limit to 5 expansions
	if len(expansions) > 5 {
		expansions = expansions[:5]
	}

	if len(expansions) > 0 {
		log.Printf("Query expansion: %q -> %v", query, expansions)
	}

	return expansions
}

func extractKeywords(text string) []string {
	words := strings.Fields(text)
	var keywords []string
	for _, w := range words {
		w = strings.Trim(w, "?!.,;:'\"()[]")
		lower := strings.ToLower(w)
		if !stopwords[lower] && len(w) > 1 {
			keywords = append(keywords, w)
		}
	}
	return keywords
}

var quotedPhrasePattern = regexp.MustCompile(`["'"'` + "`" + `]([^"'"'` + "`" + `]+)["'"'` + "`" + `]`)

func extractPhrases(text string) []string {
	matches := quotedPhrasePattern.FindAllStringSubmatch(text, -1)
	var phrases []string
	for _, m := range matches {
		if len(m) > 1 && len(m[1]) > 2 {
			phrases = append(phrases, m[1])
		}
	}
	return phrases
}

var delimiterPattern = regexp.MustCompile(`[,;、。！？!?\s]+`)

func splitByDelimiters(text string) []string {
	parts := delimiterPattern.Split(text, -1)
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func extractQueryTerms(query string) []string {
	// Simple word extraction; in production, you'd use the LLM for entity extraction
	words := strings.Fields(query)
	var terms []string
	for _, w := range words {
		w = strings.Trim(w, "?!.,;:'\"")
		if len(w) > 2 {
			terms = append(terms, w)
		}
	}
	return terms
}

// resolveCandidateDocIDs checks if the query mentions any candidate names
// from resume profiles and returns their document IDs for scoped search.
func (s *SearchService) resolveCandidateDocIDs(ctx context.Context, query string, kbIDs []string) []string {
	if s.resumeProfileRepo == nil || len(kbIDs) == 0 {
		return nil
	}

	queryLower := strings.ToLower(query)

	// Fetch all candidate profiles for the given KBs
	var allDocIDs []string
	for _, kbID := range kbIDs {
		profiles, err := s.resumeProfileRepo.ListByKnowledgeBaseID(ctx, kbID)
		if err != nil || len(profiles) == 0 {
			continue
		}

		for _, p := range profiles {
			if p.CandidateName == "" {
				continue
			}
			// Check if candidate name appears in query (case-insensitive)
			candidateLower := strings.ToLower(p.CandidateName)

			// Check full name match
			if strings.Contains(queryLower, candidateLower) {
				allDocIDs = append(allDocIDs, p.DocumentID)
				continue
			}

			// Check last name match (for "tell me about Smith")
			parts := strings.Fields(candidateLower)
			if len(parts) > 1 {
				lastName := parts[len(parts)-1]
				if len(lastName) > 2 && strings.Contains(queryLower, lastName) {
					allDocIDs = append(allDocIDs, p.DocumentID)
					continue
				}
			}

			// Check first name match (for "what are John's skills")
			if len(parts) > 0 {
				firstName := parts[0]
				if len(firstName) > 2 && strings.Contains(queryLower, firstName) {
					allDocIDs = append(allDocIDs, p.DocumentID)
				}
			}
		}
	}

	return allDocIDs
}

func deduplicateResults(results []*vectorstore.SearchResult) []*vectorstore.SearchResult {
	seen := make(map[string]bool)
	var unique []*vectorstore.SearchResult

	for _, r := range results {
		key := r.ChunkID
		if key == "" {
			key = r.Content // Fallback for graph results
		}
		if !seen[key] {
			seen[key] = true
			unique = append(unique, r)
		}
	}

	return unique
}

type noExpansionKey struct{}

// WithoutQueryExpansion marks ctx so HybridSearch skips the low-recall query
// expansion. Callers that search many times per request (deep research) use it
// to avoid several extra embedding calls per search.
func WithoutQueryExpansion(ctx context.Context) context.Context {
	return context.WithValue(ctx, noExpansionKey{}, true)
}

// QueryExpansionAllowed reports whether HybridSearch may expand the query.
func QueryExpansionAllowed(ctx context.Context) bool {
	off, _ := ctx.Value(noExpansionKey{}).(bool)
	return !off
}
