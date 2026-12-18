// Package deepresearch implements the multi-step research pipeline.
package deepresearch

type SectionPlan struct {
	Heading string   `json:"heading"`
	Goal    string   `json:"goal"`
	Queries []string `json:"queries"`
}

type Outline struct {
	Title    string        `json:"title"`
	Sections []SectionPlan `json:"sections"`
}

type Note struct {
	Claim   string `json:"claim"`
	Sources []int  `json:"sources"`
}

type SourceKind string

const (
	SourceWeb SourceKind = "web"
	SourceKB  SourceKind = "kb"
)

type Source struct {
	ID         int        `json:"id"`
	Kind       SourceKind `json:"kind"`
	Title      string     `json:"title"`
	URL        string     `json:"url,omitempty"`
	Snippet    string     `json:"snippet"`
	KBID       string     `json:"kb_id,omitempty"`
	KBName     string     `json:"kb_name,omitempty"`
	DocumentID string     `json:"document_id,omitempty"`
	ChunkID    string     `json:"chunk_id,omitempty"`
	Section    int        `json:"section"` // first section that found it
	Text       string     `json:"-"`
}

type Passage struct {
	SourceID int
	Text     string
	Score    float64
}

type Stats struct {
	WebSearches int   `json:"web_searches"`
	KBSearches  int   `json:"kb_searches"`
	PagesRead   int   `json:"pages_read"`
	Notes       int   `json:"notes"`
	LLMCalls    int   `json:"llm_calls"`
	Words       int   `json:"words"`
	DurationMs  int64 `json:"duration_ms"`
	Capped      bool  `json:"capped"`
}

const (
	EvStatus      = "status"
	EvPlan        = "plan"
	EvSection     = "section"
	EvSource      = "source"
	EvStats       = "stats"
	EvSectionDone = "section_done"
	EvDelta       = "delta"
	EvComplete    = "complete"
	EvError       = "error"
)

const (
	StQueued    = "queued"
	StSearching = "searching"
	StReading   = "reading"
	StNoting    = "noting"
	StChecking  = "checking"
	StDeepening = "deepening"
	StWriting   = "writing"
	StDone      = "done"
	StFailed    = "failed"
)
