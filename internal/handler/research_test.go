package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

type fakeSearchProvider struct{ id, name string }

func (f fakeSearchProvider) ID() string   { return f.id }
func (f fakeSearchProvider) Name() string { return f.name }
func (f fakeSearchProvider) Search(ctx context.Context, q string, o websearch.Options) ([]websearch.Result, error) {
	return nil, nil
}

// fakeKeys is a userKeys/researchKeys fake: it reports a fixed readiness and
// attaches reg to the context like SettingsService.WithUserKeys does.
type fakeKeys struct {
	ready   service.Readiness
	reg     *websearch.Registry
	catalog []websearch.Availability
	userIDs []string
}

func (f *fakeKeys) Readiness(context.Context, string) (service.Readiness, error) {
	return f.ready, nil
}
func (f *fakeKeys) WithUserKeys(ctx context.Context, userID string) (context.Context, error) {
	f.userIDs = append(f.userIDs, userID)
	if f.reg != nil {
		ctx = websearch.WithRegistry(ctx, f.reg)
	}
	return ctx, nil
}
func (f *fakeKeys) SearchCatalog(context.Context, string) ([]websearch.Availability, error) {
	return f.catalog, nil
}

type fakeStreamer struct {
	called chan bool // receives whether the ctx registry was non-empty
}

func (f fakeStreamer) StreamResearch(ctx context.Context, _ *service.ResearchRequest, _ *event.EventBus) error {
	f.called <- !websearch.RegistryFrom(ctx).Empty()
	<-ctx.Done()
	return nil
}

func researchRouter(keys *fakeKeys, streamer researchStreamer) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewResearchHandler(streamer, keys)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", "u1") })
	r.GET("/providers", h.Providers)
	r.POST("/chat", h.Chat)
	return r
}

func postChat(r *gin.Engine) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(`{"query":"what is go"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestProviders_ReturnsBareCatalogArray(t *testing.T) {
	keys := &fakeKeys{catalog: websearch.Catalog(map[string]string{"brave": "k"}, "")}
	r := researchRouter(keys, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/providers", nil))
	want := `[{"id":"tavily","name":"Tavily","available":false,"reason":"no_key"},{"id":"serpapi","name":"SerpAPI","available":false,"reason":"no_key"},{"id":"brave","name":"Brave","available":true},{"id":"searxng","name":"SearXNG","available":false,"reason":"not_configured"}]`
	if got := strings.TrimSpace(w.Body.String()); w.Code != 200 || got != want {
		t.Fatalf("code %d body %s", w.Code, got)
	}
}

func TestChat_RequiresSearchAndModelKeys(t *testing.T) {
	cases := []struct {
		ready service.Readiness
		want  string
	}{
		{service.Readiness{Model: true}, "Add a search key in Settings"},
		{service.Readiness{Search: true}, "Add a model key in Settings"},
	}
	for _, c := range cases {
		w := postChat(researchRouter(&fakeKeys{ready: c.ready}, nil))
		if w.Code != 400 || strings.TrimSpace(w.Body.String()) != `{"error":"`+c.want+`"}` {
			t.Fatalf("code %d body %s", w.Code, w.Body.String())
		}
	}
}

func TestChat_NonEmptyRegistryPassesEmptyCheck(t *testing.T) {
	keys := &fakeKeys{
		ready: service.Readiness{Model: true, Search: true},
		reg:   websearch.NewRegistryFrom("", fakeSearchProvider{"brave", "Brave"}),
	}
	st := fakeStreamer{called: make(chan bool, 1)}
	r := researchRouter(keys, st)

	ctx, cancel := context.WithCancel(context.Background())
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(`{"query":"what is go"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	done := make(chan struct{})
	go func() { r.ServeHTTP(w, req); close(done) }()

	if nonEmpty := <-st.called; !nonEmpty {
		t.Fatal("streamer must see the user's registry")
	}
	cancel()
	<-done
	if w.Code != http.StatusOK {
		t.Fatalf("code %d body %s", w.Code, w.Body.String())
	}
}
