// Package websearch provides web search providers behind a common interface
// and a registry that selects between the ones configured on the server.
package websearch

import (
	"context"
	"errors"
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

// transportErr strips the request URL from a client error: a *url.Error
// prints the full URL, which may carry an API key in its query.
func transportErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
