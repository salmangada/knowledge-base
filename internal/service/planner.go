package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/trace"
)

// PlanOp is what a question asks the knowledge base to do.
type PlanOp string

const (
	// PlanLookup finds specific facts: search, then answer from the best passages.
	PlanLookup PlanOp = "lookup"
	// PlanSummarize covers whole documents: their full text or, when long, an
	// outline plus excerpts spread across them.
	PlanSummarize PlanOp = "summarize"
	// PlanCompare answers across several documents, each with an equal share
	// of the context.
	PlanCompare PlanOp = "compare"
	// PlanClarify asks the user which documents they mean, without retrieval.
	PlanClarify PlanOp = "clarify"
	// PlanConversation answers from the conversation, without retrieval.
	PlanConversation PlanOp = "conversation"
	// PlanUnclear asks the user to say it in other words.
	PlanUnclear PlanOp = "unclear"
)

// QueryPlan is how one question is answered. resolvePlan builds it from the
// planner model's reply and enforces the rules, so a wrong or unparseable
// reply can never widen the scope or reach a document outside the catalog.
type QueryPlan struct {
	Op PlanOp
	// Query is the question made self-contained; it drives search and is
	// shown to the answer model.
	Query string
	// DocumentIDs is the scope. Empty means the whole knowledge bases, which
	// only PlanLookup allows.
	DocumentIDs []string
	// Searches are the separate parts of a lookup, each searched on its own.
	// Empty means one search for Query.
	Searches []string
	// Clarify is the question asked back (PlanClarify).
	Clarify string
	// Followups are ready-made questions offered with a clarifying question,
	// each naming one document, so the user can pick with one click (the UI
	// shows them as buttons from the :::followups block).
	Followups []string
	// Source says how the plan was made: "llm", "rules" (no planner call
	// needed) or "fallback" (the planner failed; the old rewrite was used).
	Source string
}

const (
	// maxCatalogDocs caps the documents listed to the planner. The selected
	// and recently cited ones always come first.
	maxCatalogDocs = 60
	// maxPlanDocs caps the documents one summary or comparison covers, so
	// each still gets a useful share of the context.
	maxPlanDocs = 4
	// maxClarifyTitles caps the documents a clarifying question names and
	// offers as follow-ups (the UI shows at most 4 follow-ups).
	maxClarifyTitles = 4
)

// catalogDoc is one document the planner may choose.
type catalogDoc struct {
	ID       string
	Title    string
	Summary  string // written at ingest; "" for older documents
	Chunks   int
	Selected bool // chosen by the user for this chat
	Cited    bool // a source of the previous answer
}

// docLevelCue matches wording that may need more than a lookup: summaries,
// comparisons, or references to "the document". On a first question without
// it, no planner call is made and the question is a plain lookup, as before.
// The planner itself decides; this only saves a model call when it clearly
// is not needed.
var docLevelCue = regexp.MustCompile(`(?i)\b(summar\w*|overview|tl;?dr|outline|gist|key (points|takeaways|ideas)|main (points|ideas|takeaways)|compar\w*|differen\w*|versus|vs|both|these|those|each (doc|document|file)s?|all (the )?(docs|documents|files)|(this|the|that|current|my) (doc|document|file|pdf|report|paper)s?|what is (it|this) about)\b`)

// partsCue matches a question that asks more than one thing: "and also", a
// second question word after a comma or "and", or two question marks.
var partsCue = regexp.MustCompile(`(?i)\band also\b|(?:,|;|\b(?:and|or|plus))\s+(?:and\s+)?(?:what|how|why|when|where|which|who|whose)\b|\?\s*\w.*\?`)

// needsPlanning reports whether a question needs the planner model. Follow-ups
// always do (the planner also resolves "it" and "that", which the separate
// rewrite call did before); first questions only with a document-level cue or
// several parts.
func needsPlanning(query string, hasHistory bool) bool {
	return hasHistory || docLevelCue.MatchString(query) || partsCue.MatchString(query)
}

const defaultPlannerPrompt = `You decide how to answer a question about the user's documents. Reply with JSON only.

Documents (id: title — what it is about, when known):
{{.Documents}}

Conversation so far:
{{.History}}

Question: {{.Question}}

Choose one operation:
{{.Kinds}}

Fields:
- "documents": ids of the documents the question is about. "this document" or "the doc" usually means one marked (selected); "it", "they" or "these" in a follow-up usually means the ones marked (cited), which the previous answer used. Leave it empty when the question is about the knowledge base in general.
- "query": the question rewritten to stand alone, with pronouns and references resolved. Copy a message you do not understand unchanged; never put an earlier question in its place.
- "searches": only for "lookup", when the question asks 2 or 3 separate things that are likely answered in different places: one short search query for each, complete on its own. Leave it empty for a question about one thing.
- "clarify": only for "clarify", one short question asking which document the user means.
- "options": only for "clarify", 2 to 4 versions of the user's question, each naming one likely document by its exact title, for the user to pick from.

Reply format:
{"operation": "lookup", "documents": [], "query": "...", "searches": [], "clarify": "", "options": []}`

// plannerReply is the planner model's JSON. Documents tolerates ids given as
// numbers or objects.
type plannerReply struct {
	Operation string      `json:"operation"`
	Documents flexStrings `json:"documents"`
	Query     string      `json:"query"`
	Searches  flexStrings `json:"searches"`
	Clarify   string      `json:"clarify"`
	Options   flexStrings `json:"options"`
}

// planQuestion decides how to answer the question in pCtx. It never fails: if
// planning is off, not needed or broken, the question is a lookup over the
// user's selected documents (or the whole knowledge bases), with follow-ups
// rewritten as before.
func (s *ChatService) planQuestion(ctx context.Context, pCtx *chatPipelineContext) *QueryPlan {
	req := pCtx.request
	asIs := func(op PlanOp, source string) *QueryPlan {
		return &QueryPlan{Op: op, Query: req.Query, DocumentIDs: req.DocumentIDs, Source: source}
	}
	lookup := func(source string) *QueryPlan {
		if err := s.rewriteQuery(ctx, pCtx); err != nil {
			trace.Logf(ctx, "Query rewrite failed (using original): %v", err)
			pCtx.rewrittenQuery = req.Query
		}
		plan := asIs(PlanLookup, source)
		if keepsMessage(req.Query, pCtx.rewrittenQuery) {
			plan.Query = pCtx.rewrittenQuery
		}
		return plan
	}
	if isSmallTalk(req.Query) {
		return asIs(PlanConversation, "rules")
	}

	if !s.config.Conversation.EnablePlanner || len(req.KnowledgeBaseIDs) == 0 || !needsPlanning(req.Query, len(pCtx.history) > 0) {
		return lookup("rules")
	}
	if onlySigns(req.Query) {
		return asIs(PlanUnclear, "rules")
	}
	catalog, err := s.buildCatalog(ctx, pCtx)
	pCtx.catalog = catalog
	if err != nil || len(catalog) == 0 {
		if err != nil {
			trace.Logf(ctx, "Planner: listing documents failed: %v", err)
		}
		return lookup("fallback")
	}

	reply, err := s.callPlanner(ctx, pCtx, catalog)
	if err != nil {
		trace.Logf(ctx, "Planner failed (falling back to lookup): %v", err)
		return lookup("fallback")
	}
	plan := resolvePlan(reply, catalog, req.Query)
	plan.Source = "llm"
	switch {
	case plan.Op == PlanConversation && len(pCtx.history) == 0:
		plan = asIs(PlanLookup, "llm")
	case !kindOf(plan.Op).noDocuments && plan.Op != PlanClarify && !docLevelCue.MatchString(req.Query) && !keepsMessage(req.Query, plan.Query):
		trace.Logf(ctx, "Planner asked something else (%q); searching for the message itself", plan.Query)
		plan = asIs(PlanLookup, "llm")
	case !slices.ContainsFunc(plan.Searches, func(q string) bool { return keepsMessage(req.Query, q) }):
		plan.Searches = nil
	}
	trace.Logf(ctx, "Plan: op=%s docs=%v query=%q searches=%q (planner said %q, docs %v)",
		plan.Op, plan.DocumentIDs, plan.Query, plan.Searches, reply.Operation, []string(reply.Documents))
	return plan
}

// buildCatalog lists the ready documents of the chat's knowledge bases, the
// user's selection first, then the previous answer's sources, then the
// documents whose titles share the most words with the question.
func (s *ChatService) buildCatalog(ctx context.Context, pCtx *chatPipelineContext) ([]catalogDoc, error) {
	if s.docRepo == nil {
		return nil, nil
	}
	selected := map[string]bool{}
	for _, id := range pCtx.request.DocumentIDs {
		selected[id] = true
	}
	cited := map[string]bool{}
	for _, id := range lastAnswerDocIDs(pCtx.rawMessages) {
		cited[id] = true
	}

	var catalog []catalogDoc
	for _, kbID := range pCtx.request.KnowledgeBaseIDs {
		docs, err := s.docRepo.ListByUserAndStatus(ctx, pCtx.userID, kbID, models.DocStatusReady)
		if err != nil {
			return nil, err
		}
		for _, d := range docs {
			catalog = append(catalog, catalogDoc{
				ID: d.ID, Title: firstNonEmpty(d.Title, d.FileName), Summary: d.Summary, Chunks: d.ChunkCount,
				Selected: selected[d.ID], Cited: cited[d.ID],
			})
		}
	}
	return rankCatalog(catalog, pCtx.request.Query, maxCatalogDocs), nil
}

// rankCatalog orders documents for the planner (selected, cited, then by
// title words shared with the query, keeping the input order on ties) and
// keeps at most limit.
func rankCatalog(docs []catalogDoc, query string, limit int) []catalogDoc {
	terms := strings.Fields(strings.ToLower(query))
	overlap := func(title string) int {
		title = strings.ToLower(title)
		n := 0
		for _, t := range terms {
			if len(t) >= 3 && strings.Contains(title, t) {
				n++
			}
		}
		return n
	}
	rank := func(d catalogDoc) int {
		switch {
		case d.Selected:
			return 1_000_000
		case d.Cited:
			return 100_000
		}
		return overlap(d.Title)
	}
	sort.SliceStable(docs, func(i, j int) bool { return rank(docs[i]) > rank(docs[j]) })
	if len(docs) > limit {
		docs = docs[:limit]
	}
	return docs
}

// plannerPrompt is the built-in prompt with the kinds of questions filled in.
func plannerPrompt() string {
	return strings.ReplaceAll(defaultPlannerPrompt, "{{.Kinds}}", kindLines())
}

// callPlanner asks the model for a plan and decodes its JSON reply.
func (s *ChatService) callPlanner(ctx context.Context, pCtx *chatPipelineContext, catalog []catalogDoc) (plannerReply, error) {
	var reply plannerReply
	client := s.getLLMClient(ctx, pCtx.request.Provider)
	if client == nil {
		return reply, fmt.Errorf("no LLM client available")
	}
	prompt := s.config.Prompts.Planner
	if strings.TrimSpace(prompt) == "" {
		prompt = plannerPrompt()
	}
	prompt = strings.NewReplacer(
		"{{.Documents}}", catalogLines(catalog),
		"{{.History}}", historyText(pCtx.history),
		"{{.Question}}", pCtx.request.Query,
	).Replace(prompt)

	resp, err := client.Chat(ctx, []llm.Message{{Role: "user", Content: prompt}},
		llm.Options{Temperature: 0, MaxTokens: 300})
	if err != nil {
		return reply, err
	}
	if err := llm.ExtractJSON(resp, &reply); err != nil {
		return reply, fmt.Errorf("unreadable plan %q: %w", truncate(resp, 200), err)
	}
	return reply, nil
}

// catalogGistChars caps the one-line description of each catalog entry.
const catalogGistChars = 160

// catalogLines renders the catalog with short ids (D1, D2, …), which models
// copy back more reliably than UUIDs, and, when the document has a summary,
// what it is about, so "the doc about retention" resolves even when no
// title says so.
func catalogLines(catalog []catalogDoc) string {
	var b strings.Builder
	for i, d := range catalog {
		fmt.Fprintf(&b, "D%d: %s", i+1, d.Title)
		if d.Selected {
			b.WriteString(" (selected)")
		}
		if d.Cited {
			b.WriteString(" (cited)")
		}
		if gist := summaryGist(d.Summary, catalogGistChars); gist != "" {
			b.WriteString(" — " + gist)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// historyText renders the conversation for the planner; "(none)" when empty.
func historyText(history []llm.Message) string {
	if len(history) == 0 {
		return "(none)"
	}
	var b strings.Builder
	for _, m := range history {
		role := "User"
		if m.Role == "assistant" {
			role = "Assistant"
		}
		fmt.Fprintf(&b, "%s: %s\n", role, truncate(m.Content, 600))
	}
	return strings.TrimRight(b.String(), "\n")
}

// resolvePlan turns the planner's reply into a plan the server can trust:
//   - documents are matched to the catalog (by short id, number, id or
//     title); anything else is dropped;
//   - a user selection is a hard limit: the scope stays inside it, and is
//     the selection itself when the reply names none of it;
//   - an operation that needs documents gets them from the context (the
//     selection, the only document, or the previous answer's sources) or
//     becomes a clarifying question listing the candidates;
//   - an unknown operation is a lookup.
func resolvePlan(reply plannerReply, catalog []catalogDoc, userQuery string) *QueryPlan {
	plan := &QueryPlan{Query: strings.TrimSpace(reply.Query)}
	if plan.Query == "" {
		plan.Query = userQuery
	}

	var selected, cited []string
	for _, d := range catalog {
		if d.Selected {
			selected = append(selected, d.ID)
		}
		if d.Cited {
			cited = append(cited, d.ID)
		}
	}
	docs := matchCatalog(reply.Documents, catalog)
	if len(selected) > 0 {
		docs = intersectIDs(docs, selected)
		if len(docs) == 0 {
			docs = selected
		}
	}

	op := PlanOp(strings.ToLower(strings.TrimSpace(reply.Operation)))
	switch op {
	case "synthesize", "contrast":
		op = PlanCompare
	case "summary", "overview":
		op = PlanSummarize
	}
	if kindOf(op).noDocuments {
		plan.Op = op
		return plan
	}

	// Documents the question names by title: a clicked follow-up such as
	// "Summarize Kafka.pdf" must land even if the planner names no ids.
	mentioned := mentionedDocs(userQuery, catalog, false)
	named := mentionedDocs(userQuery, catalog, true) // full titles only
	if len(selected) > 0 {
		mentioned = intersectIDs(mentioned, selected)
		named = intersectIDs(named, selected)
	}

	// impliedDocs is what "the document" means without the planner naming
	// one: the documents the question names, the only document, or the only
	// source of the previous answer.
	impliedDocs := func() []string {
		switch {
		case len(mentioned) > 0:
			return mentioned
		case len(catalog) == 1:
			return []string{catalog[0].ID}
		case len(cited) == 1:
			return cited
		}
		return nil
	}

	switch op {
	case PlanSummarize:
		if len(docs) == 0 {
			docs = impliedDocs()
		}
		if len(docs) == 0 {
			return clarifyPlan(plan, catalog, PlanSummarize, userQuery, "", nil)
		}
		plan.Op = PlanSummarize

	case PlanCompare:
		if len(docs) < 2 {
			switch {
			case len(mentioned) >= 2:
				docs = mentioned
			case len(cited) >= 2:
				docs = cited
			case len(catalog) >= 2 && len(catalog) <= maxPlanDocs:
				docs = allIDs(catalog)
			}
		}
		switch {
		case len(docs) >= 2:
			plan.Op = PlanCompare
		case len(docs) == 1:
			plan.Op = PlanSummarize // "what does this suggest" about one document
		default:
			return clarifyPlan(plan, catalog, PlanCompare, userQuery, "", nil)
		}

	case PlanClarify:
		if implied := impliedDocs(); len(catalog) == 1 && len(implied) == 1 {
			// Nothing to choose from: answer about the only document.
			plan.Op, plan.DocumentIDs = PlanLookup, implied
			return plan
		}
		return clarifyPlan(plan, catalog, PlanLookup, userQuery, reply.Clarify, reply.Options)

	default:
		plan.Op = PlanLookup
		plan.Searches = cleanSearches(reply.Searches)
		if len(docs) == 0 {
			// "In Kafka.pdf: what about retention?" searches that document.
			// Only full titles narrow a lookup: a bare word like "notes"
			// is too common in ordinary questions.
			docs = named
		}
	}

	if plan.Op != PlanLookup && len(docs) > maxPlanDocs {
		// Never drop documents silently: "compare the docs" over a large KB
		// asks which ones, offering the ones the planner picked.
		verb := "summarize"
		if plan.Op == PlanCompare {
			verb = "compare"
		}
		question := fmt.Sprintf("That covers %d documents, and I can %s at most %d at once. Which ones do you mean? Pick below, or name them in your question.",
			len(docs), verb, maxPlanDocs)
		return clarifyPlan(plan, pickCatalog(catalog, docs), plan.Op, userQuery, question, nil)
	}
	plan.DocumentIDs = docs
	return plan
}

// pickCatalog returns the catalog entries with the given ids, in id order.
func pickCatalog(catalog []catalogDoc, ids []string) []catalogDoc {
	byID := make(map[string]catalogDoc, len(catalog))
	for _, d := range catalog {
		byID[d.ID] = d
	}
	out := make([]catalogDoc, 0, len(ids))
	for _, id := range ids {
		if d, ok := byID[id]; ok {
			out = append(out, d)
		}
	}
	return out
}

// clarifyPlan makes plan a clarifying question: the model's own wording when
// it gave one, else a question naming the likeliest documents, with
// follow-ups that each name one of them. intent is what the question asked
// for (summarize, compare, or lookup when the model chose to clarify), and
// shapes the follow-ups.
func clarifyPlan(plan *QueryPlan, catalog []catalogDoc, intent PlanOp, userQuery, question string, options []string) *QueryPlan {
	plan.Op, plan.DocumentIDs = PlanClarify, nil
	plan.Clarify = strings.TrimSpace(question)
	if plan.Clarify == "" {
		plan.Clarify = whichDocumentQuestion(catalog)
	}
	plan.Followups = clarifyFollowups(intent, catalog, userQuery, options)
	return plan
}

// whichDocumentQuestion asks which document is meant, naming up to
// maxClarifyTitles of them.
func whichDocumentQuestion(catalog []catalogDoc) string {
	if len(catalog) == 0 {
		return "Which document do you mean?"
	}
	var names []string
	for i, d := range catalog {
		if i == maxClarifyTitles {
			break
		}
		names = append(names, "**"+d.Title+"**")
	}
	list := strings.Join(names, ", ")
	if n := len(names); n > 1 {
		list = strings.Join(names[:n-1], ", ") + " or " + names[n-1]
	}
	if more := len(catalog) - len(names); more > 0 {
		list += fmt.Sprintf(" (or one of %d more)", more)
	}
	return "Which document do you mean: " + list + "? Pick one below, or name it in your question."
}

// clarifyFollowups returns up to maxClarifyTitles questions the user can
// click, each naming documents by title so the next turn resolves them:
// the planner's own options when it gave usable ones, else, for the
// likeliest documents, "Summarize X", "Compare X and Y", or the user's
// question about X.
func clarifyFollowups(intent PlanOp, catalog []catalogDoc, userQuery string, options []string) []string {
	var out []string
	add := func(q string) {
		q = strings.Join(strings.Fields(strings.TrimLeft(q, "-*• ")), " ")
		if len(q) > 3 && len(q) <= 150 && len(out) < maxClarifyTitles && !strings.Contains(q, FollowupsMarker) {
			out = append(out, q)
		}
	}
	for _, o := range options {
		add(o)
	}
	if len(out) > 0 {
		return out
	}

	top := catalog
	if len(top) > maxClarifyTitles {
		top = top[:maxClarifyTitles]
	}
	switch intent {
	case PlanSummarize:
		for _, d := range top {
			add("Summarize " + d.Title)
		}
	case PlanCompare:
		// Pairs of the three likeliest documents.
		for i := 0; i < len(top) && i < 3; i++ {
			for j := i + 1; j < len(top) && j < 3; j++ {
				add("Compare " + top[i].Title + " and " + top[j].Title)
			}
		}
	default:
		question := strings.TrimRight(strings.TrimSpace(userQuery), "?.! ")
		for _, d := range top {
			add(fmt.Sprintf("In %s: %s?", d.Title, question))
		}
	}
	return out
}

// mentionedDocs returns the catalog documents whose title appears in the
// question (case-insensitive), in catalog order. Unless fullOnly, a title
// also counts without its file extension when that is still distinctive
// (5+ characters).
func mentionedDocs(query string, catalog []catalogDoc, fullOnly bool) []string {
	q := strings.ToLower(query)
	var out []string
	for _, d := range catalog {
		title := strings.ToLower(strings.TrimSpace(d.Title))
		if title == "" {
			continue
		}
		bare := strings.TrimSuffix(title, filepath.Ext(title))
		if strings.Contains(q, title) || (!fullOnly && len(bare) >= 5 && strings.Contains(q, bare)) {
			out = append(out, d.ID)
		}
	}
	return out
}

// matchCatalog maps the planner's document references to catalog IDs, in
// the planner's order, without repeats.
func matchCatalog(refs []string, catalog []catalogDoc) []string {
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, ref := range refs {
		ref = strings.Trim(strings.TrimSpace(ref), "[]()")
		if ref == "" {
			continue
		}
		num := strings.TrimPrefix(strings.TrimPrefix(ref, "D"), "d")
		if n, err := strconv.Atoi(num); err == nil {
			if n >= 1 && n <= len(catalog) {
				add(catalog[n-1].ID)
			}
			continue
		}
		for _, d := range catalog {
			if ref == d.ID || strings.EqualFold(ref, d.Title) {
				add(d.ID)
				break
			}
		}
	}
	return out
}

// intersectIDs keeps the ids of a that are also in b, in a's order.
func intersectIDs(a, b []string) []string {
	in := make(map[string]bool, len(b))
	for _, id := range b {
		in[id] = true
	}
	var out []string
	for _, id := range a {
		if in[id] {
			out = append(out, id)
		}
	}
	return out
}

func allIDs(catalog []catalogDoc) []string {
	ids := make([]string, len(catalog))
	for i, d := range catalog {
		ids[i] = d.ID
	}
	return ids
}

// lastAnswerDocIDs returns the distinct documents cited by the most recent
// assistant message that has references, in their saved order.
func lastAnswerDocIDs(msgs []*models.Message) []string {
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if msg.Role != models.RoleAssistant || msg.References == "" || msg.References == "[]" {
			continue
		}
		var refs []struct {
			DocumentID string `json:"document_id"`
		}
		if err := json.Unmarshal([]byte(msg.References), &refs); err != nil {
			log.Printf("Failed to parse history references: %v", err)
			return nil
		}
		var ids []string
		for _, r := range refs {
			ids = append(ids, r.DocumentID)
		}
		return uniqueIDs(ids)
	}
	return nil
}
