package repository

import (
	"context"
	"sort"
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
