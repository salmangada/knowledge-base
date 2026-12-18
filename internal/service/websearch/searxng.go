package websearch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type SearXNG struct {
	baseURL string
}

func NewSearXNG(baseURL string) *SearXNG {
	return &SearXNG{baseURL: strings.TrimRight(baseURL, "/")}
}

func (s *SearXNG) ID() string   { return "searxng" }
func (s *SearXNG) Name() string { return "SearXNG" }

type searxngResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Content string `json:"content"`
	} `json:"results"`
}

// Search ignores o.IncludeRawContent. SearXNG has no result-count parameter,
// so the result list is truncated client-side.
func (s *SearXNG) Search(ctx context.Context, query string, o Options) ([]Result, error) {
	params := url.Values{"q": {query}, "format": {"json"}}

	req, err := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/search?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("searxng request: %w", transportErr(err))
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("searxng call: %w", transportErr(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, &StatusError{Provider: "searxng", Status: resp.StatusCode}
	}

	var result searxngResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("searxng decode: %w", err)
	}

	results := make([]Result, 0, len(result.Results))
	for i, r := range result.Results {
		if o.MaxResults > 0 && i >= o.MaxResults {
			break
		}
		results = append(results, Result{Title: r.Title, URL: r.URL, Content: r.Content})
	}
	return results, nil
}
