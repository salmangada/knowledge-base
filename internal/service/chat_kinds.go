package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/trace"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// questionKind is one way to handle a message. To add one, give it a PlanOp
// and list it in questionKinds: the planner then offers it and answer runs it.
type questionKind struct {
	op   PlanOp
	when string // tells the planner when to choose it
	// gather collects what the answer is written from. It returns true when
	// it replied itself, so no answer is to be written.
	gather func(*ChatService, context.Context, *chatPipelineContext) (replied bool, err error)
	// noDocuments: the plan is complete without choosing documents.
	noDocuments bool
}

func questionKinds() []questionKind {
	return []questionKind{
		{
			op:     PlanLookup,
			when:   "the question asks for specific facts, explanations or details. They will be searched for.",
			gather: (*ChatService).gatherLookup,
		},
		{
			op:     PlanSummarize,
			when:   "the question asks for a summary, an overview or the main points of one or more whole documents.",
			gather: (*ChatService).gatherWholeDocuments,
		},
		{
			op:     PlanCompare,
			when:   "the question asks what several documents say together, how they differ, or to compare them.",
			gather: (*ChatService).gatherWholeDocuments,
		},
		{
			op:     PlanClarify,
			when:   `the question refers to a document ("the doc", "this file") and it is unclear which one is meant.`,
			gather: (*ChatService).askWhichDocument,
		},
		{
			op:          PlanConversation,
			when:        "the user wants an earlier answer shortened, reworded, translated, simplified or repeated, asks what was said before, or just makes a remark.",
			gather:      (*ChatService).gatherConversation,
			noDocuments: true,
		},
		{
			op:          PlanUnclear,
			when:        "the message has no meaning: random letters or signs, or words that ask and tell nothing. An unknown name or topic, or a typo, is a lookup.",
			gather:      (*ChatService).askToRephrase,
			noDocuments: true,
		},
	}
}

// kindOf returns the kind for op; an unknown one is a lookup.
func kindOf(op PlanOp) questionKind {
	kinds := questionKinds()
	if i := slices.IndexFunc(kinds, func(k questionKind) bool { return k.op == op }); i >= 0 {
		return kinds[i]
	}
	return kinds[0]
}

// kindLines lists the kinds for the planner.
func kindLines() string {
	var b strings.Builder
	for _, k := range questionKinds() {
		b.WriteString(`- "` + string(k.op) + `": ` + k.when + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// gatherLookup searches. When nothing is found it says so: the model never
// answers from memory or from an earlier question's sources.
func (s *ChatService) gatherLookup(ctx context.Context, pCtx *chatPipelineContext) (bool, error) {
	if err := s.runLookup(ctx, pCtx); err != nil {
		return false, err
	}
	if len(pCtx.rerankResults) == 0 && len(pCtx.request.KnowledgeBaseIDs) > 0 {
		return true, s.replyNothingFound(ctx, pCtx)
	}
	return false, nil
}

// gatherWholeDocuments reads the planned documents for a summary or a
// comparison, or searches when none of them can be read.
func (s *ChatService) gatherWholeDocuments(ctx context.Context, pCtx *chatPipelineContext) (bool, error) {
	emitThinking(ctx, pCtx.eventBus, planThinking(pCtx.plan, pCtx.catalog))
	s.gatherDocuments(ctx, pCtx, pCtx.plan)
	if len(pCtx.rerankResults) > 0 {
		return false, nil
	}
	trace.Logf(ctx, "No document context gathered; falling back to lookup")
	pCtx.taskNote = ""
	return s.gatherLookup(ctx, pCtx)
}

func (s *ChatService) askWhichDocument(ctx context.Context, pCtx *chatPipelineContext) (bool, error) {
	return true, s.replyDirectly(ctx, pCtx, pCtx.plan.Clarify, pCtx.plan.Followups)
}

const (
	taskConversation = "Task: the user's message is about this conversation, not a new question. Do what it asks with your earlier answers: shorten, reword, translate, simplify or repeat them, or reply to the remark. Keep their facts and add none; when the message needs a fact that is not there, or you cannot tell what it asks, say so."
	lastAnswerNote   = "\n\nYour last answer, with its source numbers. Keep the number after each statement you keep:\n"
)

// gatherConversation gives the model its last answer with the citations, and
// the user that answer's sources. Nothing is searched, so nothing is added.
// Small talk needs neither.
func (s *ChatService) gatherConversation(_ context.Context, pCtx *chatPipelineContext) (bool, error) {
	if isSmallTalk(pCtx.request.Query) {
		return false, nil
	}
	pCtx.taskNote = taskConversation
	if n := len(pCtx.rawMessages); n > 0 {
		last := pCtx.rawMessages[n-1]
		if json.Unmarshal([]byte(last.References), &pCtx.references) == nil && len(pCtx.references) > 0 {
			pCtx.taskNote += lastAnswerNote + StripFollowups(last.Content)
		}
	}
	return false, nil
}

// askToRephrase says that the message was not understood, unless a passage
// has all its words: then the documents know what the planner did not.
func (s *ChatService) askToRephrase(ctx context.Context, pCtx *chatPipelineContext) (bool, error) {
	reply := notUnderstood
	if words := ownWords(pCtx.request.Query); len(words) > 0 && s.search(ctx, pCtx) == nil {
		if slices.ContainsFunc(pCtx.searchResults, func(r *vectorstore.SearchResult) bool { return hasEveryWord(words, r.Content) }) {
			pCtx.plan.Op = PlanLookup
			return s.gatherLookup(ctx, pCtx)
		}
		where, _ := s.kbNames(ctx, pCtx.request.KnowledgeBaseIDs, "your knowledge base")
		reply += " and found nothing about it in " + where
	}
	return true, s.replyDirectly(ctx, pCtx, reply+". Please ask it in other words.", nil)
}

// notUnderstood starts the reply to a message without a meaning.
const notUnderstood = "I didn't understand that"

// withoutUnclear leaves out the turns that were not understood: they say
// nothing about what "it" is in the next question.
func withoutUnclear(messages []*models.Message) []*models.Message {
	var kept []*models.Message
	for _, m := range messages {
		if n := len(kept); n > 0 && m.Role == models.RoleAssistant && kept[n-1].Role == models.RoleUser && strings.HasPrefix(m.Content, notUnderstood) {
			kept = kept[:n-1]
			continue
		}
		kept = append(kept, m)
	}
	return kept
}
