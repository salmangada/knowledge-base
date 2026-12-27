package repository

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
)

// seedSearchDocs creates one document per status (plus a deleted ready one),
// each with a single chunk whose text contains "kafka", and returns the chunk
// IDs keyed by a label.
func seedSearchDocs(t *testing.T, ctx context.Context, docRepo DocumentRepository, chunkRepo ChunkRepository) map[string]string {
	t.Helper()
	chunkIDs := map[string]string{}
	add := func(label string, status models.DocumentStatus, deleted bool) {
		d := newTestDoc("u1", "kb1", status)
		if err := docRepo.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
		c := &models.Chunk{
			ID: uuid.NewString(), DocumentID: d.ID, KnowledgeBaseID: "kb1",
			Content: "kafka stores messages in a log (" + label + ")", Metadata: "{}",
			CreatedAt: time.Now(),
		}
		if err := chunkRepo.BatchCreate(ctx, []*models.Chunk{c}); err != nil {
			t.Fatal(err)
		}
		if deleted {
			if err := docRepo.Delete(ctx, d.ID); err != nil {
				t.Fatal(err)
			}
		}
		chunkIDs[label] = c.ID
	}
	add("ready", models.DocStatusReady, false)
	add("processing", models.DocStatusProcessing, false)
	add("failed", models.DocStatusFailed, false)
	add("deleted", models.DocStatusReady, true)
	return chunkIDs
}

func TestListSearchableByIDsOnlyReturnsReadyDocuments(t *testing.T) {
	db := newMigratedTestDB(t)
	ctx := context.Background()
	docRepo, chunkRepo := NewDocumentRepository(db), NewChunkRepository(db)
	chunkIDs := seedSearchDocs(t, ctx, docRepo, chunkRepo)

	all := []string{chunkIDs["ready"], chunkIDs["processing"], chunkIDs["failed"], chunkIDs["deleted"], uuid.NewString()}
	got, err := chunkRepo.ListSearchableByIDs(ctx, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != chunkIDs["ready"] {
		t.Fatalf("got %d chunks, want only the ready document's chunk", len(got))
	}
	if got[0].Content == "" {
		t.Error("chunk text not loaded")
	}

	// ListByIDs is unfiltered: chat context expansion still reads any chunk.
	unfiltered, err := chunkRepo.ListByIDs(ctx, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(unfiltered) != 4 {
		t.Errorf("ListByIDs returned %d chunks, want 4", len(unfiltered))
	}
}

func TestFullTextSearchOnlyReturnsReadyDocuments(t *testing.T) {
	db := newMigratedTestDB(t)
	ctx := context.Background()
	docRepo, chunkRepo := NewDocumentRepository(db), NewChunkRepository(db)
	chunkIDs := seedSearchDocs(t, ctx, docRepo, chunkRepo)

	got, err := chunkRepo.FullTextSearch(ctx, "kafka", []string{"kb1"}, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	sort.Strings(ids)
	if len(ids) != 1 || ids[0] != chunkIDs["ready"] {
		t.Fatalf("keyword search returned %v, want only %s (the ready document)", ids, chunkIDs["ready"])
	}
}

func TestFullTextSearchLimitedToDocuments(t *testing.T) {
	db := newMigratedTestDB(t)
	ctx := context.Background()
	docRepo, chunkRepo := NewDocumentRepository(db), NewChunkRepository(db)

	docs := map[string]string{} // label -> document ID
	for _, label := range []string{"a", "b"} {
		d := newTestDoc("u1", "kb1", models.DocStatusReady)
		if err := docRepo.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
		docs[label] = d.ID
		c := &models.Chunk{ID: uuid.NewString(), DocumentID: d.ID, KnowledgeBaseID: "kb1", Content: "kafka partitions " + label, Metadata: "{}", CreatedAt: time.Now()}
		if err := chunkRepo.BatchCreate(ctx, []*models.Chunk{c}); err != nil {
			t.Fatal(err)
		}
	}

	all, err := chunkRepo.FullTextSearch(ctx, "kafka", []string{"kb1"}, []string{}, 10)
	if err != nil || len(all) != 2 {
		t.Fatalf("unscoped search = %d results, %v; want both documents", len(all), err)
	}
	only, err := chunkRepo.FullTextSearch(ctx, "kafka", []string{"kb1"}, []string{docs["b"]}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(only) != 1 || only[0].DocumentID != docs["b"] {
		t.Fatalf("scoped search returned %d results; want only document b", len(only))
	}
}

func TestKeywordCompounds(t *testing.T) {
	cases := map[string]string{
		"what are big table used for": "bigtable | tableused",
		"Kafka":                       "",
		"how does Bigtable scale?":    "bigtablescale",
		"a; DROP TABLE x --":          "droptable | tablex",
		"":                            "",
	}
	for in, want := range cases {
		if got := keywordCompounds(in); got != want {
			t.Errorf("keywordCompounds(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFullTextSearchMatchesAnyWordAndCompounds(t *testing.T) {
	db := newMigratedTestDB(t)
	ctx := context.Background()
	docRepo, chunkRepo := NewDocumentRepository(db), NewChunkRepository(db)
	d := newTestDoc("u1", "kb1", models.DocStatusReady)
	if err := docRepo.Create(ctx, d); err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{
		"bigtable": "Bigtable is used for large analytical workloads.",
		"tables":   "Big tables are split into tablets that are used across servers.",
		"kafka":    "Kafka uses an append-only log.",
		"none":     "Redis keeps everything in memory.",
	}
	ids := map[string]string{}
	for label, text := range texts {
		c := &models.Chunk{ID: uuid.NewString(), DocumentID: d.ID, KnowledgeBaseID: "kb1", Content: text, Metadata: "{}", CreatedAt: time.Now()}
		if err := chunkRepo.BatchCreate(ctx, []*models.Chunk{c}); err != nil {
			t.Fatal(err)
		}
		ids[c.ID] = label
	}

	got, err := chunkRepo.FullTextSearch(ctx, "what are big table used for", []string{"kb1"}, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, r := range got {
		order = append(order, ids[r.ID])
	}
	found := strings.Join(order, ",")
	if !strings.Contains(found, "bigtable") {
		t.Errorf("results %v miss the Bigtable chunk (compound of \"big table\")", order)
	}
	if len(order) == 0 || order[0] != "tables" {
		t.Errorf("results %v: the chunk matching all three words must rank first", order)
	}
	if strings.Contains(found, "none") {
		t.Errorf("results %v include a chunk with none of the words", order)
	}
	if order[len(order)-1] != "kafka" {
		t.Errorf("results %v: the chunk matching one word must rank last", order)
	}

	// A negation keeps the strict AND form instead of matching everything.
	neg, err := chunkRepo.FullTextSearch(ctx, "used -kafka", []string{"kb1"}, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range neg {
		if ids[r.ID] == "kafka" || ids[r.ID] == "none" {
			t.Errorf("negated query returned %s", ids[r.ID])
		}
	}

	// Only stopwords: no lexemes, no results, no error.
	if none, err := chunkRepo.FullTextSearch(ctx, "what is the", []string{"kb1"}, nil, 10); err != nil || len(none) != 0 {
		t.Errorf("stopword-only query = %d results, %v", len(none), err)
	}
}
