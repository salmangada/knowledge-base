// Package trace carries a request identifier through a context so every log
// line written for one request, including its model calls and background
// work, can be found with a single grep.
package trace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"regexp"
)

type ctxKey struct{}

// WithID returns ctx carrying id.
func WithID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// ID returns the trace ID in ctx, or "" when there is none.
func ID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(ctxKey{}).(string)
	return id
}

// NewID returns a random 12-hex-character ID.
func NewID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "000000000000"
	}
	return hex.EncodeToString(b[:])
}

var validID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// Valid reports whether a caller-supplied ID is safe to adopt and log.
func Valid(id string) bool { return validID.MatchString(id) }

// Ensure returns ctx with a trace ID, adding one built from prefix and a
// short form of key (e.g. "doc-1a2b3c4d") when ctx has none.
func Ensure(ctx context.Context, prefix, key string) context.Context {
	if ID(ctx) != "" {
		return ctx
	}
	if len(key) > 8 {
		key = key[:8]
	}
	if key == "" {
		key = NewID()
	}
	return WithID(ctx, prefix+"-"+key)
}

// Prefix is the log prefix for ctx: "[req=<id>] ", or "" without an ID.
func Prefix(ctx context.Context) string {
	if id := ID(ctx); id != "" {
		return "[req=" + id + "] "
	}
	return ""
}

// Logf logs like log.Printf, prefixed with the trace ID of ctx.
func Logf(ctx context.Context, format string, args ...any) {
	log.Print(Prefix(ctx) + fmt.Sprintf(format, args...))
}
