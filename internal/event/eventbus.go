package event

import (
	"context"
	"sync"
)

type EventType string

const (
	EventChatStream EventType = "chat.stream"
	EventReferences EventType = "references"
	EventThinking   EventType = "thinking"
	EventWebSources EventType = "web_sources"
	EventTurn       EventType = "turn"
	EventToolCall   EventType = "tool_call" // data: models.ToolCall
)

type Event struct {
	Type EventType   `json:"type"`
	Data interface{} `json:"data"`
}

type StreamData struct {
	Content string `json:"content"`
	Done    bool   `json:"done"`
	Reset   bool   `json:"reset,omitempty"` // forget the content so far
}

// TurnData names the messages a chat turn is saved as.
type TurnData struct {
	QuestionID string `json:"question_id"`
	AnswerID   string `json:"answer_id"`
}

type ReferenceData struct {
	References []ReferenceItem `json:"references"`
}

type ReferenceItem struct {
	Content         string  `json:"content"`
	DocumentID      string  `json:"document_id"`
	DocumentTitle   string  `json:"document_title,omitempty"`
	KnowledgeBaseID string  `json:"knowledge_base_id,omitempty"`
	ChunkID         string  `json:"chunk_id"`
	ChunkIndex      int     `json:"chunk_index"`
	Page            int     `json:"page,omitempty"`    // 0 when unknown
	Section         string  `json:"section,omitempty"` // heading the passage is under
	MatchType       string  `json:"match_type,omitempty"`
	Score           float64 `json:"score"`
}

type ErrorData struct {
	Message string `json:"message"`
}

type WebSource struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

type WebSourceData struct {
	Sources []WebSource `json:"sources"`
}

type EventHandler func(ctx context.Context, event Event) error

type EventBus struct {
	mu       sync.RWMutex
	handlers map[EventType][]EventHandler
}

func NewEventBus() *EventBus {
	return &EventBus{
		handlers: make(map[EventType][]EventHandler),
	}
}

func (eb *EventBus) On(eventType EventType, handler EventHandler) {
	eb.mu.Lock()
	defer eb.mu.Unlock()
	eb.handlers[eventType] = append(eb.handlers[eventType], handler)
}

func (eb *EventBus) Emit(ctx context.Context, event Event) error {
	eb.mu.RLock()
	handlers := eb.handlers[event.Type]
	eb.mu.RUnlock()

	for _, h := range handlers {
		if err := h(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

func (eb *EventBus) Clear() {
	eb.mu.Lock()
	defer eb.mu.Unlock()
	eb.handlers = make(map[EventType][]EventHandler)
}
