package middleware

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/salman/knowledge-base/internal/trace"
)

// RequestIDHeader carries the trace ID in and out of the API.
const RequestIDHeader = "X-Request-ID"

// RequestID gives every request a trace ID (the caller's X-Request-ID when it
// is well formed, otherwise a new one), puts it in the request context for
// trace.Logf and the model-call logs, returns it in the X-Request-ID response
// header, and logs one line when the request finishes. It replaces
// gin.Logger, whose lines could not be tied to a request.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(RequestIDHeader)
		if !trace.Valid(id) {
			id = trace.NewID()
		}
		ctx := trace.WithID(c.Request.Context(), id)
		c.Request = c.Request.WithContext(ctx)
		c.Header(RequestIDHeader, id)

		start := time.Now()
		c.Next()

		path := c.Request.URL.Path
		if c.Request.URL.RawQuery != "" {
			path += "?" + c.Request.URL.RawQuery
		}
		trace.Logf(ctx, "%s %s -> %d (%s)", c.Request.Method, path, c.Writer.Status(), time.Since(start).Round(time.Millisecond))
	}
}
