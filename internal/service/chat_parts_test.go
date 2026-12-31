package service

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// partsRepo is a corpus whose keyword search answers each query with its own
// list of chunk IDs, best first, or with an error.
type partsRepo struct {
	corpus
	hits   map[string][]string
	failed map[string]bool
}

func (p *partsRepo) FullTextSearch(_ context.Context, query string, _, _ []string, topK int) ([]repository.FullTextResult, error) {
	if p.failed[query] {
		return nil, errors.New("down")
	}
	var out []repository.FullTextResult
	for i, id := range p.hits[query] {
		if i == topK {
			break
		}
		for _, c := range p.chunks {
			if c.ID == id {
				out = append(out, repository.FullTextResult{Chunk: *c, Rank: 1 - float64(i)/100})
			}
		}
	}
	return out, nil
}

// longChunks makes 14 chunks: too long to be joined or grown, and too many to
// be sent as a whole document.
func longChunks(doc string) []*models.Chunk {
	chunks := docChunks(doc, 14)
	for _, c := range chunks {
		c.Content += strings.Repeat(" "+c.ID, 150)
		c.ChunkIndex *= 10
	}
	return chunks
}

func chunkIDs(chunks []*models.Chunk) []string {
	var out []string
	for _, c := range chunks {
		out = append(out, c.ID)
	}
	return out
}

// lookupParts runs a lookup for a question with two searches, "limits" and
// "price", and returns the chunks that reach the answer model.
func lookupParts(t *testing.T, repo *partsRepo, topK int) ([]string, error) {
	t.Helper()
	search := searchOver(t, &fakeIndex{}, repo, http.StatusOK)
	search.config.Conversation.RerankTopK = topK
	svc := &ChatService{searchSvc: search, chunkRepo: repo, config: search.config}
	pCtx := &chatPipelineContext{
		eventBus: event.NewEventBus(),
		request:  &ChatRequest{Query: "what are the limits and what is the price?", KnowledgeBaseIDs: []string{"kb"}},
		plan:     &QueryPlan{Op: PlanLookup, Searches: []string{"limits", "price"}},
	}
	err := svc.runLookup(context.Background(), pCtx)
	return ids(pCtx.rerankResults), err
}

func TestLookup_EverySearchKeepsItsTwoBestPassages(t *testing.T) {
	limits, price, shared := longChunks("limits"), longChunks("price"), longChunks("shared")
	repo := &partsRepo{corpus: corpus{windowRepo: windowRepo{chunks: slices.Concat(limits, price, shared)}}}
	// Chunks both searches find outrank what only one of them finds.
	repo.hits = map[string][]string{
		"limits": append(chunkIDs(limits[:2]), chunkIDs(shared)...),
		"price":  append(chunkIDs(price[:2]), chunkIDs(shared)...),
	}

	got, err := lookupParts(t, repo, 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 {
		t.Fatalf("context has %d passages, want the usual limit of 6", len(got))
	}
	for _, want := range []string{"limits-0", "limits-1", "price-0", "price-1"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is missing from %v", want, got)
		}
	}
}

func TestLookup_OneFailedSearchDoesNotLoseTheOther(t *testing.T) {
	limits := longChunks("limits")
	repo := &partsRepo{corpus: corpus{windowRepo: windowRepo{chunks: limits}}, hits: map[string][]string{"limits": chunkIDs(limits[:2])}, failed: map[string]bool{"price": true}}
	got, err := lookupParts(t, repo, 6)
	if err != nil || !slices.Equal(got, []string{"limits-0", "limits-1"}) {
		t.Fatalf("got %v, %v", got, err)
	}

	repo.failed["limits"] = true
	if _, err := lookupParts(t, repo, 6); !errors.Is(err, ErrSearchUnavailable) {
		t.Fatalf("err = %v, want the search error when every search failed", err)
	}
}

func TestKeepEachSearch_SurvivesReranking(t *testing.T) {
	hit := func(id string) *vectorstore.SearchResult { return &vectorstore.SearchResult{ChunkID: id, Content: id} }
	a1, a2, b1, b2, c := hit("a1"), hit("a2"), hit("b1"), hit("b2"), hit("c")
	best := bestOfEach([][]*vectorstore.SearchResult{{a1, a2, c}, {b1, a1, b2}, nil})
	if got := ids(best); !slices.Equal(got, []string{"a1", "b1", "a2"}) {
		t.Fatalf("best of each = %v, want each search's first two in turn, once", got)
	}
	// The reranker reordered the hits and dropped b1.
	if got := ids(keepFirst([]*vectorstore.SearchResult{c, a2, a1, b2}, best)); !slices.Equal(got, []string{"a1", "b1", "a2", "c", "b2"}) {
		t.Errorf("kept %v", got)
	}
	if got := ids(keepFirst([]*vectorstore.SearchResult{c, a2}, nil)); !slices.Equal(got, []string{"c", "a2"}) {
		t.Errorf("a single search was reordered: %v", got)
	}
}

func TestResolvePlan_Searches(t *testing.T) {
	docs := catalogOf("Kafka.pdf", "Redis.md")
	plan := func(op string, searches ...string) []string {
		return resolvePlan(plannerReply{Operation: op, Searches: searches}, docs, "q").Searches
	}
	if got := plan("lookup", " kafka retention ", "redis eviction", "Kafka Retention", "", "price", "a fourth"); !slices.Equal(got, []string{"kafka retention", "redis eviction", "price"}) {
		t.Errorf("searches = %q, want the first three different ones", got)
	}
	for name, got := range map[string][]string{
		"one search":            plan("lookup", "kafka retention"),
		"the same search twice": plan("lookup", "kafka retention", "kafka  retention"),
		"a comparison":          plan("compare", "kafka retention", "redis eviction"),
	} {
		if got != nil {
			t.Errorf("%s: searches = %q, want none", name, got)
		}
	}
}

func TestNeedsPlanning_QuestionsWithParts(t *testing.T) {
	for _, q := range []string{
		"what is the retention period and how do I change it?",
		"Who owns the Rate Engine, and what language is it written in?",
		"How long are quotes valid? What happens after that?",
		"what are the dock hours and also the penalty for being late",
		"which team is on call, where do I page them",
	} {
		if !needsPlanning(q, false) {
			t.Errorf("%q has parts and should be planned", q)
		}
	}
	for _, q := range []string{
		"what happens when a lock expires?",
		"how do retries and timeouts work?",
		"which plan includes SSO and audit logs",
		"what is the retry policy? ",
		"why?!",
	} {
		if needsPlanning(q, false) {
			t.Errorf("%q is one question and should skip the planner call", q)
		}
	}
}
