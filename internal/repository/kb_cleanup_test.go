package repository

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
)

func TestListAllByKnowledgeBase_AndInDeletedKnowledgeBases(t *testing.T) {
	db := newMigratedTestDB(t)
	docs := NewDocumentRepository(db)
	kbs := NewKnowledgeBaseRepository(db)
	chunks := NewChunkRepository(db)
	ctx := context.Background()

	live, gone := newTestKB(t, db), newTestKB(t, db)
	inLive := newTestDoc("u1", live, models.DocStatusReady)
	queued := newTestDoc("u1", gone, models.DocStatusPending)
	ready := newTestDoc("u1", gone, models.DocStatusReady)
	halfDone := newTestDoc("u1", gone, models.DocStatusReady) // deleted, chunks left
	clean := newTestDoc("u1", gone, models.DocStatusReady)    // deleted, nothing left
	createDocs(t, docs, inLive, queued, ready, halfDone, clean)
	for _, d := range []*models.Document{inLive, halfDone} {
		if err := chunks.BatchCreate(ctx, []*models.Chunk{{ID: uuid.NewString(), DocumentID: d.ID,
			KnowledgeBaseID: d.KnowledgeBaseID, Content: "x", Metadata: "{}"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []*models.Document{halfDone, clean} {
		if err := docs.Delete(ctx, d.ID); err != nil {
			t.Fatal(err)
		}
	}

	all, err := docs.ListAllByKnowledgeBase(ctx, gone)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(all); !slices.Equal(got, []string{queued.ID, ready.ID}) {
		t.Fatalf("ListAllByKnowledgeBase = %v, want the two not deleted, any status", got)
	}

	if left, _ := docs.ListInDeletedKnowledgeBases(ctx, 100); len(left) != 0 {
		t.Fatalf("no knowledge base deleted yet, got %d leftovers", len(left))
	}
	if err := kbs.Delete(ctx, gone); err != nil {
		t.Fatal(err)
	}
	left, err := docs.ListInDeletedKnowledgeBases(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(left); !slices.Equal(got, []string{queued.ID, ready.ID, halfDone.ID}) {
		t.Fatalf("leftovers = %v, want queued, ready and the deleted one with chunks", got)
	}
	if one, _ := docs.ListInDeletedKnowledgeBases(ctx, 1); len(one) != 1 {
		t.Fatalf("limit 1 gave %d", len(one))
	}
}

func TestEvalJobDelete_OnlyFinishedJobsOfTheUser(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewEvalJobRepository(db)
	ctx := context.Background()

	mk := func(user, status string) string {
		j := &models.EvalJob{ID: uuid.NewString(), UserID: user, Dataset: "{}", Status: status}
		if err := repo.Create(ctx, j); err != nil {
			t.Fatal(err)
		}
		if status != "pending" {
			j.Status = status
			if err := repo.Update(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
		return j.ID
	}
	done, failed, running, others := mk("u1", "completed"), mk("u1", "failed"), mk("u1", "processing"), mk("u2", "completed")

	for _, tc := range []struct {
		id, user string
		want     bool
	}{
		{done, "u1", true}, {failed, "u1", true}, {running, "u1", false}, {others, "u1", false}, {uuid.NewString(), "u1", false},
	} {
		got, err := repo.Delete(ctx, tc.id, tc.user)
		if err != nil || got != tc.want {
			t.Errorf("Delete(%s) = %v, %v; want %v", tc.id, got, err, tc.want)
		}
	}
	left, _ := repo.ListByUserID(ctx, "u1")
	if len(left) != 1 || left[0].ID != running {
		t.Fatalf("u1 has %d jobs left, want only the running one", len(left))
	}
	if j, err := repo.GetByID(ctx, others); err != nil || j == nil {
		t.Fatal("another user's job was deleted")
	}
}

func ids(docs []*models.Document) []string {
	out := make([]string, len(docs))
	for i, d := range docs {
		out[i] = d.ID
	}
	return out
}

func TestEvalJob_SavesRunDetails(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewEvalJobRepository(db)
	ctx := context.Background()

	withDetails := &models.EvalJob{ID: "11111111-1111-1111-1111-111111111111", UserID: "u1", Dataset: "{}", Status: "pending",
		DatasetName: "golden_kestrel_orion.json", QueryCount: 107, KBNames: `[{"id":"kb1","name":"Kestrel"}]`}
	bare := &models.EvalJob{ID: "22222222-2222-2222-2222-222222222222", UserID: "u1", Dataset: "{}", Status: "pending"}
	for _, j := range []*models.EvalJob{withDetails, bare} {
		if err := repo.Create(ctx, j); err != nil {
			t.Fatal(err)
		}
	}

	got, err := repo.GetByID(ctx, withDetails.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DatasetName != "golden_kestrel_orion.json" || got.QueryCount != 107 || got.KBNames != `[{"id": "kb1", "name": "Kestrel"}]` {
		t.Fatalf("details %+v", got)
	}
	list, err := repo.ListByUserID(ctx, "u1")
	if err != nil || len(list) != 2 {
		t.Fatalf("list %d %v", len(list), err)
	}
	for _, j := range list {
		if j.ID == bare.ID && (j.KBNames != "[]" || j.DatasetName != "" || j.QueryCount != 0) {
			t.Fatalf("defaults %+v", j)
		}
	}
}

func TestEvalJobFailInterrupted_ClosesOnlyUnfinishedJobs(t *testing.T) {
	db := newMigratedTestDB(t)
	repo := NewEvalJobRepository(db)
	ctx := context.Background()
	ids := map[string]string{}
	for _, status := range []string{"pending", "processing", "completed", "failed"} {
		j := &models.EvalJob{ID: uuid.NewString(), UserID: "u1", Dataset: "{}", Status: "pending"}
		if err := repo.Create(ctx, j); err != nil {
			t.Fatal(err)
		}
		j.Status = status
		if err := repo.Update(ctx, j); err != nil {
			t.Fatal(err)
		}
		ids[status] = j.ID
	}
	n, err := repo.FailInterrupted(ctx, "restarted")
	if err != nil || n != 2 {
		t.Fatalf("FailInterrupted = %d, %v; want 2", n, err)
	}
	for status, id := range ids {
		j, err := repo.GetByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		want := status
		if status == "pending" || status == "processing" {
			want = "failed"
			if j.Error != "restarted" {
				t.Errorf("%s job error = %q", status, j.Error)
			}
		}
		if j.Status != want {
			t.Errorf("%s job is now %q, want %q", status, j.Status, want)
		}
	}
}
