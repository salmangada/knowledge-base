package repository

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
)

func TestNameCandidates(t *testing.T) {
	for query, want := range map[string][]string{
		"Where does tracking-api store its data?": {"tracking-api", "store-its", "its-data", "store-its-data"},
		"Compare Site B-12 and max_pool_size":     {"b-12", "max_pool_size", "compare-site"},
		// Spelled with spaces, or just words: every run of up to 4 words, not across fillers.
		"site manager of ora 9?":         {"site-manager", "ora-9"},
		"cargo archiver ng port":         {"cargo-archiver", "archiver-ng", "ng-port", "cargo-archiver-ng", "archiver-ng-port", "cargo-archiver-ng-port"},
		"What changed on 2026-12-31?":    nil, // no letters: a date or a number
		"at 19:50, 3.4 or 10 20":         nil,
		"What is it?":                    nil,
		"Does A-1 differ from A-1?":      nil, // Postgres drops the "a": it would match every -1
		"tell me about shipment.events.": {"shipment.events"},
	} {
		if got := nameCandidates(query); !slices.Equal(got, want) {
			t.Errorf("%q: names %q, want %q", query, got, want)
		}
	}
	if got := nameCandidates(strings.Repeat("alpha beta gamma delta ", 50)); len(got) > maxNameCandidates {
		t.Errorf("%d candidates, want at most %d", len(got), maxNameCandidates)
	}
}

func TestLongestNames(t *testing.T) {
	got := longestNames([]string{"cargo-archiver", "cargo-archiver-ng", "archiver-ng", "ora-9", "ora-91"})
	if want := []string{"cargo-archiver-ng", "ora-9", "ora-91"}; !slices.Equal(got, want) {
		t.Fatalf("names = %q, want %q (parts of a longer match dropped)", got, want)
	}
}

func TestNameSearch(t *testing.T) {
	db := newMigratedTestDB(t)
	chunks := NewChunkRepository(db)
	ctx := context.Background()
	d := newTestDoc("u1", "kb1", models.DocStatusReady)
	hidden := newTestDoc("u1", "kb1", models.DocStatusProcessing)
	createDocs(t, NewDocumentRepository(db), d, hidden)

	ids := map[string]string{} // id → label
	var batch []*models.Chunk
	add := func(doc *models.Document, label, text, metadata string) {
		id := uuid.NewString()
		ids[id] = label
		batch = append(batch, &models.Chunk{ID: id, DocumentID: doc.ID, KnowledgeBaseID: "kb1", ChunkIndex: len(batch), Content: text, Metadata: metadata})
	}
	add(d, "api data", "tracking-api stores its data in Redis.", "{}")
	add(d, "api intro", "tracking-api belongs to Team A.", "{}")
	add(d, "api config", "| max | 20 |", `{"section_path":"Guide > tracking-api (SVC-101) > Configuration"}`)
	add(d, "lite data", "tracking-api-lite stores its data in Oracle.", "{}")
	add(d, "ORA-9", "Site ORA-9 is managed by Sam.", "{}")
	add(d, "ORA-91", "Site ORA-91 is managed by Kim.", "{}")
	add(hidden, "hidden", "tracking-api stores its data nowhere.", "{}")
	for range maxNameChunks + 1 {
		add(d, "common", "Pages reach the on-call engineer.", "{}")
	}
	if err := chunks.BatchCreate(ctx, batch); err != nil {
		t.Fatal(err)
	}

	for query, want := range map[string][]string{
		"Where does tracking-api store its data?":  {"api data", "api intro", "api config"}, // best keyword match first, no sibling
		"tracking api lite data":                   {"lite data"},                           // not tracking-api, a part of it
		"site manager of ora 9?":                   {"ORA-9"},
		"SVC-101 settings":                         {"api config"}, // named in its section only
		"who is the on-call engineer?":             nil,            // in too many chunks to be a name
		"where does billing-api-v7 store its data": nil,
	} {
		rows, err := chunks.NameSearch(ctx, query, []string{"kb1"}, nil, 10)
		if err != nil {
			t.Fatalf("%q: %v", query, err)
		}
		var got []string
		for _, r := range rows {
			got = append(got, ids[r.ID])
		}
		if query == "Where does tracking-api store its data?" { // the last two tie
			slices.Sort(got[1:])
			slices.Sort(want[1:])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q found %q, want %q", query, got, want)
		}
	}

	if rows, err := chunks.NameSearch(ctx, "tracking-api data", []string{"kb1"}, []string{"other-doc"}, 10); err != nil || len(rows) != 0 {
		t.Errorf("outside the selected documents: %d rows, err %v", len(rows), err)
	}
	if rows, err := chunks.NameSearch(ctx, "tracking-api data", []string{"kb2"}, nil, 10); err != nil || len(rows) != 0 {
		t.Errorf("another knowledge base: %d rows, err %v", len(rows), err)
	}
}
