package middleware

import (
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// BodyLimit caps request bodies at defaultMax bytes, or at routeMax[route] for
// the listed routes, answering 413 when a body is larger.
func BodyLimit(defaultMax int64, routeMax map[string]int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := defaultMax
		if n, ok := routeMax[c.FullPath()]; ok {
			limit = n
		}
		if c.Request.ContentLength > limit {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

// IsBodyTooLarge reports whether err came from a body over the BodyLimit cap.
func IsBodyTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// RateLimit allows each client IP at most limit requests per window and
// answers 429 with Retry-After once it is used up.
func RateLimit(limit int, window time.Duration) gin.HandlerFunc {
	rl := &rateLimiter{limit: limit, window: window, hits: map[string]*rateWindow{}}
	return func(c *gin.Context) {
		if wait, ok := rl.allow(c.ClientIP(), time.Now()); !ok {
			c.Header("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many attempts, try again shortly"})
			return
		}
		c.Next()
	}
}

type rateWindow struct {
	start time.Time
	count int
}

type rateLimiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	hits       map[string]*rateWindow
	lastPruned time.Time
}

// allow counts one request for key in its fixed window and returns how long
// to wait when the window is full.
func (r *rateLimiter) allow(key string, now time.Time) (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now.Sub(r.lastPruned) >= r.window {
		for k, w := range r.hits {
			if now.Sub(w.start) >= r.window {
				delete(r.hits, k)
			}
		}
		r.lastPruned = now
	}
	w, ok := r.hits[key]
	if !ok || now.Sub(w.start) >= r.window {
		r.hits[key] = &rateWindow{start: now, count: 1}
		return 0, true
	}
	if w.count >= r.limit {
		return r.window - now.Sub(w.start), false
	}
	w.count++
	return 0, true
}
