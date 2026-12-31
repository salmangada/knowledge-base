package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// toolLLM is a model with tool support. It streams one reply per request and
// records the requests.
type toolLLM struct {
	scriptedLLM
	replies []llm.Message
	opts    []llm.Options
	refuse  error // the answer to requests with tools
}

func (f *toolLLM) SupportsTools() bool { return true }

func (f *toolLLM) ChatStream(_ context.Context, msgs []llm.Message, opts llm.Options) (<-chan llm.StreamChunk, error) {
	f.answered, f.opts = append(f.answered, slices.Clone(msgs)), append(f.opts, opts)
	if f.refuse != nil && len(opts.Tools) > 0 {
		return nil, f.refuse
	}
	if len(f.replies) == 0 {
		return nil, errors.New("one call too many")
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	ch := make(chan llm.StreamChunk, 3)
	if r.Content != "" {
		ch <- llm.StreamChunk{Content: r.Content}
	}
	if len(r.ToolCalls) > 0 {
		ch <- llm.StreamChunk{ToolCalls: r.ToolCalls, ProviderData: []byte(`"thoughts"`)}
	}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

// looksUp is a reply that searches for each query.
func looksUp(queries ...string) llm.Message {
	var m llm.Message
	for i, q := range queries {
		m.ToolCalls = append(m.ToolCalls, llm.ToolCall{ID: fmt.Sprintf("c%d", i+1), Name: searchToolName, Arguments: fmt.Sprintf(`{"query":%q}`, q)})
	}
	return m
}

func says(text string) llm.Message { return llm.Message{Content: text} }

// toolChat is secondSearchChat with a model that supports tools.
func toolChat(t *testing.T, replies ...llm.Message) (*outcomeFixture, *toolLLM, *partsRepo) {
	f, _, repo := secondSearchChat(t)
	model := &toolLLM{replies: replies}
	f.svc.llmClients = map[llm.Provider]llm.Client{llm.ProviderOpenAI: model}
	return f, model, repo
}

// results returns the tool results in a request.
func results(msgs []llm.Message) []string {
	var out []string
	for _, m := range msgs {
		if m.Role == "tool" {
			out = append(out, m.Content)
		}
	}
	return out
}

func TestTools_TheModelLooksUpTheMissingFact(t *testing.T) {
	f, model, _ := toolChat(t, looksUp(ownerQuery), says("Team Heron [2]."))
	if err := f.ask(context.Background(), siteQuestion); err != nil {
		t.Fatal(err)
	}
	if len(model.answered) != 2 {
		t.Fatalf("%d model calls, want 2", len(model.answered))
	}
	first, second := model.answered[0], model.answered[1]
	if len(model.opts[0].Tools) != 1 || model.opts[0].Tools[0].Name != searchToolName || model.opts[0].ToolChoice != llm.ToolChoiceAuto {
		t.Fatalf("tools on offer = %+v", model.opts[0])
	}
	question := first[len(first)-1].Content
	if offersSecondSearch(first) || !strings.Contains(question, "you must call "+searchToolName) {
		t.Fatalf("the question ends with %q", question[len(question)-300:])
	}

	call, result := second[len(second)-2], second[len(second)-1]
	if call.Role != "assistant" || len(call.ToolCalls) != 1 || string(call.ProviderData) != `"thoughts"` {
		t.Fatalf("the call went back as %+v", call)
	}
	if result.Role != "tool" || result.ToolCallID != "c1" || !strings.Contains(result.Content, "Source [2] · Services.md") || !strings.Contains(result.Content, "Team Heron owns slot-sync.") {
		t.Fatalf("result = %+v", result)
	}
	if strings.Contains(result.Content, "Site X runs on") {
		t.Fatal("the result repeats a passage the model already has")
	}

	a := f.savedAnswer(t, siteQuestion)
	if f.reply.String() != "Team Heron [2]." || a.Content != "Team Heron [2]." {
		t.Fatalf("shown %q, saved %q", f.reply.String(), a.Content)
	}
	if site, owner := strings.Index(a.References, `"site-0"`), strings.Index(a.References, `"owner-0"`); site < 0 || owner < site {
		t.Fatalf("saved sources = %s", a.References)
	}
}

func TestTools_AnswersWithoutACallTakeOneRequest(t *testing.T) {
	f, model, _ := toolChat(t, says("Slot-sync [1]."))
	if err := f.ask(context.Background(), siteQuestion); err != nil {
		t.Fatal(err)
	}
	if len(model.answered) != 1 || f.reply.String() != "Slot-sync [1]." {
		t.Fatalf("%d requests, shown %q", len(model.answered), f.reply.String())
	}
}

func TestTools_TextBeforeACallIsTakenBack(t *testing.T) {
	draft := looksUp(ownerQuery)
	draft.Content = "The owner is not stated."
	f, model, _ := toolChat(t, draft, says("Team Heron [2]."))
	bus := event.NewEventBus()
	var shown string
	var steps []string
	sources := 0
	bus.On(event.EventChatStream, func(_ context.Context, e event.Event) error {
		d := e.Data.(event.StreamData)
		if d.Reset {
			shown = ""
		}
		shown += d.Content
		return nil
	})
	bus.On(event.EventThinking, func(_ context.Context, e event.Event) error {
		steps = append(steps, e.Data.(event.StreamData).Content)
		return nil
	})
	bus.On(event.EventReferences, func(_ context.Context, e event.Event) error {
		sources = len(e.Data.(event.ReferenceData).References)
		return nil
	})
	req := &ChatRequest{SessionID: "s1", Query: siteQuestion, KnowledgeBaseIDs: []string{"kb1"}, Provider: "openai"}
	if err := f.svc.StreamChat(context.Background(), req, "u1", bus); err != nil {
		t.Fatal(err)
	}
	if a := f.savedAnswer(t, siteQuestion); shown != "Team Heron [2]." || a.Content != shown {
		t.Fatalf("shown %q, saved %q", shown, a.Content)
	}
	if i := slices.Index(steps, "Looking up: "+ownerQuery); i < 0 || steps[len(steps)-1] != "Writing the answer" {
		t.Errorf("steps = %q", steps)
	}
	if sources != 2 {
		t.Errorf("the user sees %d sources, want 2", sources)
	}
	if r := results(model.answered[1]); !strings.Contains(r[0], "not shown to the user") {
		t.Errorf("the model is not told that its draft is gone: %q", r[0])
	}
}

func TestTools_AtMostTwoCalls(t *testing.T) {
	t.Run("one after the other", func(t *testing.T) {
		f, model, _ := toolChat(t, looksUp("slot-sync a"), looksUp("slot-sync b"), says("Not stated."))
		if err := f.ask(context.Background(), siteQuestion); err != nil {
			t.Fatal(err)
		}
		if model.opts[1].ToolChoice != llm.ToolChoiceAuto || model.opts[2].ToolChoice != llm.ToolChoiceNone || len(model.opts[2].Tools) == 0 {
			t.Fatalf("choices = %q, %q", model.opts[1].ToolChoice, model.opts[2].ToolChoice)
		}
	})
	t.Run("all at once", func(t *testing.T) {
		f, model, _ := toolChat(t, looksUp("slot-sync a", "slot-sync b", ownerQuery), says("Not stated."))
		if err := f.ask(context.Background(), siteQuestion); err != nil {
			t.Fatal(err)
		}
		if r := results(model.answered[1]); len(r) != 3 || !strings.Contains(r[2], "No more") || strings.Contains(r[2], "Heron") {
			t.Fatalf("results = %q", r)
		}
	})
	t.Run("a model that does not stop", func(t *testing.T) {
		f, model, _ := toolChat(t, looksUp("slot-sync a"), looksUp("slot-sync b"), looksUp("slot-sync c"), looksUp("slot-sync d"))
		if err := f.ask(context.Background(), siteQuestion); err == nil || len(model.answered) != 3 {
			t.Fatalf("err = %v after %d requests, want an error instead of an empty answer", err, len(model.answered))
		}
	})
}

func TestTools_TheModelIsToldWhatWentWrong(t *testing.T) {
	call := func(name, args string) llm.Message {
		return llm.Message{ToolCalls: []llm.ToolCall{{ID: "c1", Name: name, Arguments: args}}}
	}
	for name, c := range map[string]struct {
		call llm.Message
		want string
	}{
		"the search fails": {looksUp("slot-sync down"), "failed"},
		"nothing found":    {looksUp("slot-sync manual"), "Nothing new"},
		"known already":    {looksUp("What runs on slot-sync?"), "[1]"},
		"no query":         {call(searchToolName, `{}`), "query"},
		"not JSON":         {call(searchToolName, `{"query":`), "query"},
		"another tool":     {call("delete_everything", `{}`), "no tool"},
	} {
		t.Run(name, func(t *testing.T) {
			f, model, repo := toolChat(t, c.call, says("Not stated."))
			repo.failed["slot-sync down"] = true
			repo.hits["What runs on slot-sync?"] = repo.hits[siteQuestion]
			if err := f.ask(context.Background(), siteQuestion); err != nil {
				t.Fatal(err)
			}
			if r := results(model.answered[1]); len(r) != 1 || !strings.Contains(r[0], c.want) {
				t.Fatalf("results = %q, want %q", r, c.want)
			}
			if a := f.savedAnswer(t, siteQuestion); a.Content != "Not stated." || strings.Count(a.References, `"chunk_id"`) != 1 {
				t.Fatalf("saved %q with %s", a.Content, a.References)
			}
		})
	}
}

func TestTools_AModelThatRefusesThemGetsTheCheckLine(t *testing.T) {
	f, model, _ := toolChat(t, says(ownerMissing), says("Team Heron [2]."))
	model.refuse = &llm.StatusError{Status: 400, Message: "this model does not support tools"}
	if err := f.ask(context.Background(), siteQuestion); err != nil {
		t.Fatal(err)
	}
	if len(model.answered) != 3 || len(model.opts[1].Tools) != 0 || !offersSecondSearch(model.answered[1]) || strings.Contains(model.answered[1][1].Content, searchToolName) {
		t.Fatalf("%d requests; want the check line in the second, without tools", len(model.answered))
	}
	if f.reply.String() != "Team Heron [2]." {
		t.Fatalf("shown %q", f.reply.String())
	}
}

func TestTools_OtherErrorsAreNotTriedAgain(t *testing.T) {
	f, model, _ := toolChat(t)
	model.refuse = &llm.StatusError{Status: 429, Message: "no credits remaining"}
	if err := f.ask(context.Background(), siteQuestion); err == nil || !strings.Contains(err.Error(), "no credits") || len(model.answered) != 1 {
		t.Fatalf("err = %v after %d requests", err, len(model.answered))
	}
}

func TestTools_SwitchedOff(t *testing.T) {
	f, model, _ := toolChat(t, says("Slot-sync [1]."))
	f.svc.config.Conversation.EnableSecondSearch = false
	if err := f.ask(context.Background(), siteQuestion); err != nil {
		t.Fatal(err)
	}
	if len(model.opts[0].Tools) != 0 || strings.Contains(model.answered[0][1].Content, searchToolName) {
		t.Fatalf("offered %+v", model.opts[0].Tools)
	}
}

// scopeRepo records the scope of every keyword search.
type scopeRepo struct {
	repository.ChunkRepository
	scopes []string
}

func (r *scopeRepo) FullTextSearch(ctx context.Context, q string, kbs, docs []string, topK int) ([]repository.FullTextResult, error) {
	r.scopes = append(r.scopes, fmt.Sprint(q, kbs, docs))
	return r.ChunkRepository.FullTextSearch(ctx, q, kbs, docs, topK)
}

func TestTools_SearchStaysInTheChatsScope(t *testing.T) {
	f, _, repo := toolChat(t, looksUp(ownerQuery), says("Team Heron [2]."))
	scoped := &scopeRepo{ChunkRepository: repo}
	f.svc.searchSvc.chunkRepo = scoped
	req := &ChatRequest{SessionID: "s1", Query: siteQuestion, KnowledgeBaseIDs: []string{"kb1"}, DocumentIDs: []string{"site", "owner"}, Provider: "openai"}
	if err := f.svc.StreamChat(context.Background(), req, "u1", event.NewEventBus()); err != nil {
		t.Fatal(err)
	}
	if want := ownerQuery + " [kb1] [site owner]"; !slices.Contains(scoped.scopes, fmt.Sprint(ownerQuery, []string{"kb1"}, []string{"site", "owner"})) {
		t.Fatalf("searched %q, want %q", scoped.scopes, want)
	}
}

func TestTools_StoppedWhileLookingUp(t *testing.T) {
	f, model, _ := toolChat(t, looksUp(ownerQuery), says("Team Heron [2]."))
	ctx, stop := context.WithCancel(context.Background())
	bus := event.NewEventBus()
	bus.On(event.EventThinking, func(_ context.Context, e event.Event) error {
		if strings.HasPrefix(e.Data.(event.StreamData).Content, "Looking up") {
			stop()
		}
		return nil
	})
	req := &ChatRequest{SessionID: "s1", Query: siteQuestion, KnowledgeBaseIDs: []string{"kb1"}, Provider: "openai"}
	if err := f.svc.StreamChat(ctx, req, "u1", bus); !errors.Is(err, context.Canceled) || len(model.answered) != 1 {
		t.Fatalf("err = %v after %d requests", err, len(model.answered))
	}
}

// The whole way, with a real client and a server that speaks its protocol.
func TestTools_OverTheWire(t *testing.T) {
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, string(body))
		w.Header().Set("Content-Type", "text/event-stream")
		delta := `{"content":"Team Heron [2]."}`
		if len(requests) == 1 {
			delta = fmt.Sprintf(`{"reasoning_content":"Who owns it?","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":%q,"arguments":"{\"query\":\"%s\"}"}}]}`, searchToolName, ownerQuery)
		}
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":%s}]}\n\ndata: [DONE]\n\n", delta)
	}))
	defer srv.Close()
	f, _, _ := secondSearchChat(t)
	f.svc.llmClients = map[llm.Provider]llm.Client{llm.ProviderDeepSeek: llm.NewDeepSeekClient("key", srv.URL, "")}
	req := &ChatRequest{SessionID: "s1", Query: siteQuestion, KnowledgeBaseIDs: []string{"kb1"}, Provider: "deepseek"}
	if err := f.svc.StreamChat(context.Background(), req, "u1", event.NewEventBus()); err != nil {
		t.Fatal(err)
	}
	if a := f.savedAnswer(t, siteQuestion); a.Content != "Team Heron [2]." || len(requests) != 2 {
		t.Fatalf("saved %q after %d requests", a.Content, len(requests))
	}
	for _, part := range []string{`"tool_call_id":"call_1"`, "Team Heron owns slot-sync.", `"reasoning_content":"Who owns it?"`} {
		if !strings.Contains(requests[1], part) {
			t.Errorf("the second request lacks %s", part)
		}
	}
}

func TestNewHits(t *testing.T) {
	hit := func(id, doc, text string) *vectorstore.SearchResult {
		return &vectorstore.SearchResult{ChunkID: id, DocumentID: doc, Content: text}
	}
	whole := hit("w0", "whole", "a short document")
	whole.MatchType = matchDocument
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{
		hit("a1", "a", "row one, row two"), // a passage of two chunks, without its repeated header
		whole,
	}}

	fresh, known := pCtx.newHits([]*vectorstore.SearchResult{
		hit("w5", "whole", "Header: text the whole document spells differently"),
		hit("a1", "a", "Header: row one"),
		hit("a2", "a", "row two"),
		hit("b1", "b", "news"),
	})
	if !slices.Equal(ids(fresh), []string{"b1"}) || known != "[2], [1]" {
		t.Fatalf("new = %v, known = %q", ids(fresh), known)
	}

	var many []*vectorstore.SearchResult
	for i := range 20 {
		many = append(many, hit(fmt.Sprint("m", i), "m", fmt.Sprint("text ", i, ".")))
	}
	if fresh, _ := pCtx.newHits(many); len(fresh) != maxLookUpHits {
		t.Fatalf("%d new hits, want %d", len(fresh), maxLookUpHits)
	}
}

func TestTools_TheSameCallTwiceEndsTheSearching(t *testing.T) {
	f, model, repo := toolChat(t, looksUp("Who owns slot-sync?"), looksUp("who owns  Slot-Sync"), says("Not stated."))
	scoped := &scopeRepo{ChunkRepository: repo}
	f.svc.searchSvc.chunkRepo = scoped
	if err := f.ask(context.Background(), siteQuestion); err != nil {
		t.Fatal(err)
	}
	if len(scoped.scopes) != 2 { // the first search and one look-up
		t.Fatalf("searched %q", scoped.scopes)
	}
	if r := results(model.answered[2]); !strings.Contains(r[1], "already") || model.opts[2].ToolChoice != llm.ToolChoiceNone {
		t.Fatalf("results = %q, then choice %q; want the model to answer", r, model.opts[2].ToolChoice)
	}
	if a := f.savedAnswer(t, siteQuestion); len(a.ToolCalls) != 1 {
		t.Fatalf("saved calls = %+v, want only the one that ran", a.ToolCalls)
	}
}

func TestTools_CallsAreSavedAndShown(t *testing.T) {
	var shown []models.ToolCall
	bus := event.NewEventBus()
	bus.On(event.EventToolCall, func(_ context.Context, e event.Event) error {
		shown = append(shown, e.Data.(models.ToolCall))
		return nil
	})
	req := func() *ChatRequest {
		return &ChatRequest{SessionID: "s1", Query: siteQuestion, KnowledgeBaseIDs: []string{"kb1"}, Provider: "openai"}
	}
	calls := models.ToolCalls{{Tool: searchToolName, Input: "slot-sync"}, {Tool: searchToolName, Input: ownerQuery}}

	f, _, _ := toolChat(t, looksUp("slot-sync"), looksUp(ownerQuery), says("Team Heron [2]."))
	if err := f.svc.StreamChat(context.Background(), req(), "u1", bus); err != nil {
		t.Fatal(err)
	}
	if a := f.savedAnswer(t, siteQuestion); !slices.Equal(a.ToolCalls, calls) || !slices.Equal(shown, calls) {
		t.Fatalf("saved %+v, shown %+v", a.ToolCalls, shown)
	}
	if q := f.msgs.saved[0]; q.ToolCalls != nil {
		t.Fatalf("the question has calls: %+v", q.ToolCalls)
	}

	// No calls is an empty list: unlike nil, it says that none were made.
	f, _, _ = toolChat(t, says("Slot-sync [1]."))
	if err := f.svc.StreamChat(context.Background(), req(), "u1", event.NewEventBus()); err != nil {
		t.Fatal(err)
	}
	if a := f.savedAnswer(t, siteQuestion); a.ToolCalls == nil || len(a.ToolCalls) != 0 {
		t.Fatalf("saved %#v, want an empty list", a.ToolCalls)
	}

	// The check line's search counts as well.
	f, _, _ = secondSearchChat(t, []string{ownerMissing + "\n"}, []string{"Team Heron [2]."})
	if err := f.svc.StreamChat(context.Background(), req(), "u1", event.NewEventBus()); err != nil {
		t.Fatal(err)
	}
	if a := f.savedAnswer(t, siteQuestion); !slices.Equal(a.ToolCalls, calls[1:]) {
		t.Fatalf("saved %+v for a check line", a.ToolCalls)
	}
}
