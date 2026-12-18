package deepresearch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

// Request describes one research run.
type Request struct {
	ReportID    string
	Query       string
	Preset      config.DeepResearchPreset
	PresetName  string // display name used in the report header, e.g. "Standard"
	SourcesMode string // "web" | "kb" | "both"
	KBIDs       []string
	Web         WebSearcher // nil when SourcesMode == "kb"
	LLM         llm.Client  // personal client, resolved once
	Model       string
	NumCtx      int
}

// Result is the outcome of a run.
type Result struct {
	Title    string
	Outline  Outline
	Markdown string
	Sources  []*Source
	Stats    Stats
}

// Pipeline runs the deep research stages.
type Pipeline struct {
	KB         KBSearcher
	Ranker     Ranker
	Fetcher    PageFetcher
	Prompts    config.PromptsConfig
	Limits     config.DeepResearchConfig
	RetryDelay time.Duration // 2s in production, 0 in tests
	Now        func() time.Time
}

type runState struct {
	req     Request
	em      Emitter
	budget  *Budget
	sources *SourceRegistry
	// fetchSem bounds page fetches across the whole run (all sections).
	fetchSem chan struct{}
	mu       sync.Mutex
	notes    int
	// loaders holds, per source ID, the text loader chosen by the section that
	// registered the source, so whichever section reaches EnsureText first
	// does the same work. Guarded by mu.
	loaders map[int]func() string
	// given is the set of source IDs any section writer was shown; only these
	// may be cited. Guarded by mu.
	given map[int]bool
	// Search outcomes across the run (scout included). Guarded by mu.
	searchOK, webFailed, kbFailed int
	// webRejected is the first 401/403 from the search engine; kbRejected
	// records that the embedding provider refused the user's key.
	webRejected error
	kbRejected  bool
}

var urlRe = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S+`)

// searchDone records one search call. Failures are logged with URLs removed
// (a provider error may carry a request URL with an API key in it).
func (st *runState) searchDone(ctx context.Context, kb bool, err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	switch {
	case err == nil:
		st.searchOK++
		return
	case ctx.Err() != nil:
		return // cancelled or timed out: not an outage
	case kb:
		st.kbFailed++
		st.kbRejected = st.kbRejected || errors.Is(err, service.ErrEmbeddingKeyRejected)
	default:
		st.webFailed++
		if st.webRejected == nil && websearch.KeyRejected(err) {
			st.webRejected = err
		}
	}
	kind := "web"
	if kb {
		kind = "knowledge base"
	}
	slog.Warn("deepresearch: search failed", "report", st.req.ReportID, "kind", kind,
		"error", urlRe.ReplaceAllString(err.Error(), "[url]"))
}

// searchOutage returns an error when searches were attempted, all of them
// failed and none succeeded: the run has no evidence and must not complete.
func (st *runState) searchOutage() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	switch {
	case st.searchOK > 0:
		return nil
	case st.webRejected != nil:
		// Same wording as quick research.
		return errors.New(websearch.FailureMessage(st.req.Web.Name(), st.webRejected))
	case st.kbRejected:
		return service.ErrEmbeddingKeyRejected
	case st.webFailed > 0:
		return errors.New("Web search failed")
	case st.kbFailed > 0:
		return errors.New("Knowledge base search failed")
	}
	return nil
}

func newRunState(req Request, em Emitter, limits config.DeepResearchConfig) *runState {
	n := limits.MaxConcurrentFetches
	if n < 1 {
		n = 1
	}
	return &runState{
		req:      req,
		em:       em,
		budget:   NewBudget(limits),
		sources:  NewSourceRegistry(),
		fetchSem: make(chan struct{}, n),
		loaders:  map[int]func() string{},
		given:    map[int]bool{},
	}
}

const msgNoEvidence = "Couldn't gather enough sources to write a report"

const (
	maxTokensPlan     = 1500
	maxTokensNotes    = 4000
	maxTokensGap      = 400
	maxTokensSection  = 2500
	maxTokensAssemble = 1500
)

// Run executes the pipeline: scout, plan, sections (concurrently), assemble.
// It emits progress events but never EvComplete or EvStatus; the runner does.
func (p *Pipeline) Run(ctx context.Context, req Request, em Emitter) (*Result, error) {
	start := p.now()
	st := newRunState(req, em, p.Limits)
	scout := p.scout(ctx, st)
	outline, err := p.plan(ctx, st, scout)
	if err != nil {
		return nil, err
	}

	// All sections share the run ctx on purpose: page loaders capture the ctx
	// of the section that registered the source, so a per-section cancel
	// would degrade other sections' pages to snippets.
	n := len(outline.Sections)
	limit := p.Limits.MaxConcurrentSections
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	mds := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			mds[i], errs[i] = p.runSection(ctx, st, i, outline)
		}(i)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := st.searchOutage(); err != nil {
		return nil, err
	}
	failed, withNotes := 0, 0
	for i := range mds {
		if errs[i] != nil {
			failed++
			mds[i] = "## " + outline.Sections[i].Heading + "\n\nThis section could not be completed.\n"
		} else if !strings.HasSuffix(mds[i], "\n\n"+noSourcesText+"\n") {
			withNotes++
		}
	}
	if n == 0 || failed == n {
		return nil, errors.New("all sections failed")
	}
	if withNotes == 0 {
		// Every section is a placeholder: there is no report to assemble.
		return nil, errors.New(msgNoEvidence)
	}

	intro, conclusion := p.assemble(ctx, st, outline, mds)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var body strings.Builder
	if intro != "" {
		body.WriteString(intro + "\n\n")
	}
	body.WriteString(strings.Join(mds, "\n"))
	if conclusion != "" {
		body.WriteString("\n## Conclusion\n\n" + conclusion + "\n")
	}
	renumbered, order := Renumber(body.String(), st.isGiven)

	// Copies with rewritten IDs; registry entries keep their global IDs.
	sources := make([]*Source, 0, len(order))
	for i, id := range order {
		if src, ok := st.sources.Get(id); ok {
			c := *src
			c.ID = i + 1
			c.Text = ""
			sources = append(sources, &c)
		}
	}

	header := fmt.Sprintf("# %s\n\n> %s  ·  %s · %s · %s\n\n",
		outline.Title, strings.Join(strings.Fields(req.Query), " "), req.PresetName, sourcesLabel(req.SourcesMode), start.Format("2006-01-02"))
	markdown := header + strings.TrimRight(renumbered, "\n") + "\n\n" + ReferenceList(sources)

	stats := st.budget.Snapshot()
	st.mu.Lock()
	stats.Notes = st.notes
	st.mu.Unlock()
	stats.Words = CountWords(markdown)
	stats.DurationMs = p.now().Sub(start).Milliseconds()
	st.em.Emit(ctx, EvStats, stats)
	return &Result{Title: outline.Title, Outline: outline, Markdown: markdown, Sources: sources, Stats: stats}, nil
}

func (st *runState) isGiven(id int) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.given[id]
}

func sourcesLabel(mode string) string {
	switch mode {
	case "kb":
		return "Knowledge bases"
	case "both":
		return "Web + knowledge bases"
	}
	return "Web"
}

func (p *Pipeline) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// chat makes one LLM call, retrying once after RetryDelay on error. Each
// attempt consumes LLM budget.
func (p *Pipeline) chat(ctx context.Context, st *runState, msgs []llm.Message, maxTokens int) (string, error) {
	opts := llm.Options{Model: st.req.Model, Temperature: 0.3, MaxTokens: maxTokens, NumCtx: st.req.NumCtx}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(p.RetryDelay):
			}
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !st.budget.Take(ResLLM) {
			return "", fmt.Errorf("llm call budget exhausted")
		}
		out, err := st.req.LLM.Chat(ctx, msgs, opts)
		if err == nil {
			return out, nil
		}
		lastErr = err
	}
	return "", lastErr
}

func (p *Pipeline) today() string {
	return p.now().Format("2006-01-02")
}

// fill replaces {{.Name}} variables in a prompt template.
func fill(tmpl string, vars map[string]string) string {
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, "{{."+k+"}}", v)
	}
	return strings.NewReplacer(pairs...).Replace(tmpl)
}
