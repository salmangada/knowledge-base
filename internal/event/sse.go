package event

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/gin-gonic/gin"
)

type SSEResponse struct {
	Type string      `json:"type"`
	Data interface{} `json:"data"`
}

func StreamToSSE(c *gin.Context, eventBus *EventBus) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	done := make(chan struct{})
	clientGone := c.Request.Context().Done()

	writeSSE := func(eventType string, data interface{}) {
		payload, err := json.Marshal(SSEResponse{
			Type: eventType,
			Data: data,
		})
		if err != nil {
			log.Printf("SSE marshal error: %v", err)
			return
		}
		fmt.Fprintf(c.Writer, "event: message\ndata: %s\n\n", payload)
		c.Writer.Flush()
	}

	eventBus.On(EventChatStream, func(ctx context.Context, evt Event) error {
		writeSSE("stream", evt.Data)
		return nil
	})

	eventBus.On(EventReferences, func(ctx context.Context, evt Event) error {
		writeSSE("references", evt.Data)
		return nil
	})

	eventBus.On(EventThinking, func(ctx context.Context, evt Event) error {
		writeSSE("thinking", evt.Data)
		return nil
	})

	eventBus.On(EventWebSources, func(ctx context.Context, evt Event) error {
		writeSSE("web_sources", evt.Data)
		return nil
	})

	eventBus.On(EventChatComplete, func(ctx context.Context, evt Event) error {
		writeSSE("complete", evt.Data)
		close(done)
		return nil
	})

	eventBus.On(EventChatError, func(ctx context.Context, evt Event) error {
		writeSSE("error", evt.Data)
		close(done)
		return nil
	})

	select {
	case <-done:
	case <-clientGone:
		log.Println("SSE client disconnected")
	}

	eventBus.Clear()
}
