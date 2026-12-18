// Package websearch provides web search providers behind a common interface
// and a registry that selects between the ones configured on the server.
package websearch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// httpClient is shared by all providers; never use http.DefaultClient.
var httpClient = &http.Client{Timeout: 20 * time.Second}

// Options tunes a single search call.
type Options struct {
	MaxResults        int
	IncludeRawContent bool
}

// Result represents a single search result from any provider.
type Result struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	Content    string `json:"content"`
	RawContent string `json:"raw_content,omitempty"`
}

// Provider is the interface all web search providers implement.
type Provider interface {
	ID() string
	Name() string
	Search(ctx context.Context, query string, o Options) ([]Result, error)
}

// StatusError is a non-2xx answer from a search provider. Its text carries the
// status only, never the response body.
type StatusError struct {
	Provider string
	Status   int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s error (status %d)", e.Provider, e.Status)
}

// KeyRejected reports whether err is a provider answering 401 or 403.
func KeyRejected(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && (se.Status == 401 || se.Status == 403)
}

// FailureMessage is the fixed text a user sees when a search with the named
// engine fails; it never carries provider text.
func FailureMessage(name string, err error) string {
	var se *StatusError
	switch {
	case KeyRejected(err):
		return name + " rejected your key"
	case errors.As(err, &se):
		return name + " search failed"
	default:
		return "Couldn't reach " + name
	}
}

// transportErr strips the request URL from a client error: a *url.Error
// prints the full URL, which may carry an API key in its query.
func transportErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
