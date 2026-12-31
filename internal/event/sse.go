package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type SSEResponse struct {
	Type string      `json:"type"`
	Data interface{} `json:"data"`
}

// keepAliveInterval is how often a comment is sent, so proxies do not close
// a stream that waits for the model.
var keepAliveInterval = 15 * time.Second

// sseEvents maps the events a pipeline emits to the names the client knows.
var sseEvents = map[EventType]string{
	EventChatStream: "stream",
	EventReferences: "references",
	EventThinking:   "thinking",
	EventWebSources: "web_sources",
	EventTurn:       "turn",
	EventToolCall:   "tool_call",
}

// StreamToSSE runs pipeline and sends the events it emits on eventBus to the
// client. It alone ends the stream: with one "complete" event when pipeline
// returns nil, else with one "error" event.
func StreamToSSE(c *gin.Context, eventBus *EventBus, pipeline func() error) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	w := &sseWriter{c: c}
	defer w.close()
	defer eventBus.Clear()
	for eventType, name := range sseEvents {
		eventBus.On(eventType, func(_ context.Context, evt Event) error {
			w.event(name, evt.Data)
			return nil
		})
	}

	result := make(chan error, 1)
	go func() { result <- runPipeline(pipeline) }()

	ticker := time.NewTicker(keepAliveInterval)
	defer ticker.Stop()
	for {
		select {
		case err := <-result:
			if err != nil {
				w.event("error", ErrorData{Message: err.Error()})
			} else {
				w.event("complete", StreamData{Done: true})
			}
			return
		case <-ticker.C:
			w.write(": keep-alive\n\n")
		case <-c.Request.Context().Done():
			log.Println("SSE client disconnected")
			return
		}
	}
}

// runPipeline turns a panic into an error, so one bad answer cannot stop the
// server.
func runPipeline(pipeline func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("Panic while answering: %v\n%s", p, debug.Stack())
			err = errors.New("Something went wrong. Please try again.")
		}
	}()
	return pipeline()
}

// sseWriter serialises writes from the pipeline and the request goroutine,
// and drops those made after the request ended.
type sseWriter struct {
	mu     sync.Mutex
	c      *gin.Context
	closed bool
}

func (w *sseWriter) event(name string, data interface{}) {
	payload, err := json.Marshal(SSEResponse{Type: name, Data: data})
	if err != nil {
		log.Printf("SSE marshal error: %v", err)
		return
	}
	w.write(fmt.Sprintf("event: message\ndata: %s\n\n", payload))
}

func (w *sseWriter) write(frame string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	_, _ = w.c.Writer.WriteString(frame)
	w.c.Writer.Flush()
}

func (w *sseWriter) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
}
