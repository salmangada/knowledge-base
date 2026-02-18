package service

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type SearchService struct {
	embedding *EmbeddingService
	qdrant    *vectorstore.QdrantStore
	neo4j     *vectorstore.Neo4jStore
	config    *config.Config
}

func NewSearchService(
	embedding *EmbeddingService,
	qdrant *vectorstore.QdrantStore,
	neo4j *vectorstore.Neo4jStore,
	cfg *config.Config,
) *SearchService {
	return &SearchService{
		embedding: embedding,
		qdrant:    qdrant,
		neo4j:     neo4j,
		config:    cfg,
	}
}

type SearchRequest struct {
	Query            string   `json:"query"`
	KnowledgeBaseIDs []string `json:"knowledge_base_ids"`
	TopK             int      `json:"top_k,omitempty"`
}

func (s *SearchService) HybridSearch(ctx context.Context, query string, kbIDs []string, topK int) ([]*vectorstore.SearchResult, error) {
	if topK <= 0 {
		topK = s.config.Conversation.EmbeddingTopK
	}

	log.Printf("HybridSearch: query=%q, kbIDs=%v, topK=%d", query, kbIDs, topK)

	// Step 1: Embed the query
	queryVector, err := s.embedding.Embed(ctx, query)
	if err != nil {
		return nil, err
	}

	var allResults []*vectorstore.SearchResult
	var mu sync.Mutex
	var wg sync.WaitGroup

	dimension := s.embedding.Dimension()
	threshold := s.config.Conversation.VectorThreshold
	log.Printf("HybridSearch: dimension=%d, threshold=%f", dimension, threshold)

	// Step 2: Search Qdrant for each KB in parallel
	for _, kbID := range kbIDs {
		wg.Add(1)
		go func(kb string) {
			defer wg.Done()
			results, err := s.qdrant.Search(ctx, dimension, queryVector, topK, threshold, kb)
			if err != nil {
				log.Printf("Qdrant search error for KB %s: %v", kb, err)
				return
			}
			log.Printf("Qdrant returned %d results for KB %s", len(results), kb)
			mu.Lock()
			allResults = append(allResults, results...)
			mu.Unlock()
		}(kbID)
	}

	// Step 3: Search Neo4j if enabled (entity-based search)
	if s.neo4j != nil && s.config.Neo4j.Enable {
		wg.Add(1)
		go func() {
			defer wg.Done()
			graphResults := s.searchGraph(ctx, query, kbIDs)
			mu.Lock()
			allResults = append(allResults, graphResults...)
			mu.Unlock()
		}()
	}

	wg.Wait()

	// Deduplicate by chunk ID
	allResults = deduplicateResults(allResults)

	// Sort by score descending
	sort.Slice(allResults, func(i, j int) bool {
		return allResults[i].Score > allResults[j].Score
	})

	// Limit to topK
	if len(allResults) > topK {
		allResults = allResults[:topK]
	}

	return allResults, nil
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
			log.Printf("Neo4j search error for KB %s: %v", kbID, err)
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
