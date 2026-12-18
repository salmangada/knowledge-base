package deepresearch

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
	"github.com/salman/knowledge-base/internal/service/websearch/fetch"
)

const planJSON = `{"title":"Vaccines","sections":[{"heading":"Alpha","goal":"ga","queries":["q"]},{"heading":"Beta","goal":"gb","queries":["q"]}]}`

func e2eWeb() *fakeWeb {
	return &fakeWeb{results: map[string][]websearch.Result{"": {
		{Title: "A", URL: "https://a.example/x", Content: "alpha snippet"},
		{Title: "B", URL: "https://b.example/x", Content: "beta snippet"},
		{Title: "C", URL: "https://c.example/x", Content: "gamma snippet"},
	}}}
}

func e2ePipeline() *Pipeline {
	p := testPipeline()
	p.Ranker = fakeRanker{}
	p.Fetcher = &fakeFetcher{pages: map[string]*fetch.Page{}}
	p.Now = func() time.Time { return time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC) }
	return p
}

func e2eReplies() map[string][]string {
	return map[string][]string{
		"PLAN":                     {planJSON},
		"NOTES":                    {`{"notes":[{"claim":"c1","sources":[1,2,3]}]}`},
		"GAP":                      {`{"sufficient":true}`},
		"SECTION Vaccines | Alpha": {"Alpha text [1][3]."},
		"SECTION Vaccines | Beta":  {"Beta text [2]."},
		"ASSEMBLE":                 {"Intro text\n:::conclusion\nClosing"},
	}
}

func e2eRequest(l *fakeLLM, web WebSearcher) Request {
	return Request{Query: "how do vaccines work", Preset: standardPreset, PresetName: "Standard", SourcesMode: "web", Web: web, LLM: l}
}

var citeRe = regexp.MustCompile(`\[(\d+)\]`)

func TestPipeline_EndToEnd(t *testing.T) {
	l := newFakeLLM(e2eReplies())
	em := &recEmitter{}
	res, err := e2ePipeline().Run(context.Background(), e2eRequest(l, e2eWeb()), em)
	if err != nil {
		t.Fatal(err)
	}
	md := res.Markdown
	if !strings.HasPrefix(md, "# Vaccines\n\n> how do vaccines work  ·  Standard · Web · 2026-12-18\n\nIntro text") {
		t.Fatalf("bad start: %q", md)
	}
	for _, want := range []string{"## Alpha", "## Beta", "## Conclusion\n\nClosing", "## References"} {
		if !strings.Contains(md, want) {
			t.Fatalf("missing %q in\n%s", want, md)
		}
	}
	if len(res.Sources) != 3 {
		t.Fatalf("sources=%d", len(res.Sources))
	}
	refs := md[strings.Index(md, "## References"):]
	for _, m := range citeRe.FindAllStringSubmatch(md[:len(md)-len(refs)], -1) {
		n, _ := strconv.Atoi(m[1])
		if n < 1 || n > len(res.Sources) {
			t.Fatalf("citation %s out of range", m[0])
		}
	}
	for i, s := range res.Sources {
		if s.ID != i+1 {
			t.Fatalf("source %d has ID %d", i, s.ID)
		}
	}
	if res.Stats.Words != CountWords(md) || res.Stats.Words == 0 || res.Stats.Notes == 0 {
		t.Fatalf("stats=%+v", res.Stats)
	}
	typs := em.types()
	pos := map[string]int{}
	for i, ty := range typs {
		if _, ok := pos[ty]; !ok {
			pos[ty] = i
		}
	}
	prev := -1
	for _, ty := range []string{EvPlan, EvSection, EvSource, EvSectionDone, EvDelta} {
		at, ok := pos[ty]
		if !ok || at < prev {
			t.Fatalf("event order wrong for %s: %v", ty, typs)
		}
		prev = at
	}
	if typs[len(typs)-1] != EvStats {
		t.Fatalf("last event %s", typs[len(typs)-1])
	}
	for _, ty := range typs {
		if ty == EvComplete || ty == EvStatus {
			t.Fatalf("run must not emit %s", ty)
		}
	}
	d, _ := em.first(EvDelta)
	if _, ok := d.(map[string]string); !ok {
		t.Fatalf("delta shape %T", d)
	}
}

func TestPipeline_RegistryNotMutated(t *testing.T) {
	// Section Alpha cites only [3], so it becomes [1] in the output.
	r := e2eReplies()
	r["SECTION Vaccines | Alpha"] = []string{"Alpha [3]."}
	r["SECTION Vaccines | Beta"] = []string{"Beta [3]."}
	em := &recEmitter{}
	res, err := e2ePipeline().Run(context.Background(), e2eRequest(newFakeLLM(r), e2eWeb()), em)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sources) != 1 || res.Sources[0].ID != 1 || res.Sources[0].Title != "C" {
		t.Fatalf("sources=%+v", res.Sources)
	}
	if !strings.Contains(res.Markdown, "Alpha [1].") {
		t.Fatalf("md=%s", res.Markdown)
	}
	// The source event (registry view) still carries the global ID.
	em.mu.Lock()
	defer em.mu.Unlock()
	for _, e := range em.events {
		if e.Type == EvSource && e.Data.(Source).Title == "C" && e.Data.(Source).ID != 3 {
			t.Fatalf("registry ID changed: %+v", e.Data)
		}
	}
}

func TestPipeline_OnlyIssuedIDsSurvive(t *testing.T) {
	r := e2eReplies()
	r["SECTION Vaccines | Alpha"] = []string{"Alpha claim [42] and more [1]."}
	res, err := e2ePipeline().Run(context.Background(), e2eRequest(newFakeLLM(r), e2eWeb()), &recEmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Markdown, "42") || strings.Contains(res.Markdown, "[]") {
		t.Fatalf("md=%s", res.Markdown)
	}
}

func TestPipeline_MalformedNotesSkipsWriter(t *testing.T) {
	r := e2eReplies()
	r["NOTES"] = []string{"I could not produce JSON, sorry."}
	l := newFakeLLM(r)
	em := &recEmitter{}
	_, err := e2ePipeline().Run(context.Background(), e2eRequest(l, e2eWeb()), em)
	// No section has notes: the run fails instead of completing with placeholders.
	if err == nil || err.Error() != msgNoEvidence {
		t.Fatalf("err=%v", err)
	}
	// Each section retries its notes once, then has nothing to write from.
	if got := l.callsFor("NOTES"); got != 4 {
		t.Fatalf("notes calls=%d, want 4", got)
	}
	if l.callsFor("SECTION") != 0 || l.callsFor("ASSEMBLE") != 0 {
		t.Fatalf("writer=%d assemble=%d", l.callsFor("SECTION"), l.callsFor("ASSEMBLE"))
	}
	em.mu.Lock()
	defer em.mu.Unlock()
	for _, e := range em.events {
		if e.Type == EvSectionDone && !strings.Contains(e.Data.(sectionDoneEvent).Markdown, noSourcesText) {
			t.Fatalf("section preview not a placeholder: %+v", e.Data)
		}
	}
}

func TestPipeline_OneSectionWithoutNotesStillCompletes(t *testing.T) {
	r := e2eReplies()
	// Alpha's notes are garbage (and stay so on retry); Beta's are fine.
	r["NOTES ga"] = []string{"no json"}
	l := newFakeLLM(r)
	res, err := e2ePipeline().Run(context.Background(), e2eRequest(l, e2eWeb()), &recEmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Markdown, "## Alpha\n\n"+noSourcesText+"\n") || !strings.Contains(res.Markdown, "Beta text [") {
		t.Fatalf("md=%s", res.Markdown)
	}
	if l.callsFor("ASSEMBLE") != 1 {
		t.Fatalf("assemble calls=%d", l.callsFor("ASSEMBLE"))
	}
}

func TestPipeline_FailedPlusEmptySectionsFailRun(t *testing.T) {
	r := e2eReplies()
	r["NOTES ga"] = []string{"no json"}
	delete(r, "SECTION Vaccines | Beta") // Beta's writer errors
	l := newFakeLLM(r)
	_, err := e2ePipeline().Run(context.Background(), e2eRequest(l, e2eWeb()), &recEmitter{})
	if err == nil || err.Error() != msgNoEvidence || l.callsFor("ASSEMBLE") != 0 {
		t.Fatalf("err=%v assemble=%d", err, l.callsFor("ASSEMBLE"))
	}
}

func TestPipeline_SearchOutageFailsRun(t *testing.T) {
	web := &fakeWeb{err: errors.New(`Get "https://api.example/search?api_key=SECRET": dial tcp: refused`)}
	l := newFakeLLM(e2eReplies())
	_, err := e2ePipeline().Run(context.Background(), e2eRequest(l, web), &recEmitter{})
	if err == nil || err.Error() != "Web search failed" {
		t.Fatalf("err=%v", err)
	}
	if l.callsFor("ASSEMBLE") != 0 || l.callsFor("SECTION") != 0 {
		t.Fatalf("wrote despite outage: assemble=%d section=%d", l.callsFor("ASSEMBLE"), l.callsFor("SECTION"))
	}
}

func TestPipeline_KBOutageInKBModeFailsRun(t *testing.T) {
	p := e2ePipeline()
	p.KB = &fakeKB{err: errors.New("qdrant down")}
	req := e2eRequest(newFakeLLM(e2eReplies()), nil)
	req.SourcesMode, req.KBIDs = "kb", []string{"k1"}
	_, err := p.Run(context.Background(), req, &recEmitter{})
	if err == nil || err.Error() != "Knowledge base search failed" {
		t.Fatalf("err=%v", err)
	}
}

func TestPipeline_RejectedKeysAreNamed(t *testing.T) {
	cases := []struct {
		name, mode    string
		webErr, kbErr error
		want          string
	}{
		{"web 401", "web", &websearch.StatusError{Provider: "brave", Status: 401}, nil, "Brave rejected your key"},
		{"web 403", "web", fmt.Errorf("wrapped: %w", &websearch.StatusError{Provider: "brave", Status: 403}), nil, "Brave rejected your key"},
		{"web 500 stays generic", "web", &websearch.StatusError{Provider: "brave", Status: 500}, nil, "Web search failed"},
		{"embedding rejected", "kb", nil, fmt.Errorf("embed: %w", service.ErrEmbeddingKeyRejected), "Embedding key was rejected"},
		{"both: web transport, embedding rejected", "both", errors.New("down"), service.ErrEmbeddingKeyRejected, "Embedding key was rejected"},
	}
	for _, c := range cases {
		p := e2ePipeline()
		p.KB = &fakeKB{err: c.kbErr}
		var web WebSearcher
		if c.mode != "kb" {
			web = &fakeWeb{err: c.webErr}
		}
		req := e2eRequest(newFakeLLM(e2eReplies()), web)
		req.SourcesMode = c.mode
		if c.mode != "web" {
			req.KBIDs = []string{"k1"}
		}
		_, err := p.Run(context.Background(), req, &recEmitter{})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: err=%v, want %q", c.name, err, c.want)
		}
	}
}

func TestPipeline_WebOutageWithWorkingKBCompletes(t *testing.T) {
	p := e2ePipeline()
	p.KB = &fakeKB{hits: []KBHit{{ChunkID: "c1", DocumentID: "d1", KBID: "k1", DocumentTitle: "Doc", KBName: "KB", Content: "kb evidence"}}}
	req := e2eRequest(newFakeLLM(e2eReplies()), &fakeWeb{err: errors.New("down")})
	req.SourcesMode, req.KBIDs = "both", []string{"k1"}
	if _, err := p.Run(context.Background(), req, &recEmitter{}); err != nil {
		t.Fatalf("err=%v", err)
	}
}

func TestPipeline_EmptySearchResultsAreNotAnOutage(t *testing.T) {
	_, err := e2ePipeline().Run(context.Background(), e2eRequest(newFakeLLM(e2eReplies()), &fakeWeb{results: map[string][]websearch.Result{}}), &recEmitter{})
	// Searches worked but found nothing: not "Web search failed", but no report either.
	if err == nil || err.Error() != msgNoEvidence {
		t.Fatalf("err=%v", err)
	}
}

func TestPipeline_AllSectionsFail(t *testing.T) {
	r := e2eReplies()
	delete(r, "SECTION Vaccines | Alpha")
	delete(r, "SECTION Vaccines | Beta")
	_, err := e2ePipeline().Run(context.Background(), e2eRequest(newFakeLLM(r), e2eWeb()), &recEmitter{})
	if err == nil || !strings.Contains(err.Error(), "all sections failed") {
		t.Fatalf("err=%v", err)
	}
}

func TestPipeline_OneSectionFailsKeepsPlaceholder(t *testing.T) {
	r := e2eReplies()
	delete(r, "SECTION Vaccines | Beta")
	res, err := e2ePipeline().Run(context.Background(), e2eRequest(newFakeLLM(r), e2eWeb()), &recEmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Markdown, "## Beta\n\nThis section could not be completed.\n") {
		t.Fatalf("md=%s", res.Markdown)
	}
}

func TestPipeline_AssembleFailureCompletesWithoutIntro(t *testing.T) {
	r := e2eReplies()
	delete(r, "ASSEMBLE")
	res, err := e2ePipeline().Run(context.Background(), e2eRequest(newFakeLLM(r), e2eWeb()), &recEmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Markdown, "## Conclusion") || !strings.Contains(res.Markdown, "## Alpha") {
		t.Fatalf("md=%s", res.Markdown)
	}
}

func TestPipeline_AssembleWithoutMarkerIsAllIntro(t *testing.T) {
	r := e2eReplies()
	r["ASSEMBLE"] = []string{"Only an intro."}
	res, err := e2ePipeline().Run(context.Background(), e2eRequest(newFakeLLM(r), e2eWeb()), &recEmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Markdown, "Only an intro.") || strings.Contains(res.Markdown, "## Conclusion") {
		t.Fatalf("md=%s", res.Markdown)
	}
}

func TestPipeline_CancelStopsPromptly(t *testing.T) {
	l := newFakeLLM(e2eReplies())
	l.block["NOTES"] = true
	em := &recEmitter{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := e2ePipeline().Run(ctx, e2eRequest(l, e2eWeb()), em)
		done <- err
	}()
	planned := false
	for i := 0; i < 200 && !planned; i++ {
		if _, planned = em.first(EvPlan); !planned {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if !planned {
		t.Fatal("plan event never arrived")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err=%v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Run did not return within 500ms of cancel")
	}
}

func TestPipeline_BudgetCapMarksCapped(t *testing.T) {
	web := &fakeWeb{results: map[string][]websearch.Result{
		"":   nil,
		"q0": {{Title: "A", URL: "https://a.example/x", Content: "alpha snippet"}},
	}}
	r := e2eReplies()
	r["PLAN"] = []string{`{"title":"T","sections":[{"heading":"Alpha","goal":"ga","queries":["q0"]},{"heading":"Beta","goal":"gb","queries":["q1"]}]}`}
	r["SECTION T | Alpha"] = []string{"Alpha text [1]."} // so one section has notes and text
	p := e2ePipeline()
	p.Limits.MaxLLMCalls = 3
	req := e2eRequest(newFakeLLM(r), web)
	req.Preset.GapQueries = 0
	res, err := p.Run(context.Background(), req, &recEmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Stats.Capped || res.Stats.LLMCalls != 3 {
		t.Fatalf("stats=%+v", res.Stats)
	}
	if !strings.Contains(res.Markdown, "## Alpha\n\nAlpha text [1].") {
		t.Fatalf("md=%s", res.Markdown)
	}
}

type midErrLLM struct {
	*fakeLLM
	streams int
}

func (m *midErrLLM) ChatStream(context.Context, []llm.Message, llm.Options) (<-chan llm.StreamChunk, error) {
	m.streams++
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: "Partial intro."}
	ch <- llm.StreamChunk{Error: errors.New("boom")}
	close(ch)
	return ch, nil
}

func TestAssemble_MidStreamErrorKeepsPartialNoRetry(t *testing.T) {
	m := &midErrLLM{fakeLLM: newFakeLLM(e2eReplies())}
	req := e2eRequest(m.fakeLLM, e2eWeb())
	req.LLM = m
	em := &recEmitter{}
	res, err := e2ePipeline().Run(context.Background(), req, em)
	if err != nil {
		t.Fatal(err)
	}
	if m.streams != 1 {
		t.Fatalf("ChatStream calls=%d", m.streams)
	}
	deltas := 0
	em.mu.Lock()
	for _, e := range em.events {
		if e.Type == EvDelta {
			deltas++
			if e.Data.(map[string]string)["content"] != "Partial intro." {
				t.Fatalf("delta=%v", e.Data)
			}
		}
	}
	em.mu.Unlock()
	if deltas != 1 || !strings.Contains(res.Markdown, "Partial intro.") || strings.Contains(res.Markdown, "## Conclusion") {
		t.Fatalf("deltas=%d md=%s", deltas, res.Markdown)
	}
}

func TestPipeline_UngivenSourceCitationsStripped(t *testing.T) {
	r := e2eReplies()
	r["NOTES"] = []string{`{"notes":[{"claim":"c1","sources":[1]}]}`}
	r["SECTION Vaccines | Alpha"] = []string{"Alpha [1] and [2]."}
	r["SECTION Vaccines | Beta"] = []string{"Beta [1][2]."}
	r["ASSEMBLE"] = []string{"Intro [3]\n:::conclusion\nEnd [2]"}
	em := &recEmitter{}
	res, err := e2ePipeline().Run(context.Background(), e2eRequest(newFakeLLM(r), e2eWeb()), em)
	if err != nil {
		t.Fatal(err)
	}
	em.mu.Lock()
	for _, e := range em.events {
		if e.Type == EvSectionDone {
			md := e.Data.(sectionDoneEvent).Markdown
			if strings.Contains(md, "2") || !strings.Contains(md, "[1]") {
				t.Fatalf("preview not clean: %q", md)
			}
		}
	}
	em.mu.Unlock()
	if len(res.Sources) != 1 || res.Sources[0].Title != "A" {
		t.Fatalf("sources=%+v", res.Sources)
	}
	body := res.Markdown[:strings.Index(res.Markdown, "## References")]
	if strings.Contains(body, "[2]") || strings.Contains(body, "[3]") || strings.Contains(res.Markdown, "B](") {
		t.Fatalf("md=%s", res.Markdown)
	}
}

type flakyLLM struct {
	*fakeLLM
	streams int
}

func (f *flakyLLM) ChatStream(ctx context.Context, m []llm.Message, o llm.Options) (<-chan llm.StreamChunk, error) {
	f.streams++
	if f.streams == 1 {
		return nil, errors.New("transient")
	}
	return f.fakeLLM.ChatStream(ctx, m, o)
}

func TestAssemble_RetriesWhenNothingStreamed(t *testing.T) {
	f := &flakyLLM{fakeLLM: newFakeLLM(e2eReplies())}
	req := e2eRequest(f.fakeLLM, e2eWeb())
	req.LLM = f
	res, err := e2ePipeline().Run(context.Background(), req, &recEmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if f.streams != 2 || !strings.Contains(res.Markdown, "Intro text") || !strings.Contains(res.Markdown, "Closing") {
		t.Fatalf("streams=%d md=%s", f.streams, res.Markdown)
	}
}

func TestPipeline_MultilineQueryStaysInBlockquote(t *testing.T) {
	req := e2eRequest(newFakeLLM(e2eReplies()), e2eWeb())
	req.Query = "how do\n\n  vaccines\nwork"
	res, err := e2ePipeline().Run(context.Background(), req, &recEmitter{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Markdown, "\n\n> how do vaccines work  ·  Standard · Web · 2026-12-18\n\n") {
		t.Fatalf("md=%s", res.Markdown)
	}
}
