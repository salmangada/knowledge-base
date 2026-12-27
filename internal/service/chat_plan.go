package service

import (
	"context"
	"fmt"
	"math/bits"
	"sort"
	"strings"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/trace"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

const (
	// docContextBudgetChars is the text a summary or comparison sends,
	// split equally between its documents (about 6k tokens in total).
	docContextBudgetChars = 24000
	// outlineShare caps the outline at this fraction of a document's share.
	outlineShare = 8
	// relevantShare is the fraction of a long document's share that a
	// comparison fills with the passages that best match the question; the
	// rest are excerpts spread across the document.
	relevantShare = 3
	// compareHitsPerDoc is how many search hits per document a comparison
	// asks for.
	compareHitsPerDoc = 6
	// excerptGap separates excerpts that are not next to each other.
	excerptGap = "\n[…]\n"
)

// Task notes put before the context, so the answer model knows what it was
// given and does not present excerpts as the whole document.
const (
	taskSummarizeWhole  = "Task: summarize the document below for the user. Its complete text is included."
	taskSummarizePart   = "Task: summarize the document below for the user. It is too long to include whole, so you get its outline (all section headings, in order) and excerpts spread across it. Cover the document's structure from the outline, and say in one short sentence that the summary is based on excerpts."
	taskSummarizeStored = "Task: summarize the document below for the user. It is too long to include whole, so you get its summary and a summary of each of its parts, in order, written from its full text. Base your answer on them; do not mention that you were given summaries."
	taskCompare         = "Task: the question is about several documents. Each source below is one document: its complete text, or, for a long document, its summary and part summaries (or its outline and excerpts) plus the passages that best match the question. Answer for each document, then compare or combine them as the question asks: state the differences and similarities the sources give, without ranking the documents or judging which is better, unless a source does. Cite each point with its document's source number."
)

// docSource is the context gathered for one document.
type docSource struct {
	doc      catalogDoc
	text     string
	complete bool   // the whole document, not a summary or excerpts
	match    string // document, summary or excerpts (the result's MatchType)
	first    *models.Chunk
}

// storedSummaryText is the context for a long document that was summarized
// at ingest: its summary, the summary of each part, and, for a comparison,
// the passages that best match the question, within budget. It returns ""
// when the document has no summary (ingested before summaries, or the
// summary stage failed), so the caller falls back to excerpts.
func (s *ChatService) storedSummaryText(ctx context.Context, doc catalogDoc, hits []*vectorstore.SearchResult, budget int) string {
	if s.summaries == nil || doc.Summary == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("Summary of the whole document:\n" + doc.Summary + "\n")
	add := func(part string) bool {
		if b.Len()+len(part) > budget {
			return false
		}
		b.WriteString(part)
		return true
	}

	// The matching passages go before the part summaries, so a comparison
	// keeps them when the parts do not all fit.
	if len(hits) > 0 {
		add("\nPassages that best match the question:\n")
		for _, h := range hits {
			if !add("- " + strings.TrimSpace(h.Content) + "\n") {
				break
			}
		}
	}
	sections, err := s.summaries.ListSections(ctx, doc.ID)
	if err != nil {
		trace.Logf(ctx, "Section summaries of %s unavailable: %v", doc.ID, err)
	}
	if len(sections) > 0 {
		add("\nSummary of each part, in order:\n")
		for _, sec := range sections {
			head := fmt.Sprintf("\n## Part %d", sec.Seq+1)
			if sec.Title != "" {
				head += ": " + sec.Title
			}
			if !add(head + "\n" + sec.Summary + "\n") {
				add(excerptGap)
				break
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// gatherDocuments fills the context for a summary or a comparison: one
// source per planned document, each within an equal share of the budget.
func (s *ChatService) gatherDocuments(ctx context.Context, pCtx *chatPipelineContext, plan *QueryPlan) {
	if s.chunkRepo == nil || len(plan.DocumentIDs) == 0 {
		return
	}
	titles := map[string]catalogDoc{}
	for _, d := range pCtx.catalog {
		titles[d.ID] = d
	}

	// A comparison also uses the passages that best answer the question:
	// one scoped search across all its documents, split per document below.
	hitsByDoc := map[string][]*vectorstore.SearchResult{}
	if plan.Op == PlanCompare && s.searchSvc != nil {
		hits, err := s.searchSvc.HybridSearchInDocs(ctx, plan.Query, pCtx.request.KnowledgeBaseIDs,
			plan.DocumentIDs, compareHitsPerDoc*len(plan.DocumentIDs))
		if err != nil {
			trace.Logf(ctx, "Comparison search failed (using excerpts only): %v", err)
		}
		for _, h := range hits {
			hitsByDoc[h.DocumentID] = append(hitsByDoc[h.DocumentID], h)
		}
	}

	share := docContextBudgetChars / len(plan.DocumentIDs)
	var sources []docSource
	for _, id := range plan.DocumentIDs {
		chunks, err := s.chunkRepo.ListByDocumentID(ctx, id)
		if err != nil || len(chunks) == 0 {
			trace.Logf(ctx, "Document %s has no readable chunks: %v", id, err)
			continue
		}
		doc := titles[id]
		if doc.ID == "" {
			doc = catalogDoc{ID: id}
		}
		src := docSource{doc: doc, first: chunks[0], match: "document"}
		if whole := joinChunks(chunks); len(whole) <= share {
			src.text, src.complete = whole, true
		} else if text := s.storedSummaryText(ctx, doc, hitsByDoc[id], share); text != "" {
			src.text, src.match = text, "summary"
		} else {
			src.text, src.match = excerptDocument(chunks, hitIDs(hitsByDoc[id]), share), "excerpts"
		}
		trace.Logf(ctx, "Context for %q: %d chars (%s, %d chunks)", doc.Title, len(src.text), src.match, len(chunks))
		sources = append(sources, src)
	}

	pCtx.rerankResults = pCtx.rerankResults[:0]
	allComplete, anyExcerpts := true, false
	for _, src := range sources {
		allComplete = allComplete && src.complete
		anyExcerpts = anyExcerpts || src.match == "excerpts"
		pCtx.rerankResults = append(pCtx.rerankResults, &vectorstore.SearchResult{
			ID:              src.first.ID,
			ChunkID:         src.first.ID,
			Content:         src.text,
			Score:           1,
			OriginalScore:   1,
			DocumentID:      src.doc.ID,
			KnowledgeBaseID: src.first.KnowledgeBaseID,
			MatchType:       src.match,
		})
	}

	switch {
	case plan.Op == PlanCompare:
		pCtx.taskNote = taskCompare
	case allComplete:
		pCtx.taskNote = taskSummarizeWhole
	case !anyExcerpts:
		pCtx.taskNote = taskSummarizeStored
	default:
		pCtx.taskNote = taskSummarizePart
	}
	if len(sources) > 1 && plan.Op == PlanSummarize {
		pCtx.taskNote += " There is one source per document: summarize each one under its own heading."
	}
}

// joinChunks returns the document's text: its chunks in order, without the
// overlap between neighbours.
func joinChunks(chunks []*models.Chunk) string {
	var text string
	for _, c := range chunks {
		text = concatNoOverlap(text, c.Content)
	}
	return text
}

func hitIDs(hits []*vectorstore.SearchResult) []string {
	ids := make([]string, 0, len(hits))
	for _, h := range hits {
		ids = append(ids, resultChunkID(h))
	}
	return ids
}

// excerptDocument fits a long document into budget characters: its outline
// (the distinct section headings, in order), the chunks in relevant (best
// first, up to a third of the budget), then chunks spread evenly across the
// document. The chosen chunks are printed in document order, with a gap
// mark where text was skipped. chunks must be in chunk_index order.
func excerptDocument(chunks []*models.Chunk, relevant []string, budget int) string {
	var b strings.Builder

	outline := documentOutline(chunks)
	if len(outline) > 0 {
		b.WriteString("Outline (section headings, in order):\n")
		limit := budget / outlineShare
		for i, h := range outline {
			line := "- " + h + "\n"
			if b.Len()+len(line) > limit {
				fmt.Fprintf(&b, "- … and %d more sections\n", len(outline)-i)
				break
			}
			b.WriteString(line)
		}
		b.WriteString("\n")
	}
	b.WriteString("Excerpts (in document order; [ … ] marks skipped text):\n")

	left := budget - b.Len()
	picked := map[int]bool{} // positions in chunks
	take := func(pos int) bool {
		if picked[pos] || len(chunks[pos].Content)+len(excerptGap) > left {
			return false
		}
		picked[pos] = true
		left -= len(chunks[pos].Content) + len(excerptGap)
		return true
	}

	pos := make(map[string]int, len(chunks))
	for i, c := range chunks {
		pos[c.ID] = i
	}
	relevantLeft := left / relevantShare
	for _, id := range relevant {
		p, ok := pos[id]
		if !ok || len(chunks[p].Content) > relevantLeft {
			continue
		}
		if take(p) {
			relevantLeft -= len(chunks[p].Content)
		}
	}

	// Spread: section openings first, so every part of the document is
	// represented; then any chunk, in an order that keeps halving the gaps.
	var openings []int
	last := "\x00"
	for i, c := range chunks {
		if sec := sectionFromMetadata(c.Metadata); sec != last {
			openings = append(openings, i)
			last = sec
		}
	}
	if len(openings) > 1 {
		for _, i := range spreadOrder(len(openings)) {
			take(openings[i])
		}
	}
	for _, i := range spreadOrder(len(chunks)) {
		take(i)
	}

	order := make([]int, 0, len(picked))
	for p := range picked {
		order = append(order, p)
	}
	sort.Ints(order)
	for i, p := range order {
		switch {
		case i == 0 && p > 0:
			b.WriteString(strings.TrimPrefix(excerptGap, "\n"))
		case i > 0 && p != order[i-1]+1:
			b.WriteString(excerptGap)
		case i > 0:
			b.WriteString("\n")
		}
		b.WriteString(chunks[p].Content)
	}
	if len(order) > 0 && order[len(order)-1] < len(chunks)-1 {
		b.WriteString(strings.TrimSuffix(excerptGap, "\n"))
	}
	return b.String()
}

// documentOutline returns the distinct section headings in order of first
// appearance.
func documentOutline(chunks []*models.Chunk) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range chunks {
		if sec := strings.TrimSpace(sectionFromMetadata(c.Metadata)); sec != "" && !seen[sec] {
			seen[sec] = true
			out = append(out, sec)
		}
	}
	return out
}

// spreadOrder returns 0..n-1 ordered so that every prefix is spread evenly
// over the range: 0, n/2, n/4, 3n/4, … (the van der Corput sequence). Taking
// items in this order until the budget runs out samples the whole document
// instead of only its start.
func spreadOrder(n int) []int {
	if n <= 0 {
		return nil
	}
	size := 1
	for size < n {
		size <<= 1
	}
	width := bits.Len(uint(size)) - 1
	order := make([]int, 0, n)
	seen := make([]bool, n)
	for i := 0; i < size; i++ {
		r := int(bits.Reverse(uint(i)) >> (bits.UintSize - width))
		if width == 0 {
			r = 0
		}
		p := r * n / size
		if !seen[p] {
			seen[p] = true
			order = append(order, p)
		}
	}
	for p := 0; p < n; p++ { // integer rounding can skip a few
		if !seen[p] {
			order = append(order, p)
		}
	}
	return order
}

// replyDirectly answers without retrieval or a model call (a clarifying
// question) and saves the turn like any other answer. Follow-ups go in the
// same :::followups block the answer model writes, so the UI shows them as
// buttons and StripFollowups keeps them out of later history.
func (s *ChatService) replyDirectly(ctx context.Context, pCtx *chatPipelineContext, text string, followups []string) error {
	if len(followups) > 0 {
		text += "\n\n" + FollowupsMarker + "\n- " + strings.Join(followups, "\n- ")
	}
	pCtx.response.WriteString(text)
	pCtx.eventBus.Emit(ctx, event.Event{Type: event.EventChatStream, Data: event.StreamData{Content: text}})
	pCtx.eventBus.Emit(ctx, event.Event{Type: event.EventChatComplete, Data: event.StreamData{Done: true}})
	if err := s.saveMessages(context.Background(), pCtx); err != nil {
		trace.Logf(ctx, "Failed to save messages: %v", err)
	}
	return nil
}

// planThinking is the progress line shown while a plan's context is read.
func planThinking(plan *QueryPlan, catalog []catalogDoc) string {
	names := map[string]string{}
	for _, d := range catalog {
		names[d.ID] = d.Title
	}
	var titles []string
	for _, id := range plan.DocumentIDs {
		if t := names[id]; t != "" {
			titles = append(titles, t)
		}
	}
	what := "the documents"
	if len(titles) > 0 {
		what = strings.Join(titles, ", ")
	}
	if plan.Op == PlanCompare {
		return "Comparing " + what
	}
	return "Reading " + what
}
