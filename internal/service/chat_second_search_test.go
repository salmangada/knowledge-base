package service

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// turnsLLM streams one reply per call, in the pieces given.
type turnsLLM struct {
	scriptedLLM
	turns [][]string
}

func (f *turnsLLM) ChatStream(_ context.Context, msgs []llm.Message, _ llm.Options) (<-chan llm.StreamChunk, error) {
	if len(f.answered) >= len(f.turns) {
		return nil, errors.New("one call too many")
	}
	pieces := f.turns[len(f.answered)]
	f.answered = append(f.answered, msgs)
	ch := make(chan llm.StreamChunk, len(pieces)+1)
	for _, p := range pieces {
		ch <- llm.StreamChunk{Content: p}
	}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

const (
	siteQuestion = "Which team owns the system Site X uses?"
	ownerQuery   = "Which team owns slot-sync?"
	ownerMissing = ":::check Site X runs on slot-sync -> " + ownerQuery + " | not stated"
)

// secondSearchChat is a chat over a site guide and a service handbook: the
// question finds only the site, ownerQuery only the owner.
func secondSearchChat(t *testing.T, turns ...[]string) (*outcomeFixture, *turnsLLM, *partsRepo) {
	site, owner := longChunks("site"), longChunks("owner")
	site[0].Content = "Site X runs on slot-sync.\n" + site[0].Content
	owner[0].Content = "Team Heron owns slot-sync.\n" + owner[0].Content
	f := newOutcomeFixture(t, http.StatusOK)
	repo := &partsRepo{
		corpus: corpus{windowRepo: windowRepo{chunks: slices.Concat(site, owner)}},
		hits:   map[string][]string{siteQuestion: {site[0].ID}, ownerQuery: {owner[0].ID}},
		failed: map[string]bool{},
	}
	model := &turnsLLM{turns: turns}
	search := searchOver(t, &fakeIndex{}, repo, http.StatusOK)
	search.config.Conversation.EnableSecondSearch = true
	docs := &planDocs{docs: []*models.Document{
		{ID: "site", KnowledgeBaseID: "kb1", UserID: "u1", Title: "Sites.pdf", Status: models.DocStatusReady},
		{ID: "owner", KnowledgeBaseID: "kb1", UserID: "u1", Title: "Services.md", Status: models.DocStatusReady},
	}}
	f.svc = NewChatService(search, nil, map[llm.Provider]llm.Client{llm.ProviderOpenAI: model},
		f.msgs, f.sessions, repo, docs, namedKBs{}, nil, search.config)
	f.svc.config.Prompts.ContextTemplate = "{{.Context}}\nQuestion: {{.Question}}"
	return f, model, repo
}

func offersSecondSearch(msgs []llm.Message) bool {
	return strings.Contains(msgs[len(msgs)-1].Content, checkMarker)
}

func TestSecondSearch_FindsTheFactTheFirstOneNamed(t *testing.T) {
	for name, first := range map[string][]string{
		"one piece":    {ownerMissing},
		"no arrow":     {":::check " + ownerQuery + " | not stated"},
		"many pieces":  {"\n", ":", "::ch", "eck Which team ", "owns slot-sync? | not", " stated", "\nTeam", " Unknown owns it."},
		"bold, quoted": {"**:::check \"" + ownerQuery + "\" | Not stated**\nI do not know."},
		"written last": {"The owner is not ", "stated.\n", "\n::", ownerMissing[2:]},
	} {
		t.Run(name, func(t *testing.T) {
			f, model, _ := secondSearchChat(t, first, []string{"Team ", "Heron [2]."})
			if err := f.ask(context.Background(), siteQuestion); err != nil {
				t.Fatal(err)
			}
			if len(model.answered) != 2 || !offersSecondSearch(model.answered[0]) || offersSecondSearch(model.answered[1]) {
				t.Fatalf("%d calls; want the offer in the first of two only", len(model.answered))
			}
			prompt := model.answered[1][len(model.answered[1])-1].Content
			if !strings.Contains(prompt, "Site X runs on slot-sync.") || !strings.Contains(prompt, "Team Heron owns slot-sync.") {
				t.Fatal("the second call lacks one of the two passages")
			}
			a := f.savedAnswer(t, siteQuestion)
			if f.reply.String() != "Team Heron [2]." || a.Content != "Team Heron [2]." {
				t.Fatalf("shown %q, saved %q", f.reply.String(), a.Content)
			}
			if !strings.Contains(a.References, `"site-0"`) || !strings.Contains(a.References, `"owner-0"`) {
				t.Fatalf("saved sources = %s", a.References)
			}
		})
	}
}

func TestSecondSearch_OrdinaryAnswersTakeOneCall(t *testing.T) {
	for _, c := range []struct {
		pieces []string
		want   string
	}{
		{[]string{"Slot", "-sync [1]."}, "Slot-sync [1]."},
		{[]string{":", ")"}, ":)"},
		{[]string{":"}, ":"},
		{[]string{":::", "followups\n- More?"}, ":::followups\n- More?"},
		{[]string{"See [1].\n:::check is a command."}, "See [1].\n:::check is a command."},
		{[]string{"Slot-sync [1].\n", ":::che", "ck Site X runs on slot-sync -> What does it run on? | stated"}, "Slot-sync [1].\n"},
		{[]string{"Slot-sync [1].\n:::check What does it run on? | stated\n", ":::followups\n- More?"}, "Slot-sync [1].\n:::followups\n- More?"},
		{[]string{":::check Site X runs on slot-sync -> What does it run on? | stated", "\n\nSlot-sync", " [1]."}, "Slot-sync [1]."},
		{[]string{":::check Site X is a hub -> Who manages Site X? | not stated\nThat is ", "not stated."}, "That is not stated."},
		{[]string{":::check Which team owns Zed-9? | not stated\nNot stated."}, "Not stated."}, // a name the sources do not have
	} {
		f, model, _ := secondSearchChat(t, c.pieces)
		if err := f.ask(context.Background(), siteQuestion); err != nil {
			t.Fatal(err)
		}
		if len(model.answered) != 1 || f.reply.String() != c.want {
			t.Fatalf("%q: %d calls, shown %q", c.pieces, len(model.answered), f.reply.String())
		}
	}
}

func TestSecondSearch_WhenItFailsTheChatStillAnswers(t *testing.T) {
	f, model, repo := secondSearchChat(t, []string{ownerMissing + "\n"}, []string{"The owner is not stated."})
	repo.failed[ownerQuery] = true
	if err := f.ask(context.Background(), siteQuestion); err != nil {
		t.Fatal(err)
	}
	if len(model.answered) != 2 || f.reply.String() != "The owner is not stated." {
		t.Fatalf("%d calls, shown %q", len(model.answered), f.reply.String())
	}
}

func TestSecondSearch_OfferedOnlyForLookups(t *testing.T) {
	f, _, _ := secondSearchChat(t)
	lookup := func() *chatPipelineContext {
		return &chatPipelineContext{
			kbType: "general", plan: &QueryPlan{Op: PlanLookup},
			request:       &ChatRequest{Query: siteQuestion, KnowledgeBaseIDs: []string{"kb1"}},
			rerankResults: []*vectorstore.SearchResult{{Content: "Site X runs on slot-sync."}},
		}
	}
	if !f.svc.offerSecondSearch(lookup()) {
		t.Fatal("not offered for a lookup")
	}
	for name, change := range map[string]func(*chatPipelineContext){
		"summary":        func(p *chatPipelineContext) { p.plan.Op = PlanSummarize },
		"no plan":        func(p *chatPipelineContext) { p.plan = nil },
		"no knowledge":   func(p *chatPipelineContext) { p.request.KnowledgeBaseIDs = nil },
		"nothing found":  func(p *chatPipelineContext) { p.rerankResults = nil },
		"resumes":        func(p *chatPipelineContext) { p.kbType = "resume" },
		"another name":   func(p *chatPipelineContext) { p.request.Query = "Who owns slot-sync-v2?" },
		"already did it": func(p *chatPipelineContext) { p.secondSearch = "x" },
		"switched off":   func(*chatPipelineContext) { f.svc.config.Conversation.EnableSecondSearch = false },
	} {
		p := lookup()
		change(p)
		if f.svc.offerSecondSearch(p) {
			t.Errorf("offered for: %s", name)
		}
		f.svc.config.Conversation.EnableSecondSearch = true
	}
}

func TestSecondSearch_ShowsTheStepAndDoesNotWaitForTheRest(t *testing.T) {
	long := append([]string{ownerMissing + "\n"}, slices.Repeat([]string{"more "}, 200)...)
	f, _, _ := secondSearchChat(t, long, []string{"Team Heron [2]."})
	bus := event.NewEventBus()
	var steps []string
	bus.On(event.EventThinking, func(_ context.Context, e event.Event) error {
		steps = append(steps, e.Data.(event.StreamData).Content)
		return nil
	})
	req := &ChatRequest{SessionID: "s1", Query: siteQuestion, KnowledgeBaseIDs: []string{"kb1"}, Provider: "openai"}
	if err := f.svc.StreamChat(context.Background(), req, "u1", bus); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(steps, "Looking up: "+ownerQuery) {
		t.Fatalf("steps shown = %q", steps)
	}
}
