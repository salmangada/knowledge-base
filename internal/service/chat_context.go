package service

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/salman/knowledge-base/internal/trace"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

const (
	// matchHistory marks a source carried over from the previous answer.
	matchHistory = "history"
	// maxHistoryRefs caps how many sources of the previous answer are carried
	// into a follow-up question. They are a hint for continuity, not results.
	maxHistoryRefs = 2
	// historyScoreFactor puts carried-over sources below every fresh result:
	// their score is this fraction of the lowest fresh score.
	historyScoreFactor = 0.9

	// A document whose chunks add up to at most wholeDocMaxChunks chunks and
	// wholeDocMaxChars characters is sent to the model whole, in order, instead
	// of as the few fragments that ranked best (resumes, one-page policies…).
	wholeDocMaxChunks = 12
	wholeDocMaxChars  = 8000
	// wholeDocBudgetChars caps the text added this way across one answer.
	wholeDocBudgetChars = 16000
)

// addHistoryReferences carries up to maxHistoryRefs sources of the previous
// answer that are about this question into its candidates, for follow-ups
// like "and where does he work now?". A chunk the search already found is
// skipped (the fresh copy wins).
func (s *ChatService) addHistoryReferences(ctx context.Context, pCtx *chatPipelineContext) {
	fresh := make(map[string]bool, len(pCtx.searchResults))
	minFresh := 0.0
	for i, r := range pCtx.searchResults {
		fresh[resultChunkID(r)] = true
		if i == 0 || r.OriginalScore < minFresh {
			minFresh = r.OriginalScore
		}
	}
	want := slices.DeleteFunc(lastAnswerChunkIDs(pCtx.rawMessages), func(id string) bool { return fresh[id] })

	about := pCtx.subject()
	added := 0
	for _, r := range s.earlierSources(ctx, pCtx, want) {
		if added == maxHistoryRefs {
			break
		}
		if !about.in(sourceHeader(0, "", r) + r.Content) {
			continue
		}
		r.Score = minFresh * historyScoreFactor
		r.OriginalScore = r.Score
		pCtx.searchResults = append(pCtx.searchResults, r)
		added++
	}
	if added > 0 {
		trace.Logf(ctx, "Added %d history references from previous turn", added)
	}
}

// earlierSources loads the chunks of an earlier answer, in the order of ids.
// The saved references hold only a clipped preview, so the full text is read
// again. Only chunks of the knowledge bases selected for this question count.
func (s *ChatService) earlierSources(ctx context.Context, pCtx *chatPipelineContext, ids []string) []*vectorstore.SearchResult {
	if len(ids) == 0 || s.chunkRepo == nil {
		return nil
	}
	chunks, err := s.chunkRepo.ListByIDs(ctx, ids)
	if err != nil {
		trace.Logf(ctx, "History references: could not load chunks: %v", err)
		return nil
	}
	byID := make(map[string]*models.Chunk, len(chunks))
	for _, c := range chunks {
		byID[c.ID] = c
	}
	var out []*vectorstore.SearchResult
	for _, id := range ids {
		c, ok := byID[id]
		if !ok || strings.TrimSpace(c.Content) == "" || !slices.Contains(pCtx.request.KnowledgeBaseIDs, c.KnowledgeBaseID) {
			continue // deleted since, or from a knowledge base not selected now
		}
		out = append(out, &vectorstore.SearchResult{
			ID:              c.ID,
			Content:         c.Content,
			DocumentID:      c.DocumentID,
			KnowledgeBaseID: c.KnowledgeBaseID,
			ChunkID:         c.ID,
			ChunkIndex:      c.ChunkIndex,
			MatchType:       matchHistory,
			Metadata:        c.Metadata,
		})
	}
	return out
}

// lastAnswerChunkIDs returns the distinct chunks the most recent answer with
// references cites, in the order it cites them; all its references when it
// cites none.
func lastAnswerChunkIDs(msgs []*models.Message) []string {
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if msg.Role != models.RoleAssistant || msg.References == "" || msg.References == "[]" {
			continue
		}
		var refs []struct {
			ChunkID string `json:"chunk_id"`
		}
		if err := json.Unmarshal([]byte(msg.References), &refs); err != nil {
			log.Printf("Failed to parse history references: %v", err)
			return nil
		}
		cited := refs[:0:0]
		for _, n := range citedNumbers(StripFollowups(msg.Content)) {
			if n >= 1 && n <= len(refs) {
				cited = append(cited, refs[n-1])
			}
		}
		if len(cited) > 0 {
			refs = cited
		}
		seen := map[string]bool{}
		var ids []string
		for _, r := range refs {
			if r.ChunkID != "" && !seen[r.ChunkID] {
				seen[r.ChunkID] = true
				ids = append(ids, r.ChunkID)
			}
		}
		return ids
	}
	return nil
}

func resultChunkID(r *vectorstore.SearchResult) string {
	if r.ChunkID != "" {
		return r.ChunkID
	}
	return r.ID
}

// expandSmallDocuments replaces the fragments of a short document with the
// whole document, in chunk order, so questions about it ("current employer",
// "total experience") see every line rather than the 1–2 chunks that ranked
// best. The whole document takes the place of its first fragment and keeps
// that document's best score. Longer documents are left as they are.
func (s *ChatService) expandSmallDocuments(ctx context.Context, pCtx *chatPipelineContext) {
	if len(pCtx.rerankResults) == 0 || s.chunkRepo == nil {
		return
	}
	best := map[string]float64{}
	for _, r := range pCtx.rerankResults {
		if r.DocumentID == "" {
			continue
		}
		if sc, ok := best[r.DocumentID]; !ok || r.Score > sc {
			best[r.DocumentID] = r.Score
		}
	}

	whole := map[string]*vectorstore.SearchResult{}
	tried := map[string]bool{}
	budget := wholeDocBudgetChars
	out := make([]*vectorstore.SearchResult, 0, len(pCtx.rerankResults))
	for _, r := range pCtx.rerankResults {
		doc := r.DocumentID
		if doc == "" {
			out = append(out, r)
			continue
		}
		if !tried[doc] {
			tried[doc] = true
			if text, ok := s.wholeDocumentText(ctx, doc, budget); ok {
				budget -= len(text)
				w := *r
				w.Content, w.Hit = text, ""
				w.Score = best[doc]
				w.MatchType = matchDocument
				whole[doc] = &w
				out = append(out, &w)
				trace.Logf(ctx, "Using whole document %s (%d chars) as context", doc, len(text))
				continue
			}
		}
		if whole[doc] != nil {
			continue // already covered by the whole document
		}
		out = append(out, r)
	}
	pCtx.rerankResults = out
}

// wholeDocumentText returns the document's full text when it is small enough
// to send whole and fits within budget.
func (s *ChatService) wholeDocumentText(ctx context.Context, docID string, budget int) (string, bool) {
	chunks, err := s.chunkRepo.ListByDocumentID(ctx, docID)
	if err != nil || len(chunks) == 0 || len(chunks) > wholeDocMaxChunks {
		return "", false
	}
	var text string
	var prev *models.Chunk
	for _, c := range chunks { // ListByDocumentID returns chunk_index order
		text = appendChunk(text, prev, c)
		prev = c
		if len(text) > wholeDocMaxChars || len(text) > budget {
			return "", false
		}
	}
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	return text, true
}

// withTodayDate appends today's date to the system prompt so the model can
// turn "September 2022 – Present" into a duration and tell current facts
// from past ones.
func withTodayDate(systemPrompt string, now time.Time) string {
	return strings.TrimRight(systemPrompt, "\n") + fmt.Sprintf(
		"\n\nToday's date is %s. A period in the sources that ends in \"Present\", \"Current\" or \"Now\" runs up to today: use this date to work out durations and to tell what is current from what is past.",
		now.Format("2 January 2006"))
}
