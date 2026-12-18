package websearch

import "github.com/salman/knowledge-base/internal/config"

// ProviderInfo describes a registered provider for API responses.
type ProviderInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Registry holds the configured search providers in a stable order.
type Registry struct {
	defaultID string
	providers []Provider
}

// NewRegistry registers every provider whose key/URL is set, in the order
// tavily, serpapi, brave, searxng.
func NewRegistry(cfg config.ResearchConfig) *Registry {
	var ps []Provider
	if cfg.TavilyAPIKey != "" {
		ps = append(ps, NewTavily(cfg.TavilyAPIKey, ""))
	}
	if cfg.SerpAPIKey != "" {
		ps = append(ps, NewSerpAPI(cfg.SerpAPIKey, ""))
	}
	if cfg.BraveAPIKey != "" {
		ps = append(ps, NewBrave(cfg.BraveAPIKey, ""))
	}
	if cfg.SearXNGURL != "" {
		ps = append(ps, NewSearXNG(cfg.SearXNGURL))
	}
	return NewRegistryFrom(cfg.SearchProvider, ps...)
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
