package service

import (
	"context"
	"slices"
	"strings"

	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/trace"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// The check line gives models without tool support a second search. Those with
// it use the search tool (chat_tool_search.go).

// checkMarker starts the first line of a reply when a second search is on
// offer: the fact the question needs, and whether the sources state it.
const checkMarker = ":::check"

// checkRule follows the question when a second search is on offer. The model
// only fills in the line; followUpQuery decides, so an ordinary question stays
// at one model call.
const checkRule = `Start your reply with one line in this form, then write the answer below it:
` + checkMarker + ` <what the knowledge says about the thing the user names> -> <the fact still needed, as a question> | <stated or not stated>

Example: "Where is the supplier of part P7 based?"
- The knowledge says only that Acme-West supplies P7:
` + checkMarker + ` P7 is supplied by Acme-West -> Where is Acme-West based? | not stated
- It also says that Acme-West is in Lyon:
` + checkMarker + ` P7 is supplied by Acme-West -> Where is Acme-West based? | stated
"stated" is only for a fact given about exactly that name; a fact about another thing does not count.

The line is not shown to the user, so the answer must be complete without it.`

// maxCheckChars caps the check line; a longer one is not a check.
const maxCheckChars = 400

// offerSecondSearch reports whether this answer may lead to another search,
// by tool or check line: only for a lookup in a knowledge base that found
// something about the subject. Otherwise there is no lead to follow.
func (s *ChatService) offerSecondSearch(pCtx *chatPipelineContext) bool {
	return s.config.Conversation.EnableSecondSearch &&
		pCtx.secondSearch == "" &&
		pCtx.plan != nil && pCtx.plan.Op == PlanLookup &&
		pCtx.kbType != "resume" && // its profiles are already in the context
		len(pCtx.request.KnowledgeBaseIDs) > 0 &&
		slices.ContainsFunc(pCtx.sources(), pCtx.subject().in)
}

// answerWithCheck streams the answer behind the check line. When that calls
// for a second search, nothing is shown and pCtx.secondSearch is set.
func (s *ChatService) answerWithCheck(ctx context.Context, pCtx *chatPipelineContext, client llm.Client, messages []llm.Message, opts llm.Options) error {
	messages = pCtx.endQuestion(messages, checkRule)

	streamCtx, stop := context.WithCancel(ctx)
	defer stop()
	stream, err := client.ChatStream(streamCtx, messages, opts)
	if err != nil {
		return err
	}
	done := false
	var filter checkFilter
	for chunk := range stream {
		if chunk.Error != nil {
			return chunk.Error
		}
		done = done || chunk.Done
		text, check := filter.add(chunk.Content, false)
		if s.wantsSecondSearch(ctx, pCtx, check) {
			pCtx.takeBack(ctx)
			go func() { // the rest is not needed; let the provider finish
				for range stream {
				}
			}()
			return nil
		}
		pCtx.show(ctx, text)
	}
	if !done && ctx.Err() != nil {
		return ctx.Err() // some providers end a cancelled stream without an error
	}
	text, check := filter.add("", true)
	if s.wantsSecondSearch(ctx, pCtx, check) {
		pCtx.takeBack(ctx)
	} else {
		pCtx.show(ctx, text)
	}
	return nil
}

// wantsSecondSearch sets pCtx.secondSearch when the check line calls for it.
func (s *ChatService) wantsSecondSearch(ctx context.Context, pCtx *chatPipelineContext, check string) bool {
	if check == "" {
		return false
	}
	pCtx.secondSearch = followUpQuery(check, pCtx.subject(), pCtx.sources())
	trace.Logf(ctx, "Answer check: %q, second search: %q", check, pCtx.secondSearch)
	return pCtx.secondSearch != ""
}

// followUpQuery returns the search a check line calls for: its fact is not
// stated and follows a lead in the sources.
func followUpQuery(check string, about subject, sources []string) string {
	cut := strings.LastIndex(check, "|")
	if cut < 0 || !strings.Contains(strings.ToLower(check[cut:]), "not stated") {
		return ""
	}
	fact := check[:cut]
	if i := strings.LastIndex(fact, "->"); i >= 0 {
		fact = fact[i+len("->"):]
	}
	fact = strings.Trim(strings.ReplaceAll(fact, "**", ""), " \t\"'`<>*")
	if !about.leadsTo(fact, sources) {
		return ""
	}
	return fact
}

// searchAgain runs the second search and rebuilds the context from both, each
// one's best hits first. When it finds nothing, the context stays as it was.
func (s *ChatService) searchAgain(ctx context.Context, pCtx *chatPipelineContext) {
	query := pCtx.secondSearch
	pCtx.usedTool(ctx, searchToolName, query)
	emitThinking(ctx, pCtx.eventBus, "Looking up: "+query)
	found, err := s.searchSvc.HybridSearchInDocs(ctx, query, pCtx.request.KnowledgeBaseIDs, pCtx.request.DocumentIDs, s.config.Conversation.EmbeddingTopK)
	trace.Logf(ctx, "Second search returned %d results for query: %q (error: %v)", len(found), query, err)
	if err != nil || len(found) == 0 {
		return
	}
	lists := [][]*vectorstore.SearchResult{pCtx.searchResults, found}
	best := append(bestOfEach(lists), pCtx.bestOfParts...)
	pCtx.rerankResults = keepFirst(fuseRRF(lists...), best)
	s.assembleContext(ctx, pCtx)
}

// checkFilter takes the check line out of a reply while it streams. Small
// models often write it last instead of first.
type checkFilter struct {
	held    string // the start of a line that may become the check line
	inLine  bool   // the current line is an ordinary one
	started bool   // some text was let through
}

// add takes the next piece of the reply. It returns the text to show now and
// the check line, once that is complete.
func (f *checkFilter) add(piece string, ended bool) (text, check string) {
	f.held += piece
	for f.held != "" {
		if !f.inLine {
			line, rest, state := f.checkLine(ended)
			if state == waiting {
				break
			}
			if state == found {
				check, f.held = line, rest
				continue
			}
		}
		line, rest, complete := strings.Cut(f.held, "\n")
		if complete {
			line += "\n"
		}
		text += line
		f.held, f.inLine, f.started = rest, !complete, true
	}
	return text, check
}

type checkState int

const (
	ordinary checkState = iota
	waiting             // too short to tell
	found
)

// checkLine looks for the check line at the start of f.held. After the first
// line it must have its verdict, as the text may be about such a line.
func (f *checkFilter) checkLine(ended bool) (line, rest string, state checkState) {
	around := " \t\r*`"
	if !f.started {
		around += "\n"
	}
	start := strings.TrimLeft(f.held, around)
	line, isCheck := strings.CutPrefix(start, checkMarker)
	if !isCheck {
		if !ended && strings.HasPrefix(checkMarker, start) {
			return "", "", waiting
		}
		return "", "", ordinary
	}
	line, rest, complete := strings.Cut(line, "\n")
	switch {
	case !complete && !ended && len(line) <= maxCheckChars:
		return "", "", waiting
	case f.started && !strings.Contains(line, "|"):
		return "", "", ordinary
	case !f.started:
		rest = strings.TrimLeft(rest, " \t\r\n")
	}
	return strings.TrimSpace(line), rest, found
}
