package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
)

func TestKeepsMessage(t *testing.T) {
	const earlier = "Which team owns the parcel-proxy service?"
	for _, c := range []struct {
		message, rewrite string
		want             bool
	}{
		// Not what the user wrote.
		{"fggshggdhgdfgd", earlier, false},
		{"asdf qwerty zxcv", earlier, false},
		{"xyz", earlier, false},
		{"??", earlier, false},
		{"who salman", earlier, false},
		// Its own words, in other forms.
		{"who salman", "Who is Salman?", true},
		{"and its memory limit?", "What is the memory limit of parcel-proxy?", true},
		{"which db is it using", "Which database does parcel-proxy use?", true},
		{"memroy?", "What is the memory limit of parcel-proxy?", true},
		{"fggshggdhgdfgd", "What does fggshggdhgdfgd mean?", true},
		{"मेमोरी सीमा?", "parcel-proxy की मेमोरी सीमा क्या है?", true},
		// Only words that point back to the conversation.
		{"why?", "Why is parcel-proxy written in Kotlin?", true},
		{"yes please", earlier, true},
		{"the second one", earlier, true},
		{"tell me more", "What does parcel-proxy do?", true},
		{"and them?", earlier, true},
	} {
		if got := keepsMessage(c.message, c.rewrite); got != c.want {
			t.Errorf("keepsMessage(%q, %q) = %v, want %v", c.message, c.rewrite, got, c.want)
		}
	}
}

func TestOnlySigns(t *testing.T) {
	for text, want := range map[string]bool{"??": true, " ... ": true, "": true, "ok?": false, "👍": false, "c++": false, "7": false} {
		if onlySigns(text) != want {
			t.Errorf("onlySigns(%q) = %v", text, !want)
		}
	}
}

func TestSubject_In(t *testing.T) {
	for _, c := range []struct {
		message, question, text string
		want                    bool
	}{
		{"", "Which team owns the customs-wizard service?", "## customs-collector\nOwning team: Hornbill", false},
		{"", "Which team owns the customs-wizard service?", "customs-wizard-v2 is owned by Team Skua", false},
		{"", "Which team owns the customs-wizard service?", "Alerts of customs-wizard.", true},
		{"", "Which team owns the customs-wizard service?", "Alerts of customs-wizard.Next page", true},
		{"", "What is new in app-v1?", "app-v1.2 is out, old-app-v1 is not", false},
		{"", "Which team owns the customs-wizard service?", "**Customs-Wizard** (SVC-1)", true},
		{"", "Who manages Site ZZQ-4?", "Site ZEN-4 is managed by Aman", false},
		{"", "Who manages Site ZZQ-4?", "Site ZZQ-41 is managed by Aman", false},
		{"", "Is Site A-1 bigger than Site B-2?", "Site B-2 has 9 docks", true},
		{"who salman", "Who is Salman?", "customs-collector depends on payment-store", false},
		{"who salman", "Who is Salman?", "Salman worked on invoices", true},
		{"who is salman", "who is salman", "The team is on call", false},
		{"how long are refunds open", "how long are refunds open", "Refund requests stay open for 30 days", true},
		// The rewrite names what "it" is.
		{"who owns it?", "Who owns parcel-proxy?", "parcel-proxy (SVC-9)", true},
		{"who owns it?", "Who owns parcel-proxy?", "Team Heron owns slot-sync", false},
		// No words to go by.
		{"返金はどうすればいいですか", "返金はどうすればいいですか", "返金ポリシー", true},
		{"??", "??", "anything", true},
	} {
		if got := subjectOf(c.message, c.question).in(c.text); got != c.want {
			t.Errorf("subject of %q in %q = %v, want %v", c.question, c.text, got, c.want)
		}
	}
}

func TestSubject_LeadsTo(t *testing.T) {
	site := subjectOf("", "Which team owns the system Site X-1 uses?")
	sources := []string{"Site X-1 runs on slot-sync.", "Team Heron owns yard-hub, the largest system."}
	for query, want := range map[string]bool{
		"Which team owns slot-sync?":            true,
		"slot-sync":                             true,
		"Which team owns the system of X-1?":    false, // searched before
		"Site X-1 system":                       false,
		"Which team owns yard-hub?":             false, // named, but not by a source about Site X-1
		"Who owns zed-9?":                       false, // named nowhere
		"":                                      false,
		"Which team owns slot-sync or yard-hub": true,
	} {
		if got := site.leadsTo(query, sources); got != want {
			t.Errorf("leadsTo(%q) = %v, want %v", query, got, want)
		}
	}
	// Without names, the words count.
	travel := subjectOf("who approves travel costs", "who approves travel costs")
	if !travel.leadsTo("who is the finance lead", []string{"Travel costs are approved by the finance lead."}) || travel.leadsTo("travel costs", []string{"Travel costs are approved by the finance lead."}) {
		t.Error("a role that a source names is a lead, the question itself is not")
	}
}

func TestSubject_FollowsALookUp(t *testing.T) {
	site := subjectOf("", "Where is the team based that owns the system Site X-1 uses?")
	sources := []string{"Site X-1 runs on slot-sync.", "Team Heron owns slot-sync."}
	if site.leadsTo("Where is Team Heron based?", sources) {
		t.Fatal("nothing links Team Heron to Site X-1 yet")
	}
	site.follow("Which team owns slot-sync?")
	if !site.leadsTo("Where is Team Heron based?", sources) || site.leadsTo("Site X-1 team", sources) {
		t.Fatal("a look-up's sources lead on, but not back to the question")
	}
}

// ---------- in the chat ----------

const earlierQuestion = "Which team owns parcel-proxy?"

// followUpChat is a chat whose last answer used "old-0" and "old-1" and cites
// the first. hits are the chunks each search finds; the planner replies plan.
func followUpChat(t *testing.T, hits map[string][]string, plan string, replies ...llm.Message) (*outcomeFixture, *toolLLM, *scopeRepo) {
	t.Helper()
	old := longChunks("old")
	old[0].Content = "parcel-proxy is owned by Team Twite." + old[0].Content
	old[1].Content = "customs-collector is owned by Team Hornbill." + old[1].Content
	for _, c := range old {
		c.KnowledgeBaseID = "kb1"
	}
	f := newOutcomeFixture(t, http.StatusOK)
	repo := &partsRepo{corpus: corpus{windowRepo: windowRepo{chunks: old}}, hits: hits}
	searched := &scopeRepo{ChunkRepository: repo}
	model := &toolLLM{replies: replies, scriptedLLM: scriptedLLM{replies: []string{plan}}}
	search := searchOver(t, &fakeIndex{}, searched, http.StatusOK)
	search.config.Conversation.EnableSecondSearch = true
	search.config.Conversation.EnablePlanner = true
	search.config.Conversation.EnableRewrite = true
	f.msgs.history = []*models.Message{
		{Role: models.RoleUser, Content: earlierQuestion},
		{Role: models.RoleAssistant, Content: "Team Twite [1].", References: `[{"chunk_id":"old-0","document_id":"old"},{"chunk_id":"old-1","document_id":"old"}]`},
	}
	docs := &planDocs{docs: []*models.Document{{ID: "old", KnowledgeBaseID: "kb1", UserID: "u1", Title: "Services.md", Status: models.DocStatusReady}}}
	f.svc = NewChatService(search, nil, map[llm.Provider]llm.Client{llm.ProviderOpenAI: model}, f.msgs, f.sessions, repo, docs, namedKBs{}, nil, search.config)
	f.svc.config.Prompts.ContextTemplate = "{{.Context}}\nQuestion: {{.Question}}"
	return f, model, searched
}

func TestChat_GibberishIsNotAnsweredFromTheConversation(t *testing.T) {
	previous := map[string][]string{earlierQuestion: {"old-0", "old-1"}}
	for name, plan := range map[string]string{
		"the planner repeats the last question": `{"operation":"lookup","query":"` + earlierQuestion + `"}`,
		"in parts":                              `{"operation":"lookup","query":"` + earlierQuestion + `","searches":["` + earlierQuestion + `","Which team owns it?"]}`,
		"as a summary":                          `{"operation":"summarize","documents":["D1"],"query":"Summarize Services.md"}`,
		"the planner keeps it":                  `{"operation":"lookup","query":"fggshggdhgdfgd"}`,
		"the planner says so":                   `{"operation":"unclear","query":"fggshggdhgdfgd"}`,
		"the planner fails":                     `no idea`,
	} {
		t.Run(name, func(t *testing.T) {
			f, model, searched := followUpChat(t, previous, plan)
			model.scriptedLLM.replies = append(model.scriptedLLM.replies, earlierQuestion) // the rewrite, when planning fails
			if err := f.ask(context.Background(), "fggshggdhgdfgd"); err != nil {
				t.Fatal(err)
			}
			if len(model.answered) != 0 {
				t.Fatalf("the model wrote an answer from %q", model.answered[0])
			}
			if s := strings.Join(searched.scopes, "|"); strings.Contains(s, "parcel-proxy") {
				t.Fatalf("searched %q", s)
			}
			a := f.savedAnswer(t, "fggshggdhgdfgd")
			if strings.Contains(a.Content, "Twite") || a.References != "[]" || len(a.ToolCalls) != 0 || !strings.Contains(a.Content, "other words") {
				t.Fatalf("answered %q from %s", a.Content, a.References)
			}
		})
	}
}

func TestChat_NothingFoundIsNotAnsweredFromOldSources(t *testing.T) {
	f, model, _ := followUpChat(t, nil, `{"operation":"lookup","query":"Who is Salman?"}`)
	if err := f.ask(context.Background(), "who salman"); err != nil {
		t.Fatal(err)
	}
	if a := f.savedAnswer(t, "who salman"); len(model.answered) != 0 || a.References != "[]" || !strings.Contains(a.Content, "couldn't find anything") {
		t.Fatalf("%d model calls, saved %q with %s", len(model.answered), a.Content, a.References)
	}
}

func TestChat_OldSourcesMustBeAboutTheQuestion(t *testing.T) {
	// The question finds old-5. Of the last answer's sources only old-0, about
	// parcel-proxy, comes along.
	const q = "What does parcel-proxy cost?"
	f, _, _ := followUpChat(t, map[string][]string{q: {"old-5"}}, `{"operation":"lookup","query":"`+q+`"}`, says("9 dollars [1]."))
	f.msgs.history[1].Content = "Team Twite [1][2]."
	if err := f.ask(context.Background(), "and what does it cost?"); err != nil {
		t.Fatal(err)
	}
	refs := f.savedAnswer(t, "and what does it cost?").References
	if !strings.Contains(refs, `"old-5"`) || !strings.Contains(refs, `"old-0"`) || strings.Contains(refs, `"old-1"`) {
		t.Fatalf("sources = %s", refs)
	}
}

func TestChat_UnclearToThePlannerButKnownToTheDocuments(t *testing.T) {
	for message, answered := range map[string]bool{
		"who hornbill":         true,  // old-1 names it
		"hornbill zxcv":        false, // it does not know all of it
		"parcel hornbill team": false, // no single passage has all words
	} {
		hits := map[string][]string{message: {"old-0", "old-1"}}
		f, model, _ := followUpChat(t, hits, `{"operation":"unclear","query":"`+message+`"}`, says("A team [1]."))
		if err := f.ask(context.Background(), message); err != nil {
			t.Fatal(err)
		}
		if a := f.savedAnswer(t, message); (len(model.answered) == 1) != answered || strings.Contains(a.Content, notUnderstood) == answered {
			t.Errorf("%q: %d answers, saved %q", message, len(model.answered), a.Content)
		}
	}
}

func TestChat_MessagesNotUnderstoodAreForgotten(t *testing.T) {
	f, model, _ := followUpChat(t, nil, `{"operation":"unclear"}`, says("Twite [1]."))
	if err := f.ask(context.Background(), "zxcv"); err != nil {
		t.Fatal(err)
	}
	reply := f.savedAnswer(t, "zxcv")
	if !strings.HasPrefix(reply.Content, notUnderstood) || !strings.Contains(reply.Content, "**Handbook**") {
		t.Fatalf("reply = %q; want where it looked", reply.Content)
	}

	f.msgs.history, f.msgs.saved = append(f.msgs.history, f.msgs.saved...), nil
	model.scriptedLLM.replies = []string{`{"operation":"conversation","query":"make it shorter"}`}
	if err := f.ask(context.Background(), "make it shorter"); err != nil {
		t.Fatal(err)
	}
	if p := model.prompts[1]; strings.Contains(p, "zxcv") || !strings.Contains(p, earlierQuestion) {
		t.Fatalf("the planner's conversation = %q", p)
	}
	if a := f.savedAnswer(t, "make it shorter"); !strings.Contains(a.References, `"old-0"`) {
		t.Fatalf("sources = %s; want those of the last real answer", a.References)
	}
}

func TestChat_MessagesAboutTheConversationAreNotSearched(t *testing.T) {
	f, model, searched := followUpChat(t, nil, `{"operation":"conversation","query":"make it shorter"}`, says("Twite [1]."))
	if err := f.ask(context.Background(), "make it shorter"); err != nil {
		t.Fatal(err)
	}
	if len(searched.scopes) != 0 || len(model.answered) != 1 || len(model.opts[0].Tools) != 0 {
		t.Fatalf("searched %q, %d answers", searched.scopes, len(model.answered))
	}
	msgs := model.answered[0]
	prompt := msgs[len(msgs)-1].Content
	if !strings.HasPrefix(prompt, taskConversation) || !strings.HasSuffix(prompt, "make it shorter") || !strings.Contains(prompt, "Team Twite [1].") {
		t.Fatalf("prompt = %q; want the task, the last answer with its citation, and the message", prompt)
	}
	if strings.Contains(prompt, "is owned by") {
		t.Fatal("the source text is in the prompt: the model can add facts from it")
	}
	if a := f.savedAnswer(t, "make it shorter"); !strings.Contains(a.References, `"old-0"`) || !strings.Contains(a.References, `"old-1"`) {
		t.Fatalf("sources = %s; want those of the last answer, so its numbers stay right", a.References)
	}
}

func TestChat_ConversationWithoutSources(t *testing.T) {
	f, model, _ := followUpChat(t, nil, `{"operation":"conversation","query":"what did I ask?"}`, says("About parcel-proxy."))
	f.msgs.history = append(f.msgs.history,
		&models.Message{Role: models.RoleUser, Content: "zzz"},
		&models.Message{Role: models.RoleAssistant, Content: "I couldn't find anything about that.", References: "[]"})
	if err := f.ask(context.Background(), "what did I ask?"); err != nil {
		t.Fatal(err)
	}
	prompt := model.answered[0][len(model.answered[0])-1].Content
	if !strings.HasPrefix(prompt, taskConversation) || !strings.HasSuffix(prompt, "what did I ask?") || strings.Contains(prompt, lastAnswerNote) {
		t.Fatalf("prompt = %q; the last answer had no sources", prompt)
	}
}

func TestChat_SmallTalkIsNotPlannedOrSearched(t *testing.T) {
	f, model, searched := followUpChat(t, map[string][]string{"thanks!": {"old-3"}}, `{"operation":"unclear"}`, says("You're welcome."))
	if err := f.ask(context.Background(), "thanks!"); err != nil {
		t.Fatal(err)
	}
	if len(searched.scopes) != 0 || len(model.prompts) != 0 || f.reply.String() != "You're welcome." {
		t.Fatalf("searched %q, %d planner calls, reply %q", searched.scopes, len(model.prompts), f.reply.String())
	}
}

func TestChat_OnlySignsTakeNoModelCall(t *testing.T) {
	f, model, searched := followUpChat(t, nil, `{"operation":"lookup","query":"`+earlierQuestion+`"}`)
	if err := f.ask(context.Background(), "??"); err != nil {
		t.Fatal(err)
	}
	if len(searched.scopes) != 0 || len(model.prompts)+len(model.answered) != 0 || !strings.Contains(f.reply.String(), "didn't understand") {
		t.Fatalf("searched %q, %d model calls, reply %q", searched.scopes, len(model.prompts)+len(model.answered), f.reply.String())
	}
}

func TestPlanQuestion_ConversationNeedsOne(t *testing.T) {
	f := newPlanFixture(t, map[string][]*models.Chunk{"Kafka.pdf": chunksOf("Kafka.")}, nil, `{"operation":"conversation","query":"compare them"}`)
	pCtx := &chatPipelineContext{request: &ChatRequest{Query: "compare them", KnowledgeBaseIDs: []string{"kb1"}}, userID: "u1"}
	if plan := f.svc.planQuestion(context.Background(), pCtx); plan.Op != PlanLookup {
		t.Fatalf("plan = %+v; a first message has no conversation to go by", plan)
	}
}

func TestPlannerPrompt_ListsEveryKind(t *testing.T) {
	prompt := plannerPrompt()
	for _, k := range questionKinds() {
		if k.when == "" || !strings.Contains(prompt, `- "`+string(k.op)+`": `+k.when) {
			t.Errorf("the planner is not told about %q", k.op)
		}
		if k.gather == nil {
			t.Errorf("%q has no gather", k.op)
		}
	}
	if strings.Contains(prompt, "{{.Kinds}}") {
		t.Error("the placeholder is left in the prompt")
	}
}

// ---------- the search tool ----------

func TestTools_NotOfferedWhenNoSourceIsAboutTheQuestion(t *testing.T) {
	const q = "Which team owns the customs-wizard service?"
	hits := map[string][]string{q: {"old-1", "old-2"}}
	f, model, searched := followUpChat(t, hits, `{"operation":"lookup","query":"`+q+`"}`, says("customs-wizard is not mentioned."))
	if err := f.ask(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	prompt := model.answered[0][len(model.answered[0])-1].Content
	if len(model.opts[0].Tools) != 0 || strings.Contains(prompt, searchToolName) || offersSecondSearch(model.answered[0]) || len(searched.scopes) != 1 {
		t.Fatalf("tools %+v, searched %q", model.opts[0].Tools, searched.scopes)
	}
}

func TestTools_ASearchWithoutALeadIsRefused(t *testing.T) {
	for _, query := range []string{"Site X owner team", "Who owns zed-9?"} {
		f, model, repo := toolChat(t, looksUp(query), looksUp(ownerQuery), says("Team Heron [2]."))
		scoped := &scopeRepo{ChunkRepository: repo}
		f.svc.searchSvc.chunkRepo = scoped
		var shown []models.ToolCall
		bus := event.NewEventBus()
		bus.On(event.EventToolCall, func(_ context.Context, e event.Event) error {
			shown = append(shown, e.Data.(models.ToolCall))
			return nil
		})
		req := &ChatRequest{SessionID: "s1", Query: siteQuestion, KnowledgeBaseIDs: []string{"kb1"}, Provider: "openai"}
		if err := f.svc.StreamChat(context.Background(), req, "u1", bus); err != nil {
			t.Fatal(err)
		}
		if r := results(model.answered[1]); len(r) != 1 || !strings.Contains(r[0], "Not searched") {
			t.Fatalf("%q: results = %q", query, r)
		}
		if len(scoped.scopes) != 2 { // the first search and ownerQuery
			t.Fatalf("%q: searched %q", query, scoped.scopes)
		}
		if a := f.savedAnswer(t, siteQuestion); len(a.ToolCalls) != 1 || len(shown) != 1 || a.ToolCalls[0].Input != ownerQuery {
			t.Fatalf("%q: saved %+v, shown %+v; want only the search that ran", query, a.ToolCalls, shown)
		}
		if model.opts[2].ToolChoice != llm.ToolChoiceNone {
			t.Fatalf("%q: a refused call must count, or the model can ask forever", query)
		}
	}
}
