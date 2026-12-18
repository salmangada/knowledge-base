package deepresearch

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

const (
	passageSize    = 800
	passageOverlap = 100
	noSourcesText  = "Not enough sources were found for this section."
	// maxSourceChars caps the text of one source that is split into passages.
	maxSourceChars = 60000
	// maxRankCandidates caps the passages sent to the Ranker (cross-encoder);
	// BM25 picks them when there are more.
	maxRankCandidates = 150
	// maxNotes matches the cap the dr_notes prompt asks for.
	maxNotes = 30
)

type sectionEvent struct {
	Index  int    `json:"index"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

type sectionDoneEvent struct {
	Index    int    `json:"index"`
	Markdown string `json:"markdown"`
}

type gapResult struct {
	Sufficient bool     `json:"sufficient"`
	Missing    []string `json:"missing"`
	Queries    []string `json:"queries"`
}

var sourceTagRe = regexp.MustCompile(`(?i)<(\s*/?\s*source)`)

// neutralizeSourceTags defuses any <source> or </source> tag in untrusted text
// so it cannot close (or fake) the <source> block it is placed in.
func neutralizeSourceTags(s string) string {
	return sourceTagRe.ReplaceAllString(s, "&lt;$1")
}

// sourceBlock renders one passage for a prompt as a <source> block.
func sourceBlock(id int, title, text string) string {
	title = strings.ReplaceAll(neutralizeSourceTags(clip(title, 200)), `"`, "&quot;")
	return fmt.Sprintf(`<source id="%d" title="%s">%s</source>`, id, title, neutralizeSourceTags(text))
}

func (p *Pipeline) emitSection(ctx context.Context, st *runState, idx int, state, detail string) {
	st.em.Emit(ctx, EvSection, sectionEvent{Index: idx, State: state, Detail: detail})
}

func (p *Pipeline) emitStats(ctx context.Context, st *runState) {
	stats := st.budget.Snapshot()
	st.mu.Lock()
	stats.Notes = st.notes
	st.mu.Unlock()
	st.em.Emit(ctx, EvStats, stats)
}

// register adds s to the run's registry. For a new source it stores the loader
// made by mkLoad; for a known one it returns the loader stored by the section
// that registered it. Registration and loader storage are atomic, so another
// section never sees a source without its loader.
func (st *runState) register(s Source, mkLoad func() func() string) (id int, isNew bool, load func() string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	src, isNew := st.sources.Register(s)
	if isNew {
		st.loaders[src.ID] = mkLoad()
	}
	return src.ID, isNew, st.loaders[src.ID]
}

type gathered struct {
	id   int
	kb   bool
	text string // KB items: this chunk's text (a document source has many chunks)
	load func() string
}

// gather searches for every query, registers the sources, reads their text
// and returns the section's top passages ranked against goal. pages is the
// section's remaining page allowance; it is decremented per fetch planned.
func (p *Pipeline) gather(ctx context.Context, st *runState, idx int, goal string, queries []string, pages *int) []Passage {
	req := st.req
	preset := req.Preset
	useWeb := req.Web != nil && req.SourcesMode != "kb"
	useKB := req.SourcesMode != "web" && len(req.KBIDs) > 0 && p.KB != nil

	var items []gathered
	seen := map[int]bool{}
	seenChunk := map[string]bool{}
	fetches := 0
	register := func(s Source, mkLoad func() func() string) (int, func() string) {
		id, isNew, load := st.register(s, mkLoad)
		if isNew {
			ev := s // emit our own copy: the stored entry's Text is written under the registry lock
			ev.ID = id
			st.em.Emit(ctx, EvSource, ev)
		}
		return id, load
	}
	add := func(s Source, mkLoad func() func() string, kb bool) {
		id, load := register(s, mkLoad)
		if !seen[id] {
			seen[id] = true
			items = append(items, gathered{id: id, kb: kb, load: load})
		}
	}

	for _, q := range queries {
		if ctx.Err() != nil {
			break
		}
		if useWeb && st.budget.Take(ResWebSearch) {
			res, err := req.Web.Search(ctx, q, websearch.Options{MaxResults: preset.WebResultsPerQuery, IncludeRawContent: true})
			st.searchDone(ctx, false, err)
			if err == nil {
				for _, r := range res {
					if strings.TrimSpace(r.URL) == "" {
						continue
					}
					title := r.Title
					if strings.TrimSpace(title) == "" {
						title = r.URL
					}
					src := Source{Kind: SourceWeb, Title: title, URL: r.URL, Snippet: cleanSnippet(r.Content, 300), Section: idx}
					add(src, func() func() string { return p.webLoader(ctx, st, r, pages, &fetches) }, false)
				}
			}
		}
		if useKB && st.budget.Take(ResKBSearch) {
			hits, err := p.KB.Search(ctx, q, req.KBIDs, preset.KBResultsPerQuery)
			st.searchDone(ctx, true, err)
			if err == nil {
				// One source per document (one chip, one reference); each new
				// chunk of it becomes its own passage.
				for _, h := range hits {
					chunkKey := h.ChunkID
					if chunkKey == "" {
						chunkKey = h.DocumentID + "\x00" + h.Content
					}
					if seenChunk[chunkKey] || strings.TrimSpace(h.Content) == "" {
						continue
					}
					seenChunk[chunkKey] = true
					content := h.Content
					src := Source{
						Kind: SourceKB, Title: h.DocumentTitle, Snippet: clip(content, 300),
						KBID: h.KBID, KBName: h.KBName, DocumentID: h.DocumentID, ChunkID: h.ChunkID, Section: idx,
					}
					id, load := register(src, func() func() string { return func() string { return content } })
					items = append(items, gathered{id: id, kb: true, text: content, load: load})
				}
			}
		}
	}

	if fetches == 1 {
		p.emitSection(ctx, st, idx, StReading, "Reading 1 page")
	} else if fetches > 1 {
		p.emitSection(ctx, st, idx, StReading, fmt.Sprintf("Reading %d pages", fetches))
	}
	texts := make([]string, len(items))
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func(i int, it gathered) {
			defer wg.Done()
			texts[i] = st.sources.EnsureText(it.id, func() string { return clipText(it.load(), maxSourceChars) })
		}(i, it)
	}
	wg.Wait()

	var passages []Passage
	for i, it := range items {
		if strings.TrimSpace(texts[i]) == "" {
			continue
		}
		if it.kb {
			passages = append(passages, Passage{SourceID: it.id, Text: clipText(it.text, maxSourceChars)})
			continue
		}
		for _, part := range SplitPassages(texts[i], passageSize, passageOverlap) {
			if strings.TrimSpace(part) != "" {
				passages = append(passages, Passage{SourceID: it.id, Text: part})
			}
		}
	}
	passages = p.rank(ctx, goal, passages, preset.PassagesPerSection)
	p.emitStats(ctx, st)
	return passages
}

// webLoader picks how a new web source's text is obtained: the provider's raw
// content, else a page fetch while the section allowance and run budget allow,
// else the snippet. Called with st.mu held, so it must not lock st.mu.
func (p *Pipeline) webLoader(ctx context.Context, st *runState, r websearch.Result, pages *int, fetches *int) func() string {
	snippet := r.Content
	if strings.TrimSpace(r.RawContent) != "" {
		raw := r.RawContent
		return func() string {
			st.budget.RecordPageRead()
			return raw
		}
	}
	if p.Fetcher == nil || *pages <= 0 || !st.budget.Take(ResPage) {
		return func() string { return snippet }
	}
	*pages--
	*fetches++
	url := r.URL
	return func() string {
		select {
		case st.fetchSem <- struct{}{}:
		case <-ctx.Done():
			return snippet
		}
		defer func() { <-st.fetchSem }()
		pg, err := p.Fetcher.Fetch(ctx, url)
		if err != nil || pg == nil || strings.TrimSpace(pg.Text) == "" {
			return snippet
		}
		st.budget.RecordPageRead()
		return pg.Text
	}
}

// rank orders passages by relevance to goal and keeps the top keep (all when
// keep <= 0). It uses the Ranker, falling back to BM25. Only the best
// maxRankCandidates passages by BM25 are sent to the Ranker.
func (p *Pipeline) rank(ctx context.Context, goal string, passages []Passage, keep int) []Passage {
	if len(passages) == 0 {
		return nil
	}
	texts := passageTexts(passages)
	var scores []float64
	if p.Ranker != nil {
		if len(passages) > maxRankCandidates {
			passages = sortByScore(passages, BM25Scores(goal, texts))[:maxRankCandidates]
			texts = passageTexts(passages)
		}
		scores = p.Ranker.Score(ctx, goal, texts)
	}
	if len(scores) != len(texts) {
		scores = BM25Scores(goal, texts)
	}
	passages = sortByScore(passages, scores)
	if keep > 0 && len(passages) > keep {
		passages = passages[:keep]
	}
	return passages
}

func passageTexts(passages []Passage) []string {
	texts := make([]string, len(passages))
	for i, ps := range passages {
		texts[i] = ps.Text
	}
	return texts
}

// sortByScore sets each passage's score and sorts by it, best first.
func sortByScore(passages []Passage, scores []float64) []Passage {
	for i := range passages {
		passages[i].Score = scores[i]
	}
	sort.SliceStable(passages, func(a, b int) bool { return passages[a].Score > passages[b].Score })
	return passages
}

// clipText keeps at most n runes of s.
func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

// parseNotes decodes the notes JSON, keeps only source IDs in allowed, drops
// notes left with none and dedupes identical claims. When the JSON is broken
// (e.g. cut off at the token limit) the complete note objects before the break
// are kept; an error means nothing could be recovered.
func parseNotes(raw string, allowed map[int]bool) ([]Note, error) {
	var v struct {
		Notes []Note `json:"notes"`
	}
	if err := ExtractJSON(raw, &v); err != nil {
		if v.Notes = salvageNotes(raw); len(v.Notes) == 0 {
			return nil, err
		}
	}
	return mergeNotes(nil, v.Notes, allowed), nil
}

// salvageNotes decodes the complete objects of a truncated "notes" array.
func salvageNotes(raw string) []Note {
	i := strings.Index(raw, `"notes"`)
	if i < 0 {
		return nil
	}
	j := strings.IndexByte(raw[i:], '[')
	if j < 0 {
		return nil
	}
	rest := raw[i+j+1:]
	var out []Note
	for {
		rest = strings.TrimLeft(rest, " \t\r\n,")
		if !strings.HasPrefix(rest, "{") {
			return out
		}
		obj := balancedSpan(rest)
		var n Note
		if obj == "" || json.Unmarshal([]byte(obj), &n) != nil {
			return out
		}
		out = append(out, n)
		rest = rest[len(obj):]
	}
}

// mergeNotes appends the valid, not-yet-seen notes of add to base. A nil
// allowed map keeps every source ID.
func mergeNotes(base, add []Note, allowed map[int]bool) []Note {
	out := append([]Note(nil), base...)
	seen := map[string]bool{}
	for _, n := range out {
		seen[n.Claim] = true
	}
	for _, n := range add {
		claim := strings.TrimSpace(n.Claim)
		if claim == "" || seen[claim] {
			continue
		}
		var ids []int
		have := map[int]bool{}
		for _, id := range n.Sources {
			if (allowed == nil || allowed[id]) && !have[id] {
				have[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		seen[claim] = true
		out = append(out, Note{Claim: claim, Sources: ids})
	}
	return out
}

// parseGap decodes the gap check. Unparseable output, or no usable queries,
// means sufficient (no extra round). A reply without "sufficient" is judged by
// whether it proposes queries. Queries are capped at max.
func parseGap(raw string, max int) gapResult {
	var v struct {
		Sufficient *bool    `json:"sufficient"`
		Missing    []string `json:"missing"`
		Queries    []string `json:"queries"`
	}
	if err := ExtractJSON(raw, &v); err != nil {
		return gapResult{Sufficient: true}
	}
	var res gapResult
	for _, m := range v.Missing {
		if m = strings.TrimSpace(m); m != "" {
			res.Missing = append(res.Missing, m)
		}
	}
	seen := map[string]bool{}
	for _, q := range v.Queries {
		q = strings.TrimSpace(q)
		if q == "" || seen[q] || len(res.Queries) >= max {
			continue
		}
		seen[q] = true
		res.Queries = append(res.Queries, q)
	}
	res.Sufficient = len(res.Queries) == 0
	if v.Sufficient != nil && *v.Sufficient {
		res.Sufficient = true
	}
	return res
}

// runSection researches and writes one section of outline. It returns the
// section markdown, starting with its "## heading" line.
func (p *Pipeline) runSection(ctx context.Context, st *runState, idx int, outline Outline) (string, error) {
	sec := outline.Sections[idx]
	preset := st.req.Preset
	fail := func(err error) (string, error) {
		p.emitSection(ctx, st, idx, StFailed, "")
		return "", err
	}
	finish := func(body string, noteCount int) (string, error) {
		md := "## " + sec.Heading + "\n\n" + body + "\n"
		st.em.Emit(ctx, EvSectionDone, sectionDoneEvent{Index: idx, Markdown: md})
		detail := fmt.Sprintf("%d notes", noteCount)
		if noteCount == 1 {
			detail = "1 note"
		}
		p.emitSection(ctx, st, idx, StDone, detail)
		return md, nil
	}

	pages := preset.PagesPerSection
	p.emitSection(ctx, st, idx, StSearching, "")
	passages := p.gather(ctx, st, idx, sec.Goal, sec.Queries, &pages)
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if len(passages) == 0 {
		return finish(noSourcesText, 0)
	}

	p.emitSection(ctx, st, idx, StNoting, "")
	notes, err := p.notes(ctx, st, sec.Goal, passages)
	if err != nil {
		return fail(err)
	}
	p.addNotes(ctx, st, len(notes))

	if preset.GapQueries > 0 {
		p.emitSection(ctx, st, idx, StChecking, "")
		raw, err := p.chat(ctx, st, []llm.Message{{Role: "user", Content: fill(p.Prompts.DRGap, map[string]string{
			"Goal":       sec.Goal,
			"Notes":      formatNotes(notes),
			"MaxQueries": strconv.Itoa(preset.GapQueries),
		})}}, maxTokensGap)
		if err != nil {
			return fail(err)
		}
		if gap := parseGap(raw, preset.GapQueries); !gap.Sufficient {
			p.emitSection(ctx, st, idx, StDeepening, "")
			more := p.gather(ctx, st, idx, sec.Goal, gap.Queries, &pages)
			if err := ctx.Err(); err != nil {
				return fail(err)
			}
			have := map[string]bool{}
			for _, ps := range passages {
				have[passageKey(ps)] = true
			}
			var fresh []Passage
			for _, ps := range more {
				if !have[passageKey(ps)] {
					fresh = append(fresh, ps)
				}
			}
			if len(fresh) > 0 {
				extra, err := p.notes(ctx, st, sec.Goal, fresh)
				if err != nil {
					return fail(err)
				}
				before := len(notes)
				notes = mergeNotes(notes, extra, nil)
				p.addNotes(ctx, st, len(notes)-before)
			}
		}
	}

	if len(notes) == 0 {
		// Nothing to cite: never let the writer fill the section from memory.
		return finish(noSourcesText, 0)
	}

	p.emitSection(ctx, st, idx, StWriting, "")
	givenHere := map[int]bool{}
	for _, n := range notes {
		for _, id := range n.Sources {
			givenHere[id] = true
		}
	}
	out, err := p.chat(ctx, st, []llm.Message{{Role: "user", Content: fill(p.Prompts.DRSection, map[string]string{
		"Title":   outline.Title,
		"Outline": formatOutline(outline),
		"Heading": sec.Heading,
		"Goal":    sec.Goal,
		"Notes":   formatNotes(notes),
		"Words":   strconv.Itoa(preset.WordsPerSection),
	})}}, maxTokensSection)
	if err != nil {
		return fail(err)
	}
	body := FilterCitations(stripLeadingHeading(out), func(id int) bool { return givenHere[id] })
	if strings.TrimSpace(body) == "" {
		return finish(noSourcesText, len(notes))
	}
	st.mu.Lock()
	for id := range givenHere {
		st.given[id] = true
	}
	st.mu.Unlock()
	return finish(body, len(notes))
}

// notes runs the notes call over passages and returns the validated notes.
// A reply that is not usable JSON is retried once.
func (p *Pipeline) notes(ctx context.Context, st *runState, goal string, passages []Passage) ([]Note, error) {
	allowed := map[int]bool{}
	blocks := make([]string, 0, len(passages))
	for _, ps := range passages {
		allowed[ps.SourceID] = true
		title := ""
		if src, ok := st.sources.Get(ps.SourceID); ok {
			title = src.Title
		}
		blocks = append(blocks, sourceBlock(ps.SourceID, title, ps.Text))
	}
	msgs := []llm.Message{{Role: "user", Content: fill(p.Prompts.DRNotes, map[string]string{
		"Goal":     goal,
		"Passages": strings.Join(blocks, "\n\n"),
	})}}
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := p.chat(ctx, st, msgs, maxTokensNotes)
		if err != nil {
			return nil, err
		}
		notes, perr := parseNotes(raw, allowed)
		if perr == nil {
			return notes, nil
		}
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: raw},
			llm.Message{Role: "user", Content: fmt.Sprintf("Your previous reply was not valid JSON: %v. Reply with JSON only, at most %d notes.", perr, maxNotes)},
		)
	}
	return nil, nil
}

func (p *Pipeline) addNotes(ctx context.Context, st *runState, n int) {
	st.mu.Lock()
	st.notes += n
	st.mu.Unlock()
	p.emitStats(ctx, st)
}

func passageKey(ps Passage) string {
	return strconv.Itoa(ps.SourceID) + "\x00" + ps.Text
}

// formatNotes renders notes as "- claim [12, 4]" lines.
func formatNotes(notes []Note) string {
	if len(notes) == 0 {
		return "(none)"
	}
	var b strings.Builder
	for _, n := range notes {
		ids := make([]string, len(n.Sources))
		for i, id := range n.Sources {
			ids[i] = strconv.Itoa(id)
		}
		fmt.Fprintf(&b, "- %s [%s]\n", neutralizeSourceTags(n.Claim), strings.Join(ids, ", "))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatOutline(o Outline) string {
	var b strings.Builder
	for i, s := range o.Sections {
		fmt.Fprintf(&b, "%d. %s: %s\n", i+1, s.Heading, s.Goal)
	}
	return strings.TrimRight(b.String(), "\n")
}

var leadingHeadingRe = regexp.MustCompile(`^#{1,2}(\s|$)`)

// stripLeadingHeading drops a leading "#" or "##" heading line the model may
// have written, since the code adds the section heading itself.
func stripLeadingHeading(s string) string {
	s = strings.TrimSpace(s)
	first, rest, _ := strings.Cut(s, "\n")
	if leadingHeadingRe.MatchString(first) {
		s = strings.TrimSpace(rest)
	}
	return s
}
