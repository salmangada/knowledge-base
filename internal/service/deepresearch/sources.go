package deepresearch

import "sync"

// SourceRegistry assigns stable IDs to sources and dedupes them. Stored
// entries are never replaced, so callers may hold *Source pointers.
type SourceRegistry struct {
	mu    sync.Mutex
	byKey map[string]*Source
	list  []*Source
	once  map[int]*sync.Once
}

func NewSourceRegistry() *SourceRegistry {
	return &SourceRegistry{byKey: map[string]*Source{}, once: map[int]*sync.Once{}}
}

func sourceKey(s Source) string {
	if s.Kind == SourceKB {
		if s.DocumentID != "" {
			return "kb:" + s.DocumentID // a document is one source, however many chunks match
		}
		return "kb:" + s.ChunkID
	}
	return "web:" + s.URL
}

// Register returns the existing entry (false) for a duplicate key, or stores
// s with the next ID starting at 1 (true).
func (r *SourceRegistry) Register(s Source) (*Source, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := sourceKey(s)
	if ex, ok := r.byKey[key]; ok {
		return ex, false
	}
	s.ID = len(r.list) + 1
	p := &s
	r.byKey[key] = p
	r.list = append(r.list, p)
	r.once[p.ID] = &sync.Once{}
	return p, true
}

func (r *SourceRegistry) Get(id int) (*Source, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id < 1 || id > len(r.list) {
		return nil, false
	}
	return r.list[id-1], true
}

// EnsureText runs load at most once per source and returns the stored text.
func (r *SourceRegistry) EnsureText(id int, load func() string) string {
	r.mu.Lock()
	s, ok := r.byIDLocked(id)
	o := r.once[id]
	r.mu.Unlock()
	if !ok {
		return ""
	}
	o.Do(func() {
		text := load()
		r.mu.Lock()
		s.Text = text
		r.mu.Unlock()
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	return s.Text
}

func (r *SourceRegistry) byIDLocked(id int) (*Source, bool) {
	if id < 1 || id > len(r.list) {
		return nil, false
	}
	return r.list[id-1], true
}

// All returns the sources ordered by ID.
func (r *SourceRegistry) All() []*Source {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*Source(nil), r.list...)
}
