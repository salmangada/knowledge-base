package deepresearch

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

var standardPreset = config.DeepResearchPreset{
	Sections: 5, QueriesPerSection: 3, WebResultsPerQuery: 5, KBResultsPerQuery: 6,
	PagesPerSection: 6, PassagesPerSection: 14, GapQueries: 2, WordsPerSection: 400,
}

func testPipeline() *Pipeline {
	return &Pipeline{
		Prompts: config.PromptsConfig{
			DRPlan:     "PLAN {{.Question}} | {{.Scout}} | {{.Sections}} {{.Queries}} {{.Today}}",
			DRNotes:    "NOTES {{.Goal}}\n{{.Passages}}",
			DRGap:      "GAP {{.Goal}} max={{.MaxQueries}}\n{{.Notes}}",
			DRAssemble: "ASSEMBLE {{.Title}} | {{.Question}}\n{{.Outline}}\n{{.Sections}}",
			DRSection:  "SECTION {{.Title}} | {{.Heading}} | {{.Goal}} | {{.Words}}\n{{.Outline}}\n{{.Notes}}",
		},
		Limits: config.DeepResearchConfig{MaxLLMCalls: 60, MaxWebSearches: 70, MaxKBSearches: 150, MaxPages: 70, MaxConcurrentFetches: 6, MaxConcurrentSections: 3},
	}
}

func testState(l *fakeLLM, em Emitter, mode string, web WebSearcher) *runState {
	p := testPipeline()
	req := Request{Query: "how do vaccines work", Preset: standardPreset, SourcesMode: mode, KBIDs: []string{"k1"}, Web: web, LLM: l}
	return newRunState(req, em, p.Limits)
}

func TestParseOutline_TrimsToPreset(t *testing.T) {
	var secs []map[string]any
	for i := 0; i < 9; i++ {
		h := fmt.Sprintf("H%d", i)
		if i == 1 {
			h = "  "
		}
		secs = append(secs, map[string]any{"heading": h, "goal": "g", "queries": []string{"a", "b", "c", "d", "e", "f"}})
	}
	raw, _ := json.Marshal(map[string]any{"title": "T", "sections": secs})
	o, err := parseOutline(string(raw), standardPreset)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Sections) != 5 {
		t.Fatalf("sections=%d", len(o.Sections))
	}
	for _, s := range o.Sections {
		if len(s.Queries) != 3 || strings.TrimSpace(s.Heading) == "" {
			t.Fatalf("bad section %+v", s)
		}
	}
	if o.Sections[1].Heading != "H2" {
		t.Fatalf("empty heading not dropped: %+v", o.Sections[1])
	}
}

func TestParseOutline_FallbackOnGarbage(t *testing.T) {
	if _, err := parseOutline("no json here", standardPreset); err == nil {
		t.Fatal("expected error")
	}
}

func TestPlan_RetriesOnceThenFallsBack(t *testing.T) {
	l := newFakeLLM(map[string][]string{"PLAN": {"garbage", "still garbage"}})
	em := &recEmitter{}
	p := testPipeline()
	st := testState(l, em, "kb", nil)
	o, err := p.plan(context.Background(), st, "scout")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(o, fallbackOutline(st.req.Query)) {
		t.Fatalf("outline=%+v", o)
	}
	if l.totalCalls() != 2 {
		t.Fatalf("calls=%d", l.totalCalls())
	}
}

func TestPlan_EmitsPlanEvent(t *testing.T) {
	l := newFakeLLM(map[string][]string{"PLAN": {`{"title":"T","sections":[{"heading":"A","goal":"ga","queries":["q"]},{"heading":"B","goal":"gb","queries":["q"]}]}`}})
	em := &recEmitter{}
	p := testPipeline()
	st := testState(l, em, "kb", nil)
	if _, err := p.plan(context.Background(), st, "scout"); err != nil {
		t.Fatal(err)
	}
	d, ok := em.first(EvPlan)
	if !ok {
		t.Fatal("no plan event")
	}
	ev := d.(planEvent)
	want := planEvent{Title: "T", Sections: []planSection{{0, "A", "ga"}, {1, "B", "gb"}}}
	if !reflect.DeepEqual(ev, want) {
		t.Fatalf("got %+v", ev)
	}
}

func TestScout_KBOnlyDoesNotCallWeb(t *testing.T) {
	kb := &fakeKB{hits: []KBHit{{DocumentTitle: "Doc", Content: "text"}}}
	p := testPipeline()
	p.KB = kb
	st := testState(newFakeLLM(nil), &recEmitter{}, "kb", nil)
	out := p.scout(context.Background(), st)
	if kb.calls != 1 || kb.topKs[0] != 5 {
		t.Fatalf("kb calls=%d topKs=%v", kb.calls, kb.topKs)
	}
	if !strings.Contains(out, "Doc") {
		t.Fatalf("scout=%q", out)
	}
}

func TestScout_WebThenPlan(t *testing.T) {
	web := &fakeWeb{results: map[string][]websearch.Result{"": {{Title: "W", URL: "http://x", Content: "c"}}}}
	l := newFakeLLM(map[string][]string{"PLAN": {`{"title":"T","sections":[{"heading":"A","goal":"g","queries":["q"]}]}`}})
	p := testPipeline()
	em := &recEmitter{}
	st := testState(l, em, "web", web)
	res, err := p.plan(context.Background(), st, p.scout(context.Background(), st))
	if err != nil {
		t.Fatal(err)
	}
	if res.Title != "T" || len(res.Sections) != 1 || len(web.queries) != 1 {
		t.Fatalf("res=%+v queries=%v", res, web.queries)
	}
	if got := em.types(); len(got) != 1 || got[0] != EvPlan {
		t.Fatalf("events=%v", got)
	}
}
