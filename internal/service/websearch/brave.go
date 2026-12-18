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

// braveMaxCount is the largest page size the Brave web search API accepts.
const braveMaxCount = 20

type Brave struct {
	apiKey  string
	baseURL string
}

func NewBrave(apiKey, baseURL string) *Brave {
	if baseURL == "" {
		baseURL = "https://api.search.brave.com"
	}
	return &Brave{apiKey: apiKey, baseURL: strings.TrimRight(baseURL, "/")}
}

func (b *Brave) ID() string   { return "brave" }
func (b *Brave) Name() string { return "Brave" }

type braveResponse struct {
	Web struct {
		Results []struct {
			Title         string   `json:"title"`
			URL           string   `json:"url"`
			Description   string   `json:"description"`
			ExtraSnippets []string `json:"extra_snippets"`
		} `json:"results"`
	} `json:"web"`
}

// Search ignores o.IncludeRawContent; Brave only returns snippets.
func (b *Brave) Search(ctx context.Context, query string, o Options) ([]Result, error) {
	count := o.MaxResults
	if count > braveMaxCount {
		count = braveMaxCount
	}
	params := url.Values{
		"q":              {query},
		"count":          {fmt.Sprintf("%d", count)},
		"extra_snippets": {"1"},
	}

	req, err := http.NewRequestWithContext(ctx, "GET", b.baseURL+"/res/v1/web/search?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("brave request: %w", transportErr(err))
	}
	req.Header.Set("X-Subscription-Token", b.apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("brave call: %w", transportErr(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, &StatusError{Provider: "brave", Status: resp.StatusCode}
	}

	var result braveResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("brave decode: %w", err)
	}

	results := make([]Result, 0, len(result.Web.Results))
	for _, r := range result.Web.Results {
		content := strings.Join(append([]string{r.Description}, r.ExtraSnippets...), "\n")
		results = append(results, Result{Title: r.Title, URL: r.URL, Content: content})
	}
	return results, nil
}
