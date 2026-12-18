package deepresearch

import (
	"context"

	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type hybridSearcher interface {
	HybridSearch(ctx context.Context, query string, kbIDs []string, topK int) ([]*vectorstore.SearchResult, error)
}

type crossScorer interface {
	Rerank(ctx context.Context, query string, documents []string) ([]float64, error)
}

type kbSearcher struct {
	search hybridSearcher
	docs   repository.DocumentRepository
	kbs    repository.KnowledgeBaseRepository
}

// NewKBSearcher adapts hybrid search, resolving document titles and KB names once per call.
func NewKBSearcher(s hybridSearcher, docs repository.DocumentRepository, kbs repository.KnowledgeBaseRepository) KBSearcher {
	return &kbSearcher{search: s, docs: docs, kbs: kbs}
}

func (k *kbSearcher) Search(ctx context.Context, query string, kbIDs []string, topK int) ([]KBHit, error) {
	// A run makes many searches; skip the low-recall expansion, which would
	// add several embedding calls to each one.
	results, err := k.search.HybridSearch(service.WithoutQueryExpansion(ctx), query, kbIDs, topK)
	if err != nil {
		return nil, err
	}
	titles := map[string]string{}
	names := map[string]string{}
	hits := make([]KBHit, 0, len(results))
	for _, r := range results {
		if r == nil {
			continue
		}
		if _, seen := titles[r.DocumentID]; !seen {
			title := ""
			if r.DocumentID != "" && k.docs != nil {
				if doc, err := k.docs.GetByID(ctx, r.DocumentID); err == nil && doc != nil {
					title = doc.Title
					if title == "" {
						title = doc.FileName
					}
				}
			}
			titles[r.DocumentID] = title
		}
		if _, seen := names[r.KnowledgeBaseID]; !seen {
			name := ""
			if r.KnowledgeBaseID != "" && k.kbs != nil {
				if kb, err := k.kbs.GetByID(ctx, r.KnowledgeBaseID); err == nil && kb != nil {
					name = kb.Name
				}
			}
			names[r.KnowledgeBaseID] = name
		}
		hits = append(hits, KBHit{
			ChunkID:       r.ChunkID,
			DocumentID:    r.DocumentID,
			KBID:          r.KnowledgeBaseID,
			DocumentTitle: titles[r.DocumentID],
			KBName:        names[r.KnowledgeBaseID],
			Content:       r.Content,
			Score:         r.Score,
		})
	}
	return hits, nil
}

type ranker struct{ ce crossScorer }

// NewRanker scores with the cross-encoder, falling back to BM25. ce may be nil.
func NewRanker(ce crossScorer) Ranker { return &ranker{ce: ce} }

func (r *ranker) Score(ctx context.Context, query string, passages []string) []float64 {
	if r.ce != nil {
		if s, err := r.ce.Rerank(ctx, query, passages); err == nil && len(s) == len(passages) {
			return s
		}
	}
	return BM25Scores(query, passages)
}
