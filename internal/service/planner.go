package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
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
	// Clarify is the question asked back (PlanClarify).
	Clarify string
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
	// maxClarifyTitles caps the titles suggested in a clarifying question.
	maxClarifyTitles = 5
)

// catalogDoc is one document the planner may choose.
type catalogDoc struct {
	ID       string
	Title    string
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

// needsPlanning reports whether a question needs the planner model. Follow-ups
// always do (the planner also resolves "it" and "that", which the separate
// rewrite call did before); first questions only with a document-level cue.
func needsPlanning(query string, hasHistory bool) bool {
	return hasHistory || docLevelCue.MatchString(query)
}

const defaultPlannerPrompt = `You decide how to answer a question about the user's documents. Reply with JSON only.

Documents (id: title):
{{.Documents}}

Conversation so far:
{{.History}}

Question: {{.Question}}

Choose one operation:
- "lookup": the question asks for specific facts, explanations or details. They will be searched for.
- "summarize": the question asks for a summary, an overview or the main points of one or more whole documents.
- "compare": the question asks what several documents say together, how they differ, or to compare them.
- "clarify": the question refers to a document ("the doc", "this file") and it is unclear which one is meant.

Fields:
- "documents": ids of the documents the question is about. "this document" or "the doc" usually means one marked (selected); "it", "they" or "these" in a follow-up usually means the ones marked (cited), which the previous answer used. Leave it empty when the question is about the knowledge base in general.
- "query": the question rewritten to stand alone, with pronouns and references resolved.
- "clarify": only for "clarify", one short question asking which document the user means.

Reply format:
{"operation": "lookup", "documents": [], "query": "...", "clarify": ""}`

// plannerReply is the planner model's JSON. Documents tolerates ids given as
// numbers or objects.
type plannerReply struct {
	Operation string      `json:"operation"`
	Documents flexStrings `json:"documents"`
	Query     string      `json:"query"`
	Clarify   string      `json:"clarify"`
}

// planQuestion decides how to answer the question in pCtx. It never fails: if
// planning is off, not needed or broken, the question is a lookup over the
// user's selected documents (or the whole knowledge bases), with follow-ups
// rewritten as before.
func (s *ChatService) planQuestion(ctx context.Context, pCtx *chatPipelineContext) *QueryPlan {
	req := pCtx.request
	lookup := func(source string) *QueryPlan {
		if err := s.rewriteQuery(ctx, pCtx); err != nil {
			trace.Logf(ctx, "Query rewrite failed (using original): %v", err)
			pCtx.rewrittenQuery = req.Query
		}
		return &QueryPlan{Op: PlanLookup, Query: pCtx.rewrittenQuery, DocumentIDs: req.DocumentIDs, Source: source}
	}

	if !s.config.Conversation.EnablePlanner || len(req.KnowledgeBaseIDs) == 0 || !needsPlanning(req.Query, len(pCtx.history) > 0) {
		return lookup("rules")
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
	trace.Logf(ctx, "Plan: op=%s docs=%v query=%q (planner said %q, docs %v)",
		plan.Op, plan.DocumentIDs, plan.Query, reply.Operation, []string(reply.Documents))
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
				ID: d.ID, Title: firstNonEmpty(d.Title, d.FileName), Chunks: d.ChunkCount,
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

// callPlanner asks the model for a plan and decodes its JSON reply.
func (s *ChatService) callPlanner(ctx context.Context, pCtx *chatPipelineContext, catalog []catalogDoc) (plannerReply, error) {
	var reply plannerReply
	client := s.getLLMClient(ctx, pCtx.request.Provider)
	if client == nil {
		return reply, fmt.Errorf("no LLM client available")
	}
	prompt := s.config.Prompts.Planner
	if strings.TrimSpace(prompt) == "" {
		prompt = defaultPlannerPrompt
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

// catalogLines renders the catalog with short ids (D1, D2, …), which models
// copy back more reliably than UUIDs.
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

	// impliedDocs is what "the document" means without the planner naming
	// one: the only document, or the only source of the previous answer.
	impliedDocs := func() []string {
		switch {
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
			return clarifyPlan(plan, catalog, "")
		}
		plan.Op = PlanSummarize

	case PlanCompare:
		if len(docs) < 2 {
			switch {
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
			return clarifyPlan(plan, catalog, "")
		}

	case PlanClarify:
		if implied := impliedDocs(); len(catalog) == 1 && len(implied) == 1 {
			// Nothing to choose from: answer about the only document.
			plan.Op, plan.DocumentIDs = PlanLookup, implied
			return plan
		}
		return clarifyPlan(plan, catalog, reply.Clarify)

	default:
		plan.Op = PlanLookup
	}

	if plan.Op != PlanLookup && len(docs) > maxPlanDocs {
		docs = docs[:maxPlanDocs]
	}
	plan.DocumentIDs = docs
	return plan
}

// clarifyPlan makes plan a clarifying question: the model's own wording when
// it gave one, else a question listing the likeliest documents.
func clarifyPlan(plan *QueryPlan, catalog []catalogDoc, question string) *QueryPlan {
	plan.Op, plan.DocumentIDs = PlanClarify, nil
	plan.Clarify = strings.TrimSpace(question)
	if plan.Clarify == "" {
		plan.Clarify = whichDocumentQuestion(catalog)
	}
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
	return "Which document do you mean: " + list + "? You can also name it, or select it for this chat."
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
