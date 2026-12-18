package service

import (
	"context"
	"testing"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
)

type emptyMessages struct{ repository.MessageRepository }

func (emptyMessages) GetRecentBySession(context.Context, string, int) ([]*models.Message, error) {
	return nil, nil
}

func TestStreamChat_ReadinessErrorReachesClientUnprefixed(t *testing.T) {
	svc := NewChatService(nil, nil, map[llm.Provider]llm.Client{}, emptyMessages{}, nil, nil, nil, nil, nil, &config.Config{})
	err := svc.StreamChat(context.Background(), &ChatRequest{SessionID: "s1", Query: "hi"}, "u1", event.NewEventBus())
	if err == nil || err.Error() != ErrNeedModelKey.Error() {
		t.Fatalf("err = %v, want %q", err, ErrNeedModelKey.Error())
	}
}
