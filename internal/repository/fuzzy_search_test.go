package repository

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
)

func TestFuzzyTerms(t *testing.T) {
	got := fuzzyTerms("What is the Bigtabel used for, for the Bigtabel API?")
	if want := []string{"bigtabel", "used"}; !slices.Equal(got, want) {
		t.Fatalf("fuzzyTerms = %v, want %v (no fillers, no short words, each once)", got, want)
	}
	if got := fuzzyTerms("a b c of to"); len(got) != 0 {
		t.Fatalf("fillers only = %v", got)
	}
}

func TestFuzzySearch_MatchesOnlyWordsNoChunkContains(t *testing.T) {
	db := newMigratedTestDB(t)
	docs := NewDocumentRepository(db)
	chunks := NewChunkRepository(db)
	ctx := context.Background()

	d := newTestDoc("u1", "kb1", models.DocStatusReady)
	createDocs(t, docs, d)
	texts := map[string]string{
		"bigtable": "Bigtable is a wide-column store used for time series and analytics.",
		"kestrel":  "The Kestrel platform plans routes for every carrier.",
		"cooling":  "The cooling plant keeps Chamber B at two to eight degrees.",
	}
	ids := map[string]string{}
	var batch []*models.Chunk
	for label, text := range texts {
		id := uuid.NewString()
		ids[label] = id
		batch = append(batch, &models.Chunk{ID: id, DocumentID: d.ID, KnowledgeBaseID: "kb1", Content: text, Metadata: "{}"})
	}
	if err := chunks.BatchCreate(ctx, batch); err != nil {
		t.Fatal(err)
	}

	// A typo and a partial word: neither is in any chunk.
	terms, got, err := chunks.FuzzySearch(ctx, "what is bigtabel used for in kestr", []string{"kb1"}, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(terms, []string{"bigtabel", "kestr"}) {
		t.Fatalf("unknown words = %v, want [bigtabel kestr] (\"used\" is in a chunk)", terms)
	}
	var found []string
	for _, r := range got {
		found = append(found, r.ID)
		if r.Rank <= 0 || r.Rank > 1 {
			t.Errorf("rank %v out of 0..1", r.Rank)
		}
	}
	if len(found) != 2 || !slices.Contains(found, ids["bigtable"]) || !slices.Contains(found, ids["kestrel"]) {
		t.Fatalf("found %v, want the Bigtable and Kestrel chunks only", found)
	}

	// Every word known: nothing to do.
	if terms, got, err := chunks.FuzzySearch(ctx, "cooling plant temperature", []string{"kb1"}, nil, 10); err != nil || len(got) != 0 || !slices.Equal(terms, []string{"temperature"}) {
		t.Fatalf("known words: terms %v, %d results, %v", terms, len(got), err)
	}
	if terms, got, _ := chunks.FuzzySearch(ctx, "bigtable kestrel", []string{"kb1"}, nil, 10); len(terms) != 0 || len(got) != 0 {
		t.Fatalf("all words known: terms %v, %d results", terms, len(got))
	}
	// Another knowledge base is never searched.
	if _, got, _ := chunks.FuzzySearch(ctx, "bigtabel", []string{"kb2"}, nil, 10); len(got) != 0 {
		t.Fatalf("searched another knowledge base: %d results", len(got))
	}

	// The trigram index is what the search uses.
	var plan []string
	if err := db.SelectContext(ctx, &plan, `EXPLAIN SELECT id FROM chunks c WHERE c.content %> 'bigtabel' OR c.content %> 'kestr'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	plan = nil
	if err := db.SelectContext(ctx, &plan, `EXPLAIN SELECT id FROM chunks c WHERE c.content %> 'bigtabel' OR c.content %> 'kestr'`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(plan, "\n"), "idx_chunks_content_trgm") {
		t.Fatalf("trigram index not usable:\n%s", strings.Join(plan, "\n"))
	}
}

func TestAddLLMCalls_AndResetOnRestart(t *testing.T) {
	db := newMigratedTestDB(t)
	docs := NewDocumentRepository(db)
	ctx := context.Background()

	d := newTestDoc("u1", "kb1", models.DocStatusReady)
	createDocs(t, docs, d)
	for _, n := range []int64{3, 4} {
		if err := docs.AddLLMCalls(ctx, d.ID, n); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := docs.GetByID(ctx, d.ID)
	if got.LLMCalls != 7 {
		t.Fatalf("llm_calls = %d, want 7", got.LLMCalls)
	}
	// Processing again from the start (reprocess) starts a new count.
	if ok, err := docs.SetStatusIf(ctx, d.ID, []models.DocumentStatus{models.DocStatusReady}, models.DocStatusPending); err != nil || !ok {
		t.Fatalf("SetStatusIf = %v, %v", ok, err)
	}
	got, _ = docs.GetByID(ctx, d.ID)
	if got.LLMCalls != 0 {
		t.Fatalf("llm_calls after restart = %d, want 0", got.LLMCalls)
	}
}

func TestUserSettings_RoundTripsSummarySwitch(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewUserSettingsRepository(db)
	ctx := context.Background()

	s := models.NewUserSettings("u1")
	if err := repo.Upsert(ctx, s); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.GetByUserID(ctx, "u1"); !got.SummariesOn() || got.SummarizeDocuments != nil {
		t.Fatal("unset switch must read as on")
	}
	off := false
	s.SummarizeDocuments = &off
	if err := repo.Upsert(ctx, s); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.GetByUserID(ctx, "u1"); got.SummariesOn() {
		t.Fatal("switch off was not kept")
	}
}
