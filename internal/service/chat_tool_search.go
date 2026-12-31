package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/trace"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

const (
	searchToolName = "search_knowledge_base"
	// maxLookUpHits is how many new hits one call adds to the sources.
	maxLookUpHits = 8
	// maxLookUpChars caps the query the model writes.
	maxLookUpChars = 400
)

const searchToolRule = `If the knowledge above states what the question asks, answer now. If a fact is missing and belongs to another thing that a source names, you must call ` + searchToolName + ` for that thing first, by its exact name only. The thing the user named was already searched for.
Do not mention the search or these notes in the answer.`

// leadRule replaces searchToolRule when the app knows what the missing fact
// may be about.
const leadRule = `Before you write, decide: does the question ask for anything about %s, such as who owns it or where it is? Then the knowledge above does not answer it yet: you must call ` + searchToolName + ` with that name and the missing fact first. Otherwise answer now.
Do not mention the search or these notes in the answer.`

// noLead answers a search that the question gives no reason for.
const noLead = `Not searched: this is not about something new that a source about the user's question names. If such a source names what has the missing fact, search for that, by its own name only. Otherwise answer now and say what is not stated.`

// searchTool lets the model search the chat's knowledge bases once more.
func (s *ChatService) searchTool(pCtx *chatPipelineContext) chatTool {
	rule := searchToolRule
	if leads := pCtx.evidence.leads; len(leads) > 0 {
		rule = fmt.Sprintf(leadRule, strings.Join(leads, " or "))
	}
	return chatTool{
		Tool: llm.Tool{
			Name:        searchToolName,
			Description: "Searches the user's documents for a fact that the retrieved knowledge does not state. Returns more numbered sources, to cite like the others.",
			Parameters: json.RawMessage(`{
				"type": "object",
				"properties": {"query": {"type": "string", "description": "A short question about the missing fact, with the exact name of the thing it is about and no other names"}},
				"required": ["query"],
				"additionalProperties": false
			}`),
		},
		rule: rule,
		refuse: func(args string) string {
			if query := lookUpQuery(args); query != "" && !pCtx.subject().leadsTo(query, pCtx.sources()) {
				return noLead
			}
			return ""
		},
		run: func(ctx context.Context, args string) string { return s.lookUp(ctx, pCtx, args) },
	}
}

// lookUpQuery is the query in a call's arguments, "" when they have none.
func lookUpQuery(args string) string {
	var in struct {
		Query string `json:"query"`
	}
	if json.Unmarshal([]byte(args), &in) != nil {
		return ""
	}
	return truncate(strings.TrimSpace(in.Query), maxLookUpChars)
}

// lookUp runs one search for the model. What is new joins the chat's sources
// under the next numbers; the numbers so far stay the same.
func (s *ChatService) lookUp(ctx context.Context, pCtx *chatPipelineContext, args string) string {
	query := lookUpQuery(args)
	if query == "" {
		return `Nothing was searched: the call needs {"query": "what to look up"}.`
	}

	pCtx.usedTool(ctx, searchToolName, query)
	emitThinking(ctx, pCtx.eventBus, "Looking up: "+query)
	found, err := s.searchSvc.HybridSearchInDocs(ctx, query, pCtx.request.KnowledgeBaseIDs, pCtx.request.DocumentIDs, s.config.Conversation.EmbeddingTopK)
	trace.Logf(ctx, "Look-up returned %d results for query: %q (error: %v)", len(found), query, err)
	if err != nil {
		return "The search failed. Answer with the sources you have, and say what they do not state."
	}

	fresh, known := pCtx.newHits(found)
	more := &chatPipelineContext{request: pCtx.request, rerankResults: fresh}
	s.assembleContext(ctx, more)
	before := len(pCtx.rerankResults)
	pCtx.rerankResults = append(slices.Clip(pCtx.rerankResults), more.rerankResults...)
	s.sendReferences(ctx, pCtx)

	result := fmt.Sprintf("Sources found for %q:\n\n%s", query, pCtx.sourcesText(before))
	if len(more.rerankResults) == 0 {
		result = fmt.Sprintf("Nothing new was found for %q.", query)
	}
	if known != "" {
		result = strings.TrimRight(result, "\n") + "\n\nThis search also found sources you already have: " + known + "."
	}
	return result
}

// newHits returns the best hits that are not in the sources yet, and the
// numbers of the sources that hold the others, such as "[2], [5]".
func (p *chatPipelineContext) newHits(found []*vectorstore.SearchResult) (fresh []*vectorstore.SearchResult, known string) {
	var numbers []string
	for _, hit := range found {
		if len(fresh) == maxLookUpHits {
			break
		}
		at := slices.IndexFunc(p.rerankResults, func(r *vectorstore.SearchResult) bool {
			return hit.ChunkID != "" && r.ChunkID == hit.ChunkID ||
				r.MatchType == matchDocument && r.DocumentID == hit.DocumentID ||
				strings.Contains(r.Content, hit.Content)
		})
		if at < 0 {
			fresh = append(fresh, hit)
		} else if n := fmt.Sprintf("[%d]", at+1); !slices.Contains(numbers, n) {
			numbers = append(numbers, n)
		}
	}
	return fresh, strings.Join(numbers, ", ")
}
