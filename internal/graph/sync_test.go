package graph

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/salman/knowledge-base/internal/graphdb"
)

// memoryIndex is an Index that only remembers what it was given.
type memoryIndex struct {
	docs   map[string]IndexDocument
	down   bool
	refuse string           // document id that always fails
	during func(doc string) // called while a document is written
}

var errDown = errors.New("connection refused")

func (m *memoryIndex) Prepare(context.Context) error {
	if m.down {
		return errDown
	}
	return nil
}
func (m *memoryIndex) Clear(context.Context) error {
	m.docs = map[string]IndexDocument{}
	return nil
}
func (m *memoryIndex) ReplaceDocument(_ context.Context, d IndexDocument) error {
	if m.down || d.ID == m.refuse {
		return errDown
	}
	if m.during != nil {
		m.during(d.ID)
	}
	m.docs[d.ID] = d
	return nil
}
func (m *memoryIndex) RemoveDocument(_ context.Context, id string) error {
	if m.down {
		return errDown
	}
	delete(m.docs, id)
	return nil
}

func TestSync_CatchesUpAfterTheGraphDatabaseWasDown(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	a := w.add(sec, "Asha Rao", "asha@example.com", "Acme: 2020 to 2022")
	index := &memoryIndex{docs: map[string]IndexDocument{}, down: true}
	y := NewSyncer(w.store, index)
	if err := y.Sync(w.ctx); err == nil || y.Connected() {
		t.Fatal("down must be reported")
	}
	waiting := func() int {
		n, err := w.store.Waiting(w.ctx, []string{sec.ID})
		w.must(err)
		return n
	}
	if waiting() != 1 {
		t.Fatal("the file must keep waiting")
	}

	index.down = false
	b := w.add(sec, "Ben Cole", "ben@example.com", "Acme")
	index.refuse = b // one bad file must not hold up the others
	w.must(y.Sync(w.ctx))
	if !y.Connected() || waiting() != 1 || len(index.docs[a].Entities) != 2 || len(index.docs[a].Facts) != 1 {
		t.Fatalf("docs %+v", index.docs)
	}
	if f := index.docs[a].Facts[0]; f.From != "2020-01-01" || f.To == "" || f.Type != "WORKED_AT" {
		t.Fatalf("fact %+v", f)
	}
	index.refuse = ""
	w.must(y.Sync(w.ctx))
	if waiting() != 0 || len(index.docs) != 2 {
		t.Fatalf("waiting %d, docs %d", waiting(), len(index.docs))
	}

	// A connection marked as wrong is taken out.
	page := w.page(w.entity("person", "asha", sec).ID, sec)
	w.must(w.store.Correct(w.ctx, page.Groups[0].Items[0].Sources[0].FactID, []string{sec.ID}, ActionHide))
	w.must(y.Sync(w.ctx))
	if len(index.docs[a].Facts) != 0 {
		t.Fatal("hidden connection is still there")
	}

	w.must(w.store.RemoveDocument(w.ctx, a))
	w.must(y.Sync(w.ctx))
	if _, ok := index.docs[a]; ok || w.count("graph_documents") != 1 {
		t.Fatal("the deleted file is still there")
	}

	index.docs = map[string]IndexDocument{"stale": {}}
	copied, failed, err := y.Rebuild(w.ctx)
	w.must(err)
	if copied != 1 || failed != 0 || len(index.docs) != 1 {
		t.Fatalf("rebuild: %d copied, %d failed, %d docs", copied, failed, len(index.docs))
	}
}

func TestSync_AChangeWhileCopyingIsCopiedNext(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	doc := w.add(sec, "Asha Rao", "", "Acme")
	index := &memoryIndex{docs: map[string]IndexDocument{}}
	index.during = func(string) {
		index.during = nil
		w.save(sec, doc, about("Asha Rao", "", "Globex", "#Go"), nil)
	}
	y := NewSyncer(w.store, index)
	w.must(y.Sync(w.ctx))
	if n, _ := w.store.Waiting(w.ctx, []string{sec.ID}); n != 1 {
		t.Fatal("the change was marked as copied")
	}
	w.must(y.Sync(w.ctx))
	if len(index.docs[doc].Entities) != 3 {
		t.Fatalf("got %+v", index.docs[doc])
	}
}

// graphDatabase opens TEST_NEO4J_URI, emptied.
func graphDatabase(t *testing.T) *Neo4jIndex {
	uri := os.Getenv("TEST_NEO4J_URI")
	if uri == "" {
		t.Skip("TEST_NEO4J_URI not set")
	}
	db, err := graphdb.New(uri, "neo4j", os.Getenv("TEST_NEO4J_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { db.Close(ctx) })
	n := NewNeo4jIndex(db)
	if err := n.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	return n
}

// ask returns the values of a one-column query as sorted text.
func (w *world) ask(n *Neo4jIndex, cypher string) []string {
	w.t.Helper()
	rows, err := n.db.Query(w.ctx, cypher, nil)
	w.must(err)
	out := []string{}
	for _, row := range rows {
		for _, v := range row {
			out = append(out, v.(string))
		}
	}
	slices.Sort(out)
	return out
}

func TestNeo4j_HoldsWhatPostgresHolds(t *testing.T) {
	n := graphDatabase(t)
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	y := NewSyncer(w.store, n)
	check := func(what, cypher string, want ...string) {
		t.Helper()
		if got := w.ask(n, cypher); !slices.Equal(got, want) {
			t.Fatalf("%s: got %q, want %q", what, got, want)
		}
	}
	const facts = `MATCH (a:Entity)-[r]->(b:Entity) RETURN a.name + ' ' + type(r) + ' ' + b.name + coalesce(' ' + toString(r.from), '') + coalesce(' ' + toString(r.to), '')`
	const entities = `MATCH (e:Entity) RETURN e.name`

	a := w.add(sec, "Rahul Sharma", "r1@example.com", "Acme: 2020-01 to 2023-06", "#Kafka")
	b := w.add(sec, "Rahul Sharma", "r2@example.com", "ACME: 2022-03 to present")
	w.must(y.Sync(w.ctx))
	allFacts := []string{"Rahul Sharma HAS_SKILL Kafka", "Rahul Sharma WORKED_AT Acme 2020-01-01 2023-06-30", "Rahul Sharma WORKED_AT Acme 2022-03-01"}
	check("facts", facts, allFacts...)
	check("entities", entities, "Acme", "Kafka", "Rahul Sharma", "Rahul Sharma")

	// Writing again doubles nothing.
	_, err := w.store.db.Exec(`UPDATE graph_documents SET in_graph = FALSE`)
	w.must(err)
	w.must(y.Sync(w.ctx))
	check("facts written twice", facts, allFacts...)
	check("mentions", `MATCH (:Document)-[m:MENTIONS]->(e) RETURN e.name`, "Acme", "Acme", "Kafka", "Rahul Sharma", "Rahul Sharma")

	// A merge and its undo move the connections.
	r := w.reviews(sec)[0]
	w.must(w.store.Answer(w.ctx, r.ID, []string{sec.ID}, AnswerSame))
	w.must(y.Sync(w.ctx))
	check("joined", entities, "Acme", "Kafka", "Rahul Sharma")
	check("joined facts", facts, allFacts...)
	w.must(w.store.Undo(w.ctx, r.ID, []string{sec.ID}))
	w.must(y.Sync(w.ctx))
	check("apart", entities, "Acme", "Kafka", "Rahul Sharma", "Rahul Sharma")

	// Deleting a file keeps what the other one mentions.
	w.must(w.store.RemoveDocument(w.ctx, a))
	w.must(y.Sync(w.ctx))
	check("after delete", entities, "Acme", "Rahul Sharma")
	w.must(w.store.RemoveDocument(w.ctx, b))
	w.must(y.Sync(w.ctx))
	check("empty", `MATCH (x) WHERE x:Entity OR x:Document RETURN labels(x)[0]`)
}

func TestNeo4j_ATypeCannotCarryCypher(t *testing.T) {
	n := graphDatabase(t)
	w := &world{t: t, ctx: context.Background()}
	evil := "X]->() DETACH DELETE a //`"
	w.must(n.ReplaceDocument(w.ctx, IndexDocument{ID: "d", SectionID: "s", Entities: []IndexEntity{{ID: "1", Name: "a"}, {ID: "2", Name: "b"}},
		Facts: []IndexFact{{ID: "f", Subject: "1", Object: "2", Type: evil, Confidence: 0.9}}}))
	if got := w.ask(n, `MATCH (:Entity)-[r]->(:Entity) RETURN type(r)`); !slices.Equal(got, []string{evil}) {
		t.Fatalf("got %q", got)
	}
	w.must(n.Clear(w.ctx))
}

func TestNeo4j_UnreachableIsAnError(t *testing.T) {
	db, err := graphdb.New("bolt://127.0.0.1:1", "neo4j", "x")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	if err := NewNeo4jIndex(db).Prepare(context.Background()); err == nil {
		t.Fatal("want an error")
	}
}

// A delete that stopped after hiding the document is finished at startup.
func TestSweep_RemovesWhatDeletedFilesLeft(t *testing.T) {
	w := newWorld(t)
	sec := w.section("u1", "Resumes", testSchema(), true)
	gone := w.add(sec, "Asha Rao", "", "Acme")
	w.add(sec, "Ben Cole", "", "Acme")
	if _, err := w.store.db.Exec(`UPDATE documents SET deleted_at = now() WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	b := NewBuilder(w.store, nil, 0)
	for _, want := range []int{1, 0} {
		if n, err := b.Sweep(w.ctx); err != nil || n != want {
			t.Fatalf("removed %d, %v; want %d", n, err, want)
		}
	}
	w.want("people", w.list("person", sec), "Ben Cole (1)")
	w.want("companies", w.list("company", sec), "Acme (1)")

	// Deleted before it was saved: what was read so far goes too.
	unsaved := w.document(sec, "unsaved")
	w.must(windows{db: w.store.db, documentID: unsaved}.SaveWindow(w.ctx, 0, "h", about("Cara Diaz", "")))
	_, err := w.store.db.Exec(`UPDATE documents SET deleted_at = now() WHERE id = $1`, unsaved)
	w.must(err)
	_, err = b.Sweep(w.ctx)
	w.must(err)
	if n := w.count("graph_windows"); n != 0 {
		t.Fatalf("%d parts of a deleted file are left", n)
	}
}

// Two writers, as when graph-rebuild runs beside the server.
func TestNeo4j_TwoWritersDoubleNothing(t *testing.T) {
	n := graphDatabase(t)
	w := &world{t: t, ctx: context.Background()}
	d := IndexDocument{ID: "d", SectionID: "s", Entities: []IndexEntity{{ID: "1", Name: "a"}, {ID: "2", Name: "b"}},
		Facts: []IndexFact{{ID: "f", Subject: "1", Object: "2", Type: "KNOWS", Confidence: 0.9}}}
	w.must(n.ReplaceDocument(w.ctx, d))
	for range 20 {
		var both sync.WaitGroup
		for range 2 {
			both.Go(func() {
				if err := n.ReplaceDocument(w.ctx, d); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
	}
	if got := w.ask(n, `MATCH (:Entity)-[r]->(:Entity) RETURN r.fact_id`); len(got) != 1 {
		t.Fatalf("%d connections", len(got))
	}
	w.must(n.Clear(w.ctx))
}
