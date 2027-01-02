package router

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/graph"
	"github.com/salman/knowledge-base/internal/handler"
	"github.com/salman/knowledge-base/internal/middleware"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/testdb"
)

type allKeys struct{}

func (allKeys) Readiness(context.Context, string) (service.Readiness, error) {
	return service.Readiness{Embedding: true, Model: true}, nil
}
func (allKeys) WithUserKeys(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }

// graphAPI is the real router on a real database.
type graphAPI struct {
	t     *testing.T
	r     *gin.Engine
	store *graph.Store
	docs  repository.DocumentRepository
}

func newGraphAPI(t *testing.T) *graphAPI {
	db := testdb.New(t)
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Storage.UploadDir = t.TempDir()
	docs := repository.NewDocumentRepository(db)
	kbs := repository.NewKnowledgeBaseRepository(db)
	files := service.NewDocumentService(docs, repository.NewChunkRepository(db), kbs, nil, nil, nil, nil, allKeys{}, cfg)
	store := graph.NewStore(db)
	files.SetGraph(graph.NewBuilder(store, nil, 0))
	r := NewRouter("secret", Options{MaxBodyBytes: 1 << 20, MaxUploadBytes: 2 << 20}, nil, handler.NewDocumentHandler(files), nil, nil,
		handler.NewKnowledgeBaseHandler(kbs, files), nil, nil, nil, nil, nil, handler.NewGraphHandler(store, files, nil, graph.NewSearcher(store, nil, nil), allKeys{}))
	return &graphAPI{t: t, r: r, store: store, docs: docs}
}

// do sends JSON (or a prepared body) as a user and returns status and body.
func (a *graphAPI) do(user, method, path, body string, contentType ...string) (int, string) {
	a.t.Helper()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", append(contentType, "application/json")[0])
	if user != "" {
		token, err := middleware.GenerateToken("secret", user, user+"@example.com", time.Hour)
		if err != nil {
			a.t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	a.r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func (a *graphAPI) ok(user, method, path, body string, out any) {
	a.t.Helper()
	code, text := a.do(user, method, path, body)
	if code >= 300 {
		a.t.Fatalf("%s %s: %d %s", method, path, code, text)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			a.t.Fatal(err)
		}
	}
}

// resume stores a finished file about a person, as ingest would.
func (a *graphAPI) resume(sectionID, user, name string) string {
	a.t.Helper()
	ctx := context.Background()
	doc := &models.Document{ID: uuid.NewString(), KnowledgeBaseID: sectionID, UserID: user, Title: name, FileName: name + ".pdf", FileType: "pdf", Status: models.DocStatusReady}
	if err := a.docs.Create(ctx, doc); err != nil {
		a.t.Fatal(err)
	}
	sec, err := a.store.SectionByID(ctx, sectionID)
	if err != nil {
		a.t.Fatal(err)
	}
	_, err = a.store.SaveDocument(ctx, sec, doc.ID, graph.Extraction{
		Entities: []graph.Entity{{Type: "person", Name: name}, {Type: "company", Name: "Secret Corp"}},
		Facts:    []graph.Fact{{From: 0, To: 1, Type: "WORKED_AT", ChunkID: "c", Quote: "secret words", Confidence: 0.9}},
	}, nil)
	if err != nil {
		a.t.Fatal(err)
	}
	return doc.ID
}

func upload(t *testing.T) (body, contentType string) {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	w, err := m.CreateFormFile("file", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("Ben Cole worked at Acme"))
	_ = m.Close()
	return b.String(), m.FormDataContentType()
}

func TestGraph_EveryRouteIsClosedToOtherUsers(t *testing.T) {
	a := newGraphAPI(t)
	var sec graph.Section
	a.ok("A", "POST", "/graph/sections", `{"name":"Resumes","template":"resume"}`, &sec)
	doc := a.resume(sec.ID, "A", "Secret Person")
	a.resume(sec.ID, "A", "Secret Person")
	var people struct{ Entities []graph.EntitySummary }
	a.ok("A", "GET", "/graph/entities?type=person", "", &people)
	entity := people.Entities[0].ID
	var page graph.EntityPage
	a.ok("A", "GET", "/graph/entities/"+entity, "", &page)
	fact := page.Groups[0].Items[0].Sources[0].FactID
	var reviews struct{ Reviews []graph.Review }
	a.ok("A", "GET", "/graph/reviews", "", &reviews)
	review := reviews.Reviews[0].ID

	schema := `{"schema":{"entity_types":{"x":{"label":"X","kind":"topic","same_name":"merge"}}}}`
	form, formType := upload(t)
	section := "/graph/sections/" + sec.ID
	cases := []struct {
		route, path, body string
		mine              bool // answers 200 with the caller's own, empty, list
	}{
		{"GET /graph/templates", "/graph/templates", "", true},
		{"GET /graph/sections", "/graph/sections", "", true},
		{"POST /graph/sections", "/graph/sections", `{"name":"B's own","template":"company"}`, true},
		{"GET /graph/sections/:id", section, "", false},
		{"PUT /graph/sections/:id", section, `{"name":"x"}`, false},
		{"DELETE /graph/sections/:id", section, "", false},
		{"PUT /graph/sections/:id/schema", section + "/schema", schema, false},
		{"GET /graph/sections/:id/documents", section + "/documents", "", false},
		{"POST /graph/sections/:id/documents", section + "/documents", form, false},
		{"POST /graph/sections/:id/text", section + "/text", `{"title":"t","text":"x"}`, false},
		{"POST /graph/sections/:id/extract-again", section + "/extract-again", "", false},
		{"POST /graph/search", "/graph/search", `{"query":"Secret Corp","sections":["` + sec.ID + `"]}`, false},
		{"GET /graph/entities", "/graph/entities", "", true},
		{"GET /graph/entities", "/graph/entities?section=" + sec.ID, "", false},
		{"POST /graph/entities/merge", "/graph/entities/merge", `{"ids":["` + entity + `","x"]}`, false},
		{"GET /graph/entities/:id", "/graph/entities/" + entity, "", false},
		{"GET /graph/entities/:id", "/graph/entities/" + entity + "?section=" + sec.ID, "", false},
		{"POST /graph/entities/:id/separate", "/graph/entities/" + entity + "/separate", `{"document_id":"` + doc + `"}`, false},
		{"GET /graph/reviews", "/graph/reviews", "", true},
		{"GET /graph/reviews", "/graph/reviews?section=" + sec.ID, "", false},
		{"POST /graph/reviews/:id", "/graph/reviews/" + review, `{"answer":"same"}`, false},
		{"POST /graph/reviews/:id/undo", "/graph/reviews/" + review + "/undo", "", false},
		{"PUT /graph/facts/:id", "/graph/facts/" + fact, `{"action":"hide"}`, false},
	}
	covered := map[string]bool{}
	for _, tc := range cases {
		covered[tc.route] = true
		method, _, _ := strings.Cut(tc.route, " ")
		contentType := "application/json"
		if tc.body == form {
			contentType = formType
		}
		if code, _ := a.do("", method, tc.path, tc.body, contentType); code != http.StatusUnauthorized {
			t.Errorf("%s without a login: %d", tc.route, code)
		}
		code, body := a.do("B", method, tc.path, tc.body, contentType)
		if tc.mine != (code < 300) || (!tc.mine && code != http.StatusNotFound) {
			t.Errorf("%s as another user: %d %s", tc.route, code, body)
		}
		if strings.Contains(strings.ToLower(body), "secret") {
			t.Errorf("%s leaks: %s", tc.route, body)
		}
	}
	for _, r := range a.r.Routes() {
		if route := r.Method + " " + strings.TrimPrefix(r.Path, "/api/v1"); strings.Contains(route, " /graph") && !covered[route] {
			t.Errorf("%s has no case here", route)
		}
	}

	// A section is not a knowledge base, not even to its owner.
	for _, tc := range [][2]string{{"GET", ""}, {"PUT", ""}, {"DELETE", ""}, {"GET", "/documents"}} {
		if code, _ := a.do("A", tc[0], "/knowledge-bases/"+sec.ID+tc[1], `{"name":"x"}`); code != http.StatusNotFound {
			t.Errorf("%s /knowledge-bases/<section>%s: %d", tc[0], tc[1], code)
		}
	}
	if code, body := a.do("A", "POST", "/knowledge-bases/"+sec.ID+"/documents", form, formType); code != http.StatusNotFound {
		t.Errorf("upload through the knowledge base route: %d %s", code, body)
	}
	var kbs []models.KnowledgeBase
	a.ok("A", "GET", "/knowledge-bases", "", &kbs)
	if len(kbs) != 0 {
		t.Errorf("sections are listed as knowledge bases: %+v", kbs)
	}
	// Nothing of A's was changed on the way.
	a.ok("A", "GET", "/graph/reviews", "", &reviews)
	a.ok("A", "GET", section, "", &sec)
	if reviews.Reviews[0].Status != "open" || sec.Name != "Resumes" || sec.Files != 2 || sec.SchemaVersion != 1 {
		t.Errorf("changed by another user: %+v %+v", reviews.Reviews, sec)
	}
}

func TestGraph_SectionsFilesAndAnswers(t *testing.T) {
	a := newGraphAPI(t)
	for name, body := range map[string]string{
		"no name":          `{"name":" ","template":"resume"}`,
		"unknown template": `{"name":"x","template":"poems"}`,
		"custom no types":  `{"name":"x","template":"custom"}`,
		"bad types":        `{"name":"x","template":"custom","schema":{"entity_types":{"A B":{"label":"X","kind":"topic","same_name":"merge"}}}}`,
	} {
		if code, text := a.do("A", "POST", "/graph/sections", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, text)
		}
	}

	var sec graph.Section
	a.ok("A", "POST", "/graph/sections", `{"name":"  My   resumes ","template":"resume","link_across":false}`, &sec)
	if sec.Name != "My resumes" || sec.LinkAcross || sec.Schema.EntityTypes["person"].Label != "Candidate" {
		t.Fatalf("section %+v", sec)
	}
	section := "/graph/sections/" + sec.ID

	form, formType := upload(t)
	if code, text := a.do("A", "POST", section+"/documents", form, formType); code != http.StatusCreated {
		t.Fatalf("upload: %d %s", code, text)
	}
	if code, text := a.do("A", "POST", section+"/documents", form, formType); code != http.StatusConflict || !strings.Contains(text, "in this section") {
		t.Fatalf("the same file again: %d %s", code, text)
	}
	big := strings.Repeat("x", 1<<20+1<<19) // over the usual body limit, under the upload one
	if code, _ := a.do("A", "POST", section+"/documents", strings.Replace(form, "Ben Cole", big, 1), formType); code != http.StatusCreated {
		t.Fatalf("a larger file: %d", code)
	}
	a.ok("A", "POST", section+"/text", `{"title":"Notes","text":"Ben Cole worked at Acme, and more"}`, nil)
	if code, text := a.do("A", "PUT", section, `{"name":"x","link_across":true}`); code != http.StatusConflict {
		t.Fatalf("sharing with files in it: %d %s", code, text)
	}

	a.resume(sec.ID, "A", "Asha Rao")
	a.resume(sec.ID, "A", "Asha Rao")
	var files struct {
		Documents []struct {
			ID    string
			Title string
			Graph *graph.FileState
		}
		Total int
	}
	a.ok("A", "GET", section+"/documents", "", &files)
	found := 0
	for _, f := range files.Documents {
		if f.Graph != nil && f.Graph.Facts == 1 {
			found++
		}
	}
	if files.Total != 5 || found != 2 {
		t.Fatalf("files %+v", files)
	}

	var reviews struct{ Reviews []graph.Review }
	a.ok("A", "GET", "/graph/reviews?section="+sec.ID, "", &reviews)
	review := "/graph/reviews/" + reviews.Reviews[0].ID
	if code, _ := a.do("A", "POST", review, `{"answer":"maybe"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown answer: %d", code)
	}
	a.ok("A", "POST", review, `{"answer":"same"}`, nil)
	if code, _ := a.do("A", "POST", review, `{"answer":"different"}`); code != http.StatusConflict {
		t.Fatalf("answered twice: %d", code)
	}
	a.ok("A", "POST", review+"/undo", "", nil)

	var list struct {
		Sections []graph.Section
		Database struct {
			Enabled   bool
			Connected bool
			Waiting   int
		}
	}
	a.ok("A", "GET", "/graph/sections", "", &list)
	if len(list.Sections) != 1 || list.Database.Enabled || list.Database.Connected || list.Database.Waiting != 2 {
		t.Fatalf("list %+v", list)
	}

	schema := sec.Schema
	delete(schema.RelationTypes, "HAS_CERTIFICATION")
	delete(schema.EntityTypes, "certification")
	body, _ := json.Marshal(map[string]any{"schema": schema})
	a.ok("A", "PUT", section+"/schema", string(body), &sec)
	if sec.SchemaVersion != 2 || sec.Outdated != 2 {
		t.Fatalf("after new types: %+v", sec)
	}
	var again struct{ Started int }
	a.ok("A", "POST", section+"/extract-again", "", &again)
	if again.Started != 2 {
		t.Fatalf("started %d", again.Started)
	}
	a.ok("A", "DELETE", section, "", nil)
	if code, _ := a.do("A", "GET", section, ""); code != http.StatusNotFound {
		t.Fatalf("deleted section: %d", code)
	}
}
