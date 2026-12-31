package repository

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/salman/knowledge-base/internal/models"
)

const keywordIndexMigration = "000019_weighted_keyword_index"

// indexedDoc saves a ready document with one chunk per metadata, all with
// text that shares no word with the tests' queries.
func indexedDoc(t *testing.T, db *sqlx.DB, title string, metadata ...string) []*models.Chunk {
	t.Helper()
	d := newTestDoc("u1", "kb1", models.DocStatusReady)
	d.Title = title
	createDocs(t, NewDocumentRepository(db), d)
	var chunks []*models.Chunk
	for i, m := range metadata {
		chunks = append(chunks, &models.Chunk{ID: uuid.NewString(), DocumentID: d.ID, KnowledgeBaseID: "kb1", ChunkIndex: i,
			Content: "Messages stay seven days.", Metadata: m})
	}
	if err := NewChunkRepository(db).BatchCreate(context.Background(), chunks); err != nil {
		t.Fatal(err)
	}
	return chunks
}

// keywordIDs returns the chunks a keyword search finds, best first.
func keywordIDs(t *testing.T, db *sqlx.DB, query string) []string {
	t.Helper()
	rows, err := NewChunkRepository(db).FullTextSearch(context.Background(), query, []string{"kb1"}, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func TestKeywordIndex_FindsTitleSectionAndQuestions(t *testing.T) {
	db := newMigratedTestDB(t)
	ch := indexedDoc(t, db, "kafka_operations-guide.v2",
		`{"section":"Retention limits"}`,
		`{"questions":["Which broker expires data?","How is cleanup scheduled?"]}`,
		`{"section":"Limits","section_path":"Enterprise plan > Limits"}`)

	for query, want := range map[string][]string{
		"retention":  {ch[0].ID},
		"brokers":    {ch[1].ID},
		"cleanup":    {ch[1].ID},
		"enterprise": {ch[2].ID},
		"guide":      {ch[0].ID, ch[1].ID, ch[2].ID},
	} {
		if got := keywordIDs(t, db, query); !slices.Equal(got, want) {
			t.Errorf("%q found %v, want %v", query, got, want)
		}
	}
}

func TestKeywordIndex_FollowsMetadataSavedLater(t *testing.T) {
	db := newMigratedTestDB(t)
	ch := indexedDoc(t, db, "Guide", `{"section":"Retention"}`)
	ch[0].Metadata = `{"section":"Retention","questions":["What does the broker expire?"]}`
	if err := NewChunkRepository(db).UpdateMetadata(context.Background(), ch); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"broker", "retention", "messages"} {
		if got := keywordIDs(t, db, q); len(got) != 1 {
			t.Errorf("%q found %d chunks after the questions were saved, want 1", q, len(got))
		}
	}
}

func TestKeywordIndex_ToleratesOddMetadata(t *testing.T) {
	db := newMigratedTestDB(t)
	indexedDoc(t, db, "", `{"questions":"not a list"}`, `{"questions":[1,{"a":"b"}],"section":7}`, `[]`, `"text"`, `null`)
	if got := keywordIDs(t, db, "messages"); len(got) != 5 {
		t.Errorf("found %d of 5 chunks by their text", len(got))
	}
}

func TestKeywordIndex_KnowsWordsOfTitlesButStillSpotsTypos(t *testing.T) {
	db := newMigratedTestDB(t)
	indexedDoc(t, db, "Kestrel guide", `{"section":"Retention"}`)
	terms, _, err := NewChunkRepository(db).FuzzySearch(context.Background(), "kestrel retention retnetion mesages", []string{"kb1"}, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(terms, []string{"retnetion", "mesages"}) {
		t.Errorf("unknown words = %v, want only the two typos", terms)
	}
}

func TestKeywordIndex_MigrationIndexesExistingChunks(t *testing.T) {
	db := newMigratedTestDB(t)
	ch := indexedDoc(t, db, "Kafka guide", `{"section":"Retention"}`)

	run := func(name string) {
		t.Helper()
		sql, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(sql)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	run(keywordIndexMigration + ".down.sql")
	if got := keywordIDs(t, db, "retention"); len(got) != 0 {
		t.Fatalf("section still indexed after the down migration: %v", got)
	}
	if got := keywordIDs(t, db, "messages"); len(got) != 1 {
		t.Fatal("the text is not indexed after the down migration")
	}
	run(keywordIndexMigration + ".up.sql")
	for _, q := range []string{"retention", "kafka", "messages"} {
		if got := keywordIDs(t, db, q); !slices.Equal(got, []string{ch[0].ID}) {
			t.Errorf("%q found %v after the migration", q, got)
		}
	}
}
