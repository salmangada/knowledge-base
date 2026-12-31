package service

import (
	"context"
	"errors"
	"strings"

	"github.com/salman/knowledge-base/internal/repository"
)

// ErrSessionNotFound means the chat session is missing or owned by someone else.
var ErrSessionNotFound = errors.New("session not found")

// ErrNotLastQuestion refuses to replace a question that others followed.
var ErrNotLastQuestion = errors.New("This chat has newer messages. Reload the page and try again.")

// kbOwnedBy reports whether the knowledge base exists and belongs to userID.
// Only repository failures other than not-found are returned as errors.
func kbOwnedBy(ctx context.Context, kbs repository.KnowledgeBaseRepository, userID, kbID string) (bool, error) {
	kb, err := kbs.GetByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return kb != nil && kb.UserID == userID, nil
}

// uniqueIDs trims ids and drops blanks and repeats, keeping order.
func uniqueIDs(ids []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// OwnedKBIDs returns the ids (trimmed, deduplicated, in order) whose knowledge
// base belongs to userID; the rest are dropped silently.
func OwnedKBIDs(ctx context.Context, kbs repository.KnowledgeBaseRepository, userID string, ids []string) ([]string, error) {
	var owned []string
	for _, id := range uniqueIDs(ids) {
		ok, err := kbOwnedBy(ctx, kbs, userID, id)
		if err != nil {
			return nil, err
		}
		if ok {
			owned = append(owned, id)
		}
	}
	return owned, nil
}

// RequireOwnedKBs returns the ids deduplicated when every one belongs to
// userID, else ErrKBNotFound.
func RequireOwnedKBs(ctx context.Context, kbs repository.KnowledgeBaseRepository, userID string, ids []string) ([]string, error) {
	owned, err := OwnedKBIDs(ctx, kbs, userID, ids)
	if err != nil {
		return nil, err
	}
	if len(owned) != len(uniqueIDs(ids)) {
		return nil, ErrKBNotFound
	}
	return owned, nil
}

// UserKBIDs lists the ids of every knowledge base userID owns.
func UserKBIDs(ctx context.Context, kbs repository.KnowledgeBaseRepository, userID string) ([]string, error) {
	list, err := kbs.ListByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(list))
	for _, kb := range list {
		ids = append(ids, kb.ID)
	}
	return ids, nil
}
