package websearch

import (
	"context"
	"strings"
)

// ProviderInfo describes a registered provider for API responses.
type ProviderInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Availability describes one search engine and whether the user can use it.
type Availability struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// Registry holds the available search providers in a stable order.
type Registry struct {
	defaultID string
	providers []Provider
}

func keyOf(keys map[string]string, id string) string {
	return strings.TrimSpace(keys[id])
}

// ForUser registers keyed engines that have a key, plus SearXNG when the URL
// is set, in the order tavily, serpapi, brave, searxng. Default is the first.
func ForUser(keys map[string]string, searxngURL string) *Registry {
	var ps []Provider
	if k := keyOf(keys, "tavily"); k != "" {
		ps = append(ps, NewTavily(k, ""))
	}
	if k := keyOf(keys, "serpapi"); k != "" {
		ps = append(ps, NewSerpAPI(k, ""))
	}
	if k := keyOf(keys, "brave"); k != "" {
		ps = append(ps, NewBrave(k, ""))
	}
	if u := strings.TrimSpace(searxngURL); u != "" {
		ps = append(ps, NewSearXNG(u))
	}
	return NewRegistryFrom("", ps...)
}

// Catalog lists all four engines with availability, in the global order.
func Catalog(keys map[string]string, searxngURL string) []Availability {
	keyed := []struct{ id, name string }{{"tavily", "Tavily"}, {"serpapi", "SerpAPI"}, {"brave", "Brave"}}
	out := make([]Availability, 0, 4)
	for _, e := range keyed {
		a := Availability{ID: e.id, Name: e.name, Available: keyOf(keys, e.id) != ""}
		if !a.Available {
			a.Reason = "no_key"
		}
		out = append(out, a)
	}
	s := Availability{ID: "searxng", Name: "SearXNG", Available: strings.TrimSpace(searxngURL) != ""}
	if !s.Available {
		s.Reason = "not_configured"
	}
	return append(out, s)
}

type registryCtxKey struct{}

// WithRegistry attaches a per-user registry to ctx.
func WithRegistry(ctx context.Context, r *Registry) context.Context {
	return context.WithValue(ctx, registryCtxKey{}, r)
}

// RegistryFrom returns the registry on ctx, or an empty one; never nil.
func RegistryFrom(ctx context.Context) *Registry {
	if r, ok := ctx.Value(registryCtxKey{}).(*Registry); ok && r != nil {
		return r
	}
	return NewRegistryFrom("")
}

// NewRegistryFrom builds a registry from explicit providers (used by tests).
func NewRegistryFrom(defaultID string, providers ...Provider) *Registry {
	return &Registry{defaultID: defaultID, providers: providers}
}
func (r *Registry) find(id string) Provider {
	if id == "" {
		return nil
	}
	for _, p := range r.providers {
		if p.ID() == id {
			return p
		}
	}
	return nil
}

// Get returns the provider with the given id, else the default, else the
// first registered, else nil.
func (r *Registry) Get(id string) Provider {
	if p := r.find(id); p != nil {
		return p
	}
	if p := r.find(r.defaultID); p != nil {
		return p
	}
	if len(r.providers) > 0 {
		return r.providers[0]
	}
	return nil
}

// List returns the registered providers in registration order.
func (r *Registry) List() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, ProviderInfo{ID: p.ID(), Name: p.Name()})
	}
	return out
}

// Empty reports whether no provider is registered.
func (r *Registry) Empty() bool { return len(r.providers) == 0 }
