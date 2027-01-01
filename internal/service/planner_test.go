package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// ---------- resolvePlan: the rules ----------

func catalogOf(titles ...string) []catalogDoc {
	var out []catalogDoc
	for i, t := range titles {
		out = append(out, catalogDoc{ID: fmt.Sprintf("id-%d", i+1), Title: t, Chunks: 3})
	}
	return out
}

func TestResolvePlan(t *testing.T) {
	three := catalogOf("Kafka.pdf", "Redis.md", "Guide.docx")
	withSelected := func(c []catalogDoc, i int) []catalogDoc {
		out := append([]catalogDoc(nil), c...)
		out[i].Selected = true
		return out
	}
	withCited := func(c []catalogDoc, idx ...int) []catalogDoc {
		out := append([]catalogDoc(nil), c...)
		for _, i := range idx {
			out[i].Cited = true
		}
		return out
	}

	cases := []struct {
		name    string
		reply   plannerReply
		catalog []catalogDoc
		wantOp  PlanOp
		wantIDs []string
	}{
		{"lookup over the whole KB", plannerReply{Operation: "lookup"}, three, PlanLookup, nil},
		{"short ids, numbers and titles all resolve, unknown dropped",
			plannerReply{Operation: "compare", Documents: flexStrings{"D3", "1", "redis.md", "D9", "nope"}}, three,
			PlanCompare, []string{"id-3", "id-1", "id-2"}},
		{"summarize the only document", plannerReply{Operation: "summarize"}, catalogOf("Kafka.pdf"), PlanSummarize, []string{"id-1"}},
		{"summarize with several documents and no hint asks", plannerReply{Operation: "summarize"}, three, PlanClarify, nil},
		{"summarize resolves to the one cited document", plannerReply{Operation: "summarize"}, withCited(three, 1), PlanSummarize, []string{"id-2"}},
		{"a selection overrides the planner's choice", plannerReply{Operation: "summarize", Documents: flexStrings{"D2"}}, withSelected(three, 0), PlanSummarize, []string{"id-1"}},
		{"a selection also limits lookups", plannerReply{Operation: "lookup"}, withSelected(three, 2), PlanLookup, []string{"id-3"}},
		{"compare uses the previous answer's documents", plannerReply{Operation: "compare"}, withCited(three, 0, 2), PlanCompare, []string{"id-1", "id-3"}},
		{"compare over a small KB uses all of it", plannerReply{Operation: "compare"}, three, PlanCompare, []string{"id-1", "id-2", "id-3"}},
		{"compare over a large KB with no hint asks", plannerReply{Operation: "compare"}, catalogOf("a", "b", "c", "d", "e", "f"), PlanClarify, nil},
		{"compare of one document is its summary", plannerReply{Operation: "compare", Documents: flexStrings{"D2"}}, catalogOf("a", "b", "c", "d", "e", "f"), PlanSummarize, []string{"id-2"}},
		{"too many documents asks instead of dropping some", plannerReply{Operation: "compare", Documents: flexStrings{"1", "2", "3", "4", "5", "6"}}, catalogOf("a", "b", "c", "d", "e", "f"), PlanClarify, nil},
		{"synonyms are accepted", plannerReply{Operation: "Synthesize", Documents: flexStrings{"D1", "D2"}}, three, PlanCompare, []string{"id-1", "id-2"}},
		{"clarify with one document answers about it", plannerReply{Operation: "clarify"}, catalogOf("Kafka.pdf"), PlanLookup, []string{"id-1"}},
		{"unknown operation is a lookup", plannerReply{Operation: "dance", Documents: flexStrings{"D1"}}, three, PlanLookup, []string{"id-1"}},
	}
	named := []struct {
		name, query string
		reply       plannerReply
		wantOp      PlanOp
		wantIDs     []string
	}{
		{"a clicked follow-up names its document", "Summarize Redis.md", plannerReply{Operation: "summarize"}, PlanSummarize, []string{"id-2"}},
		{"the title without its extension counts", "summarize the guide please", plannerReply{Operation: "summarize"}, PlanSummarize, []string{"id-3"}},
		{"compare the two documents the question names", "Compare Kafka.pdf and Guide.docx", plannerReply{Operation: "compare"}, PlanCompare, []string{"id-1", "id-3"}},
		{"the planner's ids still win", "Summarize Redis.md", plannerReply{Operation: "summarize", Documents: flexStrings{"D1"}}, PlanSummarize, []string{"id-1"}},
		{"a lookup naming a full title searches that document", "In Kafka.pdf: what about retention?", plannerReply{Operation: "lookup"}, PlanLookup, []string{"id-1"}},
		{"a bare name does not narrow a lookup", "what does the guide say about setup", plannerReply{Operation: "lookup"}, PlanLookup, nil},
	}
	for _, tc := range named {
		t.Run(tc.name, func(t *testing.T) {
			plan := resolvePlan(tc.reply, three, tc.query)
			if plan.Op != tc.wantOp || strings.Join(plan.DocumentIDs, ",") != strings.Join(tc.wantIDs, ",") {
				t.Fatalf("plan = %s %v, want %s %v", plan.Op, plan.DocumentIDs, tc.wantOp, tc.wantIDs)
			}
		})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := resolvePlan(tc.reply, tc.catalog, "user question")
			if plan.Op != tc.wantOp {
				t.Fatalf("op = %s, want %s", plan.Op, tc.wantOp)
			}
			if strings.Join(plan.DocumentIDs, ",") != strings.Join(tc.wantIDs, ",") {
				t.Fatalf("documents = %v, want %v", plan.DocumentIDs, tc.wantIDs)
			}
			if plan.Op == PlanClarify && plan.Clarify == "" {
				t.Fatal("a clarifying plan needs a question")
			}
		})
	}
}

func TestResolvePlan_QueryAndClarifyText(t *testing.T) {
	three := catalogOf("Kafka.pdf", "Redis.md", "Guide.docx")
	if p := resolvePlan(plannerReply{Operation: "lookup", Query: "  "}, three, "orig"); p.Query != "orig" {
		t.Errorf("empty planner query must keep the user's: %q", p.Query)
	}
	if p := resolvePlan(plannerReply{Operation: "lookup", Query: "What is Kafka's retention?"}, three, "and its retention?"); p.Query != "What is Kafka's retention?" {
		t.Errorf("rewritten query not used: %q", p.Query)
	}
	p := resolvePlan(plannerReply{Operation: "clarify", Clarify: "Kafka or Redis?"}, three, "q")
	if p.Clarify != "Kafka or Redis?" {
		t.Errorf("model's clarifying question not used: %q", p.Clarify)
	}
	p = resolvePlan(plannerReply{Operation: "summarize"}, three, "q")
	for _, title := range []string{"Kafka.pdf", "Redis.md", "Guide.docx"} {
		if !strings.Contains(p.Clarify, title) {
			t.Errorf("server question %q does not name %s", p.Clarify, title)
		}
	}
}

func TestWhichDocumentQuestion_CapsTitles(t *testing.T) {
	q := whichDocumentQuestion(catalogOf("a", "b", "c", "d", "e", "f", "g"))
	if !strings.Contains(q, "**a**, **b**, **c** or **d**") || !strings.Contains(q, "3 more") || strings.Contains(q, "select") {
		t.Fatalf("question = %q", q)
	}
}

func TestRankCatalog(t *testing.T) {
	docs := catalogOf("Old notes", "Kafka guide", "Redis.md", "Selected one")
	docs[2].Cited = true
	docs[3].Selected = true
	got := rankCatalog(docs, "how does kafka work", 3)
	var titles []string
	for _, d := range got {
		titles = append(titles, d.Title)
	}
	if strings.Join(titles, "|") != "Selected one|Redis.md|Kafka guide" {
		t.Fatalf("order = %v; want selected, cited, then title match, capped at 3", titles)
	}
}

func TestNeedsPlanning(t *testing.T) {
	for _, q := range []string{"summarize the doc", "Give me an overview", "what do these 2 docs suggest?",
		"compare Kafka and Redis", "TL;DR please", "what is this document about", "Kafka vs Redis"} {
		if !needsPlanning(q, false) {
			t.Errorf("%q should be planned", q)
		}
	}
	for _, q := range []string{"what is the retry policy?", "how many partitions does Kafka use", "who wrote the guide"} {
		if needsPlanning(q, false) {
			t.Errorf("%q is a plain lookup and should skip the planner call", q)
		}
	}
	if !needsPlanning("and the retention?", true) {
		t.Error("follow-ups are always planned (the planner replaces the rewrite)")
	}
}

func TestLastAnswerDocIDs(t *testing.T) {
	msgs := []*models.Message{
		{Role: models.RoleAssistant, References: `[{"document_id":"old"}]`},
		{Role: models.RoleUser, Content: "q"},
		{Role: models.RoleAssistant, References: `[{"document_id":"a"},{"document_id":"b"},{"document_id":"a"}]`},
	}
	if got := lastAnswerDocIDs(msgs); strings.Join(got, ",") != "a,b" {
		t.Fatalf("got %v, want a,b from the latest answer", got)
	}
}

// ---------- excerpts ----------

func longDoc(sections, perSection, size int) []*models.Chunk {
	var out []*models.Chunk
	i := 0
	for s := 0; s < sections; s++ {
		for k := 0; k < perSection; k++ {
			text := fmt.Sprintf("<%d>", i) + strings.Repeat("x", size)
			out = append(out, &models.Chunk{
				ID: fmt.Sprintf("c%d", i), DocumentID: "d", ChunkIndex: i, Content: text,
				Metadata: fmt.Sprintf(`{"section":"Section %d"}`, s),
			})
			i++
		}
	}
	return out
}

func TestExcerptDocument_SpreadsOutlineAndStaysInBudget(t *testing.T) {
	chunks := longDoc(10, 20, 300) // 200 chunks, ~60 KB
	out := excerptDocument(chunks, []string{"c137"}, 6000)

	if len(out) > 6000 {
		t.Fatalf("excerpt is %d chars, budget 6000", len(out))
	}
	for s := 0; s < 10; s++ {
		if !strings.Contains(out, fmt.Sprintf("- Section %d\n", s)) {
			t.Errorf("outline misses Section %d", s)
		}
	}
	if !strings.Contains(out, "<137>") {
		t.Error("the relevant chunk was not included")
	}
	// Section openings are 0, 20, 40, …: the excerpts must reach the end, not
	// stop after the first pages.
	for _, opening := range []string{"<0>", "<100>", "<180>"} {
		if !strings.Contains(out, opening) {
			t.Errorf("excerpts miss section opening %s; they must spread across the document", opening)
		}
	}
	// Printed in document order.
	if strings.Index(out, "<0>") > strings.Index(out, "<100>") || strings.Index(out, "<100>") > strings.Index(out, "<180>") {
		t.Error("excerpts are not in document order")
	}
	if !strings.Contains(out, "[…]") {
		t.Error("skipped text must be marked")
	}
}

func TestSpreadOrder(t *testing.T) {
	for _, n := range []int{1, 2, 3, 7, 8, 100} {
		got := spreadOrder(n)
		if len(got) != n {
			t.Fatalf("n=%d: %d items", n, len(got))
		}
		seen := map[int]bool{}
		for _, p := range got {
			if p < 0 || p >= n || seen[p] {
				t.Fatalf("n=%d: not a permutation: %v", n, got)
			}
			seen[p] = true
		}
	}
	if got := spreadOrder(100)[:4]; got[0] != 0 || got[1] < 45 || got[1] > 55 {
		t.Fatalf("spreadOrder(100) starts %v; want 0, then about the middle", got)
	}
}

// ---------- end to end through StreamChat ----------

// scriptedLLM answers Chat calls (the planner) with replies in order and
// records what the answer stream was given.
type scriptedLLM struct {
	mu       sync.Mutex
	replies  []string
	chatErr  error
	prompts  []string
	answered [][]llm.Message
}

func (f *scriptedLLM) Chat(_ context.Context, msgs []llm.Message, _ llm.Options) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, msgs[len(msgs)-1].Content)
	if f.chatErr != nil {
		return "", f.chatErr
	}
	if len(f.replies) == 0 {
		return "", errors.New("no scripted reply")
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	return r, nil
}

func (f *scriptedLLM) ChatStream(_ context.Context, msgs []llm.Message, _ llm.Options) (<-chan llm.StreamChunk, error) {
	f.mu.Lock()
	f.answered = append(f.answered, msgs)
	f.mu.Unlock()
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: "answer"}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func (f *scriptedLLM) Provider() llm.Provider { return llm.ProviderOpenAI }

type planDocs struct {
	repository.DocumentRepository
	docs []*models.Document
}

func (p *planDocs) ListByUserAndStatus(_ context.Context, userID, kbID string, status models.DocumentStatus) ([]*models.Document, error) {
	var out []*models.Document
	for _, d := range p.docs {
		if d.UserID == userID && d.KnowledgeBaseID == kbID && d.Status == status {
			out = append(out, d)
		}
	}
	return out, nil
}

func (p *planDocs) GetByID(_ context.Context, id string) (*models.Document, error) {
	for _, d := range p.docs {
		if d.ID == id {
			return d, nil
		}
	}
	return nil, repository.ErrNotFound
}

type planMessages struct {
	repository.MessageRepository
	history []*models.Message
	saved   []*models.Message
}

func (m *planMessages) GetRecentBySession(context.Context, string, int) ([]*models.Message, error) {
	return m.history, nil
}

func (m *planMessages) Create(_ context.Context, msg *models.Message) error {
	m.saved = append(m.saved, msg)
	return nil
}

type noSessions struct{ repository.SessionRepository }

func (noSessions) GetByID(context.Context, string) (*models.Session, error) {
	return nil, repository.ErrNotFound
}

type planFixture struct {
	svc    *ChatService
	model  *scriptedLLM
	msgs   *planMessages
	stream strings.Builder
}

func newPlanFixture(t *testing.T, docs map[string][]*models.Chunk, history []*models.Message, replies ...string) *planFixture {
	t.Helper()
	var allChunks []*models.Chunk
	var docRows []*models.Document
	for _, title := range sortedKeys(docs) {
		id := "doc-" + strings.ToLower(strings.TrimSuffix(title, ".pdf"))
		docRows = append(docRows, &models.Document{ID: id, KnowledgeBaseID: "kb1", UserID: "u1", Title: title, Status: models.DocStatusReady, ChunkCount: len(docs[title])})
		for _, c := range docs[title] {
			c.DocumentID, c.KnowledgeBaseID = id, "kb1"
			allChunks = append(allChunks, c)
		}
	}
	f := &planFixture{model: &scriptedLLM{replies: replies}, msgs: &planMessages{history: history}}
	cfg := &config.Config{}
	cfg.Conversation.EnablePlanner = true
	cfg.Conversation.EnableRewrite = true
	cfg.Prompts.ContextTemplate = "## Retrieved Knowledge\n{{.Context}}\n## User Question\n{{.Question}}"
	f.svc = NewChatService(nil, nil, map[llm.Provider]llm.Client{llm.ProviderOpenAI: f.model},
		f.msgs, noSessions{}, &memChunks{chunks: allChunks}, &planDocs{docs: docRows}, nil, cfg)
	return f
}

func sortedKeys(m map[string][]*models.Chunk) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func (f *planFixture) ask(t *testing.T, query string) {
	t.Helper()
	bus := event.NewEventBus()
	bus.On(event.EventChatStream, func(_ context.Context, e event.Event) error {
		f.stream.WriteString(e.Data.(event.StreamData).Content)
		return nil
	})
	req := &ChatRequest{SessionID: "s1", Query: query, KnowledgeBaseIDs: []string{"kb1"}, Provider: "openai"}
	if err := f.svc.StreamChat(context.Background(), req, "u1", bus); err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
}

// answerPrompt is the user message with the context the answer model got.
func (f *planFixture) answerPrompt(t *testing.T) string {
	t.Helper()
	if len(f.model.answered) != 1 {
		t.Fatalf("answer model called %d times, want 1", len(f.model.answered))
	}
	msgs := f.model.answered[0]
	return msgs[len(msgs)-1].Content
}

func chunksOf(texts ...string) []*models.Chunk {
	var out []*models.Chunk
	for i, t := range texts {
		out = append(out, &models.Chunk{ID: fmt.Sprintf("%s-%d", t[:3], i), ChunkIndex: i, Content: t, Metadata: "{}"})
	}
	return out
}

func TestStreamChat_SummarizeWithSeveralDocsAsksWhichOne(t *testing.T) {
	f := newPlanFixture(t, map[string][]*models.Chunk{
		"Kafka.pdf": chunksOf("Kafka is a log."),
		"Redis.pdf": chunksOf("Redis is a cache."),
		"Guide.pdf": chunksOf("The guide explains setup."),
	}, nil, `{"operation":"summarize","documents":[],"query":"summarize the doc"}`)

	f.ask(t, "summarize the doc")

	if len(f.model.answered) != 0 {
		t.Fatal("a clarifying question must not call the answer model")
	}
	for _, title := range []string{"Kafka.pdf", "Redis.pdf", "Guide.pdf"} {
		if !strings.Contains(f.stream.String(), title) {
			t.Errorf("reply %q does not offer %s", f.stream.String(), title)
		}
	}
	if len(f.msgs.saved) != 2 || f.msgs.saved[1].Content != f.stream.String() {
		t.Fatal("the clarifying turn must be saved like any answer")
	}
	reply := f.stream.String()
	if !strings.Contains(reply, "\n\n:::followups\n- Summarize Guide.pdf\n- Summarize Kafka.pdf\n- Summarize Redis.pdf") {
		t.Errorf("reply must end with one clickable follow-up per document:\n%s", reply)
	}
	if q := StripFollowups(reply); strings.Contains(q, "followups") || !strings.HasPrefix(q, "Which document do you mean") {
		t.Errorf("history must keep only the question, got %q", q)
	}

	// The user clicks "Summarize Kafka.pdf". Even if the planner names no
	// document, the title in the question decides.
	f.msgs.history = f.msgs.saved
	f.model.replies = []string{`{"operation":"summarize","documents":[],"query":"Summarize Kafka.pdf"}`}
	f.stream.Reset()
	f.ask(t, "Summarize Kafka.pdf")

	prompt := f.answerPrompt(t)
	if !strings.Contains(prompt, "Kafka is a log.") || strings.Contains(prompt, "Redis is a cache.") {
		t.Errorf("the clicked follow-up must summarize exactly Kafka.pdf:\n%s", prompt)
	}
}

func TestStreamChat_SummarizeOnlyDocumentSendsItWhole(t *testing.T) {
	f := newPlanFixture(t, map[string][]*models.Chunk{
		"Kafka.pdf": chunksOf("Kafka stores messages in partitions.", "Consumers track offsets."),
	}, nil, `{"operation":"summarize","documents":["D1"],"query":"Summarize Kafka.pdf"}`)

	f.ask(t, "summarize the doc")

	prompt := f.answerPrompt(t)
	if !strings.HasPrefix(prompt, taskSummarizeWhole) {
		t.Errorf("prompt must start with the whole-document task note:\n%s", prompt)
	}
	for _, part := range []string{"Kafka stores messages in partitions.", "Consumers track offsets."} {
		if !strings.Contains(prompt, part) {
			t.Errorf("whole document not sent; missing %q", part)
		}
	}
}

func TestStreamChat_TheseTwoDocsComparesThePreviousSources(t *testing.T) {
	history := []*models.Message{
		{Role: models.RoleUser, Content: "how do Kafka and Redis store data?"},
		{Role: models.RoleAssistant, Content: "They differ [1][2].",
			References: `[{"document_id":"doc-kafka","chunk_id":"x"},{"document_id":"doc-redis","chunk_id":"y"}]`},
	}
	f := newPlanFixture(t, map[string][]*models.Chunk{
		"Kafka.pdf": chunksOf("Kafka keeps a durable log."),
		"Redis.pdf": chunksOf("Redis keeps data in memory."),
		"Guide.pdf": chunksOf("Unrelated setup guide."),
	}, history, `{"operation":"compare","documents":[],"query":"What do Kafka.pdf and Redis.pdf suggest?"}`)

	f.ask(t, "what do these 2 docs suggest?")

	if len(f.model.prompts) != 1 || !strings.Contains(f.model.prompts[0], "Kafka.pdf (cited)") {
		t.Fatalf("planner must see the previous answer's documents marked as cited:\n%v", f.model.prompts)
	}
	prompt := f.answerPrompt(t)
	if !strings.HasPrefix(prompt, taskCompare) {
		t.Errorf("prompt must start with the comparison task note:\n%s", prompt)
	}
	if !strings.Contains(prompt, "durable log") || !strings.Contains(prompt, "in memory") {
		t.Error("both cited documents must be in the context")
	}
	if strings.Contains(prompt, "Unrelated setup guide") {
		t.Error("a document the question is not about must stay out")
	}
	if !strings.Contains(prompt, "What do Kafka.pdf and Redis.pdf suggest?") {
		t.Error("the planner's self-contained question must reach the answer model")
	}
}

func TestPlanQuestion_PlainFirstQuestionSkipsThePlanner(t *testing.T) {
	f := newPlanFixture(t, map[string][]*models.Chunk{"Kafka.pdf": chunksOf("Kafka.")}, nil)
	pCtx := &chatPipelineContext{request: &ChatRequest{Query: "what is the retry policy?", KnowledgeBaseIDs: []string{"kb1"}, DocumentIDs: []string{"doc-kafka"}}, userID: "u1"}

	plan := f.svc.planQuestion(context.Background(), pCtx)

	if len(f.model.prompts) != 0 {
		t.Fatal("a plain first question must not call any model before search")
	}
	if plan.Op != PlanLookup || plan.Source != "rules" || strings.Join(plan.DocumentIDs, ",") != "doc-kafka" {
		t.Fatalf("plan = %+v; want a lookup limited to the selected document", plan)
	}
}

func TestPlanQuestion_PlannerFailureFallsBackToLookup(t *testing.T) {
	f := newPlanFixture(t, map[string][]*models.Chunk{"Kafka.pdf": chunksOf("Kafka.")}, nil)
	f.model.chatErr = errors.New("model down")
	pCtx := &chatPipelineContext{request: &ChatRequest{Query: "summarize the doc", KnowledgeBaseIDs: []string{"kb1"}}, userID: "u1"}

	plan := f.svc.planQuestion(context.Background(), pCtx)

	if plan.Op != PlanLookup || plan.Source != "fallback" || plan.Query != "summarize the doc" {
		t.Fatalf("plan = %+v; want a lookup with the original question", plan)
	}
}

func TestPlanQuestion_UnreadableReplyFallsBack(t *testing.T) {
	f := newPlanFixture(t, map[string][]*models.Chunk{"Kafka.pdf": chunksOf("Kafka.")}, nil, "I think you want a summary!")
	pCtx := &chatPipelineContext{request: &ChatRequest{Query: "summarize the doc", KnowledgeBaseIDs: []string{"kb1"}}, userID: "u1"}

	if plan := f.svc.planQuestion(context.Background(), pCtx); plan.Source != "fallback" {
		t.Fatalf("plan = %+v; prose instead of JSON must fall back", plan)
	}
}

func TestGatherDocuments_LongDocumentsShareTheBudget(t *testing.T) {
	big := longDoc(8, 30, 400) // ~100 KB each
	other := longDoc(8, 30, 400)
	for _, c := range other {
		c.ID = "o" + c.ID
	}
	f := newPlanFixture(t, map[string][]*models.Chunk{"A.pdf": big, "B.pdf": other}, nil)
	pCtx := &chatPipelineContext{request: &ChatRequest{KnowledgeBaseIDs: []string{"kb1"}}, userID: "u1",
		catalog: []catalogDoc{{ID: "doc-a", Title: "A.pdf"}, {ID: "doc-b", Title: "B.pdf"}}}

	f.svc.gatherDocuments(context.Background(), pCtx, &QueryPlan{Op: PlanSummarize, DocumentIDs: []string{"doc-a", "doc-b"}})

	if len(pCtx.rerankResults) != 2 {
		t.Fatalf("%d sources, want one per document", len(pCtx.rerankResults))
	}
	for _, r := range pCtx.rerankResults {
		if r.MatchType != "excerpts" || len(r.Content) > docContextBudgetChars/2 {
			t.Errorf("source for %s: %s, %d chars; want excerpts within half the budget", r.DocumentID, r.MatchType, len(r.Content))
		}
	}
	if !strings.HasPrefix(pCtx.taskNote, taskSummarizePart) || !strings.Contains(pCtx.taskNote, "each one under its own heading") {
		t.Errorf("task note = %q", pCtx.taskNote)
	}
}

func TestAuthorizeDocuments(t *testing.T) {
	docs := &planDocs{docs: []*models.Document{
		{ID: "mine", UserID: "u1", KnowledgeBaseID: "kb1"},
		{ID: "mine2", UserID: "u1", KnowledgeBaseID: "kb2"},
		{ID: "theirs", UserID: "u2", KnowledgeBaseID: "kb9"},
		{ID: "resume", UserID: "u1", KnowledgeBaseID: "section"},
	}}
	svc := &ChatService{docRepo: docs, kbRepo: &fakeKBRepo{kbs: map[string]*models.KnowledgeBase{
		"kb1":     {ID: "kb1", UserID: "u1"},
		"kb2":     {ID: "kb2", UserID: "u1"},
		"section": {ID: "section", UserID: "u1", Type: models.KBTypeGraph},
	}}}
	ctx := context.Background()

	ids, kbs, err := svc.AuthorizeDocuments(ctx, "u1", []string{"mine", " mine ", "mine2"}, nil)
	if err != nil || strings.Join(ids, ",") != "mine,mine2" || strings.Join(kbs, ",") != "kb1,kb2" {
		t.Fatalf("got %v %v %v; want both documents, their KBs derived", ids, kbs, err)
	}
	if _, _, err := svc.AuthorizeDocuments(ctx, "u1", []string{"theirs"}, nil); !errors.Is(err, ErrDocNotFound) {
		t.Errorf("another user's document: err = %v, want ErrDocNotFound", err)
	}
	if _, _, err := svc.AuthorizeDocuments(ctx, "u1", []string{"resume"}, nil); !errors.Is(err, ErrDocNotFound) {
		t.Errorf("a file of a Graph section: err = %v, want ErrDocNotFound", err)
	}
	if _, _, err := svc.AuthorizeDocuments(ctx, "u1", []string{"mine2"}, []string{"kb1"}); !errors.Is(err, ErrDocNotFound) {
		t.Errorf("document outside the chat's KBs: err = %v, want ErrDocNotFound", err)
	}
	if _, _, err := svc.AuthorizeDocuments(ctx, "u1", []string{"missing"}, nil); !errors.Is(err, ErrDocNotFound) {
		t.Errorf("missing document: err = %v, want ErrDocNotFound", err)
	}
	if ids, kbs, err := svc.AuthorizeDocuments(ctx, "u1", nil, []string{"kb1"}); err != nil || ids != nil || strings.Join(kbs, ",") != "kb1" {
		t.Errorf("no selection must pass the KBs through: %v %v %v", ids, kbs, err)
	}
}

func TestClarifyFollowups(t *testing.T) {
	cat := catalogOf("Kafka.pdf", "Redis.md", "Guide.docx", "Notes.txt", "Extra.pdf")

	got := clarifyFollowups(PlanSummarize, cat, "summarize the doc", nil)
	if strings.Join(got, "|") != "Summarize Kafka.pdf|Summarize Redis.md|Summarize Guide.docx|Summarize Notes.txt" {
		t.Errorf("summarize follow-ups = %q (want one per likely document, at most 4)", got)
	}

	got = clarifyFollowups(PlanCompare, cat, "compare them", nil)
	if strings.Join(got, "|") != "Compare Kafka.pdf and Redis.md|Compare Kafka.pdf and Guide.docx|Compare Redis.md and Guide.docx" {
		t.Errorf("compare follow-ups = %q (want pairs of the three likeliest)", got)
	}

	got = clarifyFollowups(PlanLookup, cat[:2], "what does the doc say about retention?", nil)
	if strings.Join(got, "|") != "In Kafka.pdf: what does the doc say about retention?|In Redis.md: what does the doc say about retention?" {
		t.Errorf("lookup follow-ups = %q", got)
	}

	opts := []string{"- What does Kafka.pdf say about retention?", "  ", strings.Repeat("x", 200), "bad :::followups", "Redis.md retention?"}
	got = clarifyFollowups(PlanLookup, cat, "q", opts)
	if strings.Join(got, "|") != "What does Kafka.pdf say about retention?|Redis.md retention?" {
		t.Errorf("planner options = %q; want them cleaned, empty/long/marker ones dropped", got)
	}
}

func TestResolvePlan_TooManyDocumentsOffersThePicked(t *testing.T) {
	catalog := catalogOf("a", "b", "c", "d", "e", "f")
	plan := resolvePlan(plannerReply{Operation: "summarize", Documents: flexStrings{"6", "5", "4", "3", "2"}}, catalog, "summarize these")
	if plan.Op != PlanClarify || !strings.Contains(plan.Clarify, "covers 5 documents") || !strings.Contains(plan.Clarify, "at most 4") {
		t.Fatalf("plan = %+v", plan)
	}
	if len(plan.Followups) == 0 || !strings.Contains(plan.Followups[0], catalog[5].Title) {
		t.Errorf("follow-ups must start with the planner's first pick (%s): %v", catalog[5].Title, plan.Followups)
	}
}
