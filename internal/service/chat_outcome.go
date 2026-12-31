package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/trace"
)

// saveTimeout bounds the writes that continue after the client has left.
const saveTimeout = 5 * time.Second

// saveQuestion stores the user's message before it is answered, moves the
// session to the top of the list and, on its first message, names it. It fails
// only when the question it should replace is no longer the last one.
func (s *ChatService) saveQuestion(ctx context.Context, pCtx *chatPipelineContext) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()

	question := &models.Message{
		ID:         uuid.New().String(),
		SessionID:  pCtx.request.SessionID,
		Role:       models.RoleUser,
		Content:    pCtx.request.Query,
		References: "[]",
		Status:     models.MessageComplete,
	}
	if old := pCtx.request.Replace; old != "" {
		if err := s.messageRepo.ReplaceTurn(ctx, old, question); errors.Is(err, repository.ErrNotFound) {
			return ErrNotLastQuestion
		} else if err != nil {
			return fmt.Errorf("replace question: %w", err)
		}
		pCtx.questionID = question.ID
	} else if err := s.messageRepo.Create(ctx, question); err != nil {
		trace.Logf(ctx, "Failed to save the question: %v", err)
	} else {
		pCtx.questionID = question.ID
	}

	session, err := s.sessionRepo.GetByID(ctx, pCtx.request.SessionID)
	if err != nil {
		return nil
	}
	// Asking the first question again keeps a title the user chose.
	named := pCtx.replaced != nil && session.Title != chatTitle(pCtx.replaced.Content)
	if len(pCtx.rawMessages) == 0 && !named {
		session.Title = chatTitle(pCtx.request.Query)
	}
	if err := s.sessionRepo.Update(ctx, session); err != nil {
		trace.Logf(ctx, "Failed to update session: %v", err)
	}
	return nil
}

// chatTitle names a chat after its first question.
func chatTitle(question string) string {
	title := []rune(question)
	if len(title) > 60 {
		title = append(title[:57], []rune("...")...)
	}
	return string(title)
}

// saveAnswer stores what was written of the answer, however it ended.
func (s *ChatService) saveAnswer(ctx context.Context, pCtx *chatPipelineContext, status models.MessageStatus) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()

	refs := "[]"
	if len(pCtx.references) > 0 && pCtx.response.Len() > 0 {
		if data, err := json.Marshal(pCtx.references); err == nil {
			refs = string(data)
		}
	}
	if err := s.messageRepo.Create(ctx, &models.Message{
		ID:         pCtx.answerID,
		ReplyTo:    pCtx.questionID,
		SessionID:  pCtx.request.SessionID,
		Role:       models.RoleAssistant,
		Content:    pCtx.response.String(),
		References: refs,
		Status:     status,
		ToolCalls:  append(models.ToolCalls{}, pCtx.toolCalls...),
	}); err != nil {
		trace.Logf(ctx, "Failed to save the answer: %v", err)
	}
}

// answerStatus is how an answer ended: ctx is cancelled when the user stops
// it or leaves.
func answerStatus(ctx context.Context, err error) models.MessageStatus {
	switch {
	case err == nil:
		return models.MessageComplete
	case ctx.Err() != nil:
		return models.MessageStopped
	default:
		return models.MessageFailed
	}
}

// searchError is what the user reads when their documents could not be
// searched. Internal detail stays in the log.
func searchError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	trace.Logf(ctx, "Search failed: %v", err)
	switch {
	case errors.Is(err, ErrNoEmbeddingKey):
		return ErrNeedEmbeddingKey
	case errors.Is(err, ErrEmbeddingKeyRejected):
		return errors.New("Couldn't search your knowledge base: your embedding key was rejected. Check it in Settings.")
	case errors.Is(err, ErrEmbeddingQuota):
		return errors.New("Couldn't search your knowledge base: your embedding provider's quota or credit is used up.")
	}
	return ErrSearchUnavailable
}

// maxNothingFoundOffers caps the documents offered when a search finds nothing.
const maxNothingFoundOffers = 3

// replyNothingFound says where the search looked and offers documents to
// summarize, instead of letting the model answer without sources.
func (s *ChatService) replyNothingFound(ctx context.Context, pCtx *chatPipelineContext) error {
	catalog := pCtx.catalog
	if catalog == nil {
		var err error
		if catalog, err = s.buildCatalog(ctx, pCtx); err != nil {
			trace.Logf(ctx, "Listing documents failed: %v", err)
		} else if len(catalog) == 0 {
			names, many := s.kbNames(ctx, pCtx.request.KnowledgeBaseIDs, "Your knowledge base")
			verb := "has"
			if many {
				verb = "have"
			}
			return s.replyDirectly(ctx, pCtx, fmt.Sprintf("%s %s no documents ready to search yet. Add a document, or wait until it is processed, and ask again.", names, verb), nil)
		}
	}

	where, _ := s.kbNames(ctx, pCtx.request.KnowledgeBaseIDs, "your knowledge base")
	if scope := pickCatalog(catalog, pCtx.plan.DocumentIDs); len(scope) > 0 {
		catalog = scope
		titles := make([]string, len(scope))
		for i, d := range scope {
			titles[i] = "**" + d.Title + "**"
		}
		where = strings.Join(titles, ", ")
	}
	var offers []string
	for i, d := range catalog {
		if i == maxNothingFoundOffers {
			break
		}
		offers = append(offers, "Summarize "+d.Title)
	}
	return s.replyDirectly(ctx, pCtx, fmt.Sprintf("I couldn't find anything about that in %s. Try other words, or name the document it should be in.", where), offers)
}

// kbNames lists the knowledge bases for a sentence (fallback when their names
// can't be read), and whether it names more than one.
func (s *ChatService) kbNames(ctx context.Context, ids []string, fallback string) (string, bool) {
	var names []string
	if s.kbRepo != nil {
		for _, id := range ids {
			if kb, err := s.kbRepo.GetByID(ctx, id); err == nil && kb.Name != "" {
				names = append(names, "**"+kb.Name+"**")
			}
		}
	}
	if len(names) == 0 {
		return fallback, false
	}
	return strings.Join(names, ", "), len(names) > 1
}

// smallTalk matches messages made only of greetings, thanks and questions
// about the assistant, which need no sources.
var smallTalk = regexp.MustCompile(`(?i)^(?:(?:hi|hello|hey|good (?:morning|afternoon|evening|night)|thanks|thank you|thx|so much|very much|a lot|there|ok|okay|cool|great|nice|perfect|awesome|got it|bye|goodbye|how are you|who are you|what can you do)(?:[\s!.?,]+|$))+$`)

func isSmallTalk(query string) bool {
	return smallTalk.MatchString(strings.TrimSpace(query))
}
