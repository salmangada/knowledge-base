package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/models"
)

func TestSummaryRepository(t *testing.T) {
	db := newMigratedTestDB(t)
	docs, sums := NewDocumentRepository(db), NewSummaryRepository(db)
	ctx := context.Background()

	// A ready source with a summary and two sections.
	src := newTestDoc("u1", "kb1", models.DocStatusReady)
	if err := docs.Create(ctx, src); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE documents SET summary = 'Source summary.' WHERE id = $1`, src.ID); err != nil {
		t.Fatal(err)
	}
	for seq, title := range []string{"Intro", "Design"} {
		sec := &models.DocumentSection{DocumentID: src.ID, Seq: seq, Title: title, FirstChunk: seq * 10, LastChunk: seq*10 + 9, Summary: "- " + title}
		if err := sums.SaveSection(ctx, sec); err != nil {
			t.Fatal(err)
		}
	}
	// Saving an existing section keeps the first one (resume never rewrites).
	if err := sums.SaveSection(ctx, &models.DocumentSection{DocumentID: src.ID, Seq: 0, Title: "Other", Summary: "changed"}); err != nil {
		t.Fatal(err)
	}
	secs, err := sums.ListSections(ctx, src.ID)
	if err != nil || len(secs) != 2 || secs[0].Title != "Intro" || secs[0].Summary != "- Intro" || secs[1].Seq != 1 {
		t.Fatalf("sections = %+v, %v", secs, err)
	}

	// A document being processed, leased by this worker.
	dst := newTestDoc("u1", "kb2", models.DocStatusPending)
	if err := docs.Create(ctx, dst); err != nil {
		t.Fatal(err)
	}
	leased, err := docs.ClaimNext(ctx, time.Minute, 0)
	if err != nil || leased.ID != dst.ID {
		t.Fatalf("claim: %+v, %v", leased, err)
	}

	if err := sums.SaveDocumentSummary(ctx, dst.ID, "wrong-token", "x"); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("summary with a stale lease: err = %v, want ErrLeaseLost", err)
	}
	copied, err := sums.CopyFrom(ctx, src.ID, dst.ID, leased.LeaseToken)
	if err != nil || !copied {
		t.Fatalf("CopyFrom = %v, %v", copied, err)
	}
	got, _ := docs.GetByID(ctx, dst.ID)
	if got.Summary != "Source summary." {
		t.Errorf("copied summary = %q", got.Summary)
	}
	if secs, _ := sums.ListSections(ctx, dst.ID); len(secs) != 2 || secs[1].Title != "Design" {
		t.Errorf("copied sections = %+v", secs)
	}
	if _, err := sums.CopyFrom(ctx, src.ID, dst.ID, "wrong-token"); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("copy with a stale lease: err = %v, want ErrLeaseLost", err)
	}

	// A source without a summary copies nothing.
	bare := newTestDoc("u1", "kb3", models.DocStatusReady)
	if err := docs.Create(ctx, bare); err != nil {
		t.Fatal(err)
	}
	if copied, err := sums.CopyFrom(ctx, bare.ID, dst.ID, leased.LeaseToken); err != nil || copied {
		t.Errorf("copy from a document without summary = %v, %v; want false, nil", copied, err)
	}

	if err := sums.SaveDocumentSummary(ctx, dst.ID, leased.LeaseToken, "Own summary."); err != nil {
		t.Fatal(err)
	}
	if err := sums.DeleteByDocumentID(ctx, dst.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = docs.GetByID(ctx, dst.ID)
	if secs, _ := sums.ListSections(ctx, dst.ID); len(secs) != 0 || got.Summary != "" {
		t.Errorf("after delete: %d sections, summary %q", len(secs), got.Summary)
	}
}
