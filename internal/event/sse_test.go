package event

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// stream serves one request whose answer is made by pipeline and returns
// everything the client received.
func stream(ctx context.Context, pipeline func(bus *EventBus) error) string {
	return serve(ctx, pipeline).Body.String()
}

func serve(ctx context.Context, pipeline func(bus *EventBus) error) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/", func(c *gin.Context) {
		bus := NewEventBus()
		StreamToSSE(c, bus, func() error { return pipeline(bus) })
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
	return w
}

func text(bus *EventBus, s string) {
	bus.Emit(context.Background(), Event{Type: EventChatStream, Data: StreamData{Content: s}})
}

func TestStreamToSSE_SuccessEndsWithOneComplete(t *testing.T) {
	got := stream(context.Background(), func(bus *EventBus) error {
		text(bus, "hello")
		return nil
	})
	want := "event: message\ndata: {\"type\":\"stream\",\"data\":{\"content\":\"hello\",\"done\":false}}\n\n" +
		"event: message\ndata: {\"type\":\"complete\",\"data\":{\"content\":\"\",\"done\":true}}\n\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStreamToSSE_SendsToolCalls(t *testing.T) {
	got := stream(context.Background(), func(bus *EventBus) error {
		bus.Emit(context.Background(), Event{Type: EventToolCall, Data: map[string]string{"input": "owner"}})
		return nil
	})
	if !strings.Contains(got, `{"type":"tool_call","data":{"input":"owner"}}`) {
		t.Fatalf("got:\n%s", got)
	}
}

func TestStreamToSSE_ErrorMidStreamEndsWithOneError(t *testing.T) {
	got := stream(context.Background(), func(bus *EventBus) error {
		text(bus, "partial")
		return errors.New("provider down")
	})
	if !strings.Contains(got, `"partial"`) || strings.Count(got, `"type":"error"`) != 1 ||
		!strings.Contains(got, `{"message":"provider down"}`) || strings.Contains(got, `"complete"`) {
		t.Fatalf("got:\n%s", got)
	}
}

func TestStreamToSSE_PanicBecomesAnErrorEvent(t *testing.T) {
	got := stream(context.Background(), func(*EventBus) error { panic("secret detail") })
	if strings.Count(got, `"type":"error"`) != 1 || strings.Contains(got, "secret detail") {
		t.Fatalf("a panic must end the stream with a generic error, got:\n%s", got)
	}
}

func TestStreamToSSE_SendsKeepAliveWhileIdle(t *testing.T) {
	old := keepAliveInterval
	keepAliveInterval = 5 * time.Millisecond
	defer func() { keepAliveInterval = old }()

	got := stream(context.Background(), func(bus *EventBus) error {
		for i := 0; i < 20; i++ { // writes from both goroutines at once
			text(bus, "x")
			time.Sleep(2 * time.Millisecond)
		}
		return nil
	})
	if !strings.Contains(got, ": keep-alive\n\n") {
		t.Fatalf("no keep-alive comment in:\n%s", got)
	}
	if n := strings.Count(got, `"content":"x"`); n != 20 {
		t.Fatalf("%d of 20 events arrived", n)
	}
}

func TestStreamToSSE_WritesNothingAfterTheClientLeft(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	left, finished := make(chan struct{}), make(chan struct{})
	w := serve(ctx, func(bus *EventBus) error {
		defer close(finished)
		cancel()
		<-left
		text(bus, "late") // the response is already closed
		return ctx.Err()
	})
	close(left)
	<-finished
	if got := w.Body.String(); got != "" {
		t.Fatalf("wrote after the client left:\n%s", got)
	}
}
