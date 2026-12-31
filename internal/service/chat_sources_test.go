package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// keywordHits is a corpus whose keyword and fuzzy searches return its chunks.
type keywordHits struct{ corpus }

func (k *keywordHits) rows() []repository.FullTextResult {
	var out []repository.FullTextResult
	for _, c := range k.chunks {
		out = append(out, repository.FullTextResult{Chunk: *c, Rank: 1})
	}
	return out
}

func (k *keywordHits) FullTextSearch(context.Context, string, []string, []string, int) ([]repository.FullTextResult, error) {
	return k.rows(), nil
}

func (k *keywordHits) FuzzySearch(context.Context, string, []string, []string, int) ([]string, []repository.FullTextResult, error) {
	return []string{"retnetion"}, k.rows(), nil
}

func TestKeywordAndFuzzyHitsKeepTheirMetadata(t *testing.T) {
	const meta = `{"page":12,"section":"Retention"}`
	repo := &keywordHits{corpus{windowRepo: windowRepo{chunks: []*models.Chunk{{ID: "a-0", DocumentID: "a", Content: "x", Metadata: meta}}}}}
	s := &SearchService{chunkRepo: repo}

	keyword, err := s.keywordSearch(context.Background(), "q", nil, nil, 5)
	if err != nil {
		t.Fatal(err)
	}
	for name, hits := range map[string][]*vectorstore.SearchResult{
		"keyword": keyword,
		"fuzzy":   s.fuzzySearch(context.Background(), "q", nil, nil, 5),
	} {
		if len(hits) != 1 || hits[0].Metadata != meta {
			t.Errorf("%s hit lost its metadata: %+v", name, hits)
		}
	}
}

func TestSourcesNameTheirSectionAndPage(t *testing.T) {
	docs := &planDocs{docs: []*models.Document{{ID: "kafka", Title: "Kafka.pdf"}}}
	svc := &ChatService{docRepo: docs, config: &config.Config{}}
	svc.config.Prompts.ContextTemplate = "{{.Context}}"
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{
		{ChunkID: "1", DocumentID: "kafka", Content: "one", Score: 0.03, Metadata: `{"page":12,"section":"Retention","start":0,"end":3}`},
		{ChunkID: "2", DocumentID: "kafka", Content: "two", Score: 0.02, Metadata: `{"page":13}`},
		{ChunkID: "3", DocumentID: "kafka", Content: "three", Score: 0.01, Metadata: `not json`},
		{ChunkID: "4", DocumentID: "kafka", Content: "whole", Score: 0.01, MatchType: "document", Metadata: `{"page":2,"section":"Intro"}`},
		{Content: "Kafka is a log", Score: 0.01, MatchType: "graph"},
	}}

	svc.buildReferences(context.Background(), pCtx)
	svc.formatContext(pCtx)

	r := pCtx.references
	if r[0].Page != 12 || r[0].Section != "Retention" || r[1].Page != 13 || r[1].Section != "" || r[2].Page != 0 {
		t.Errorf("references = %+v", r)
	}
	if r[3].Page != 0 || r[3].Section != "" {
		t.Errorf("a whole document was labelled with one of its places: %+v", r[3])
	}
	var headers []string
	for _, line := range strings.Split(pCtx.finalContext, "\n") {
		if strings.HasPrefix(line, "---") {
			headers = append(headers, line)
		}
	}
	want := []string{
		"--- Source [1] · Kafka.pdf · Retention · p. 12 ---",
		"--- Source [2] · Kafka.pdf · p. 13 ---",
		"--- Source [3] · Kafka.pdf ---",
		"--- Source [4] · Kafka.pdf ---",
		"--- Source [5] ---",
	}
	if strings.Join(headers, "\n") != strings.Join(want, "\n") {
		t.Errorf("source headers:\n%s\nwant:\n%s", strings.Join(headers, "\n"), strings.Join(want, "\n"))
	}
}

func TestHistorySourcesKeepTheirPlace(t *testing.T) {
	f := newOutcomeFixture(t, http.StatusOK)
	f.repo.chunks[0].Metadata = `{"page":4,"section":"Retention"}`
	f.index.hits = nil
	pCtx := &chatPipelineContext{
		request:     &ChatRequest{KnowledgeBaseIDs: []string{"kb1"}},
		rawMessages: []*models.Message{{Role: models.RoleAssistant, References: `[{"chunk_id":"kafka-0"}]`}},
	}
	f.svc.addHistoryReferences(context.Background(), pCtx)
	if len(pCtx.searchResults) != 1 || pCtx.searchResults[0].Metadata != f.repo.chunks[0].Metadata {
		t.Fatalf("history sources = %+v", pCtx.searchResults)
	}
}

func TestSectionLabelsAreCleanOfMarkup(t *testing.T) {
	for raw, want := range map[string]string{
		"**_5.3 Cycle counting_**":       "5.3 Cycle counting",
		"`retention.ms` and **limits**":  "retention.ms and limits",
		"[Quotas](https://x.test/quota)": "Quotas",
		"snake_case_name":                "snake_case_name",
		"2 * 3 * 4":                      "2 * 3 * 4",
		"**":                             "**",
	} {
		meta, _ := json.Marshal(map[string]string{"section": raw})
		if got, _ := sourcePlace(&vectorstore.SearchResult{Metadata: string(meta)}); got != want {
			t.Errorf("section %q is shown as %q, want %q", raw, got, want)
		}
	}
}

func TestReferenceShowsTheMatchingChunkOfAPassage(t *testing.T) {
	a := docChunks("a", 5)
	svc := &ChatService{chunkRepo: &windowRepo{chunks: a}}
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{hitFor(a[2])}}
	svc.buildPassages(context.Background(), pCtx)
	svc.buildReferences(context.Background(), pCtx)

	if got := pCtx.rerankResults[0].Content; !strings.HasPrefix(got, "a-w0") {
		t.Fatalf("passage = %q, want it to start before the hit", got)
	}
	if r := pCtx.references[0]; r.Content != "a-w2" || r.ChunkIndex != 2 {
		t.Fatalf("reference = %+v, want the text of the chunk it opens", r)
	}
}

func TestSectionPathIsUsedWhenThereIsOne(t *testing.T) {
	const withPath = `{"section":"Limits","section_path":"Enterprise plan > Limits","page":3}`
	if got, page := sourcePlace(&vectorstore.SearchResult{Metadata: withPath}); got != "Enterprise plan > Limits" || page != 3 {
		t.Errorf("label = %q p. %d", got, page)
	}
	if got := buildEmbeddingText("Pricing", "100 requests", withPath); !strings.Contains(got, "Section: Enterprise plan > Limits\n") {
		t.Errorf("embedding text = %q", got)
	}
	// Documents processed before paths existed have only the heading.
	if got := buildEmbeddingText("Pricing", "100 requests", `{"section":"Limits"}`); !strings.Contains(got, "Section: Limits\n") {
		t.Errorf("embedding text = %q", got)
	}
}
