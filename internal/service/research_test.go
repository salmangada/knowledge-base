package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

type failingSearch struct{ err error }

func (f failingSearch) ID() string   { return "brave" }
func (f failingSearch) Name() string { return "Brave" }
func (f failingSearch) Search(context.Context, string, websearch.Options) ([]websearch.Result, error) {
	return nil, f.err
}

func TestStreamResearch_SearchErrorNeverCarriesProviderText(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"auth", &websearch.StatusError{Provider: "brave", Status: 401}, "Brave rejected your key"},
		{"other status", &websearch.StatusError{Provider: "brave", Status: 500}, "Brave search failed"},
		{"transport", errors.New("dial tcp: sk-secret-xyz"), "Couldn't reach Brave"},
	}
	for _, c := range cases {
		svc := NewResearchService(nil, &config.Config{})
		ctx := websearch.WithRegistry(context.Background(), websearch.NewRegistryFrom("", failingSearch{c.err}))
		err := svc.StreamResearch(ctx, &ResearchRequest{Query: "q"}, event.NewEventBus())
		if err == nil || err.Error() != c.want || strings.Contains(err.Error(), "sk-secret-xyz") {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}
