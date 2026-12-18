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

type SerpAPI struct {
	apiKey  string
	baseURL string
}

func NewSerpAPI(apiKey, baseURL string) *SerpAPI {
	if baseURL == "" {
		baseURL = "https://serpapi.com"
	}
	return &SerpAPI{apiKey: apiKey, baseURL: strings.TrimRight(baseURL, "/")}
}

func (s *SerpAPI) ID() string   { return "serpapi" }
func (s *SerpAPI) Name() string { return "SerpAPI" }

type serpAPIResponse struct {
	OrganicResults []struct {
		Title   string `json:"title"`
		Link    string `json:"link"`
		Snippet string `json:"snippet"`
	} `json:"organic_results"`
}

// Search ignores o.IncludeRawContent; SerpAPI only returns snippets.
func (s *SerpAPI) Search(ctx context.Context, query string, o Options) ([]Result, error) {
	params := url.Values{
		"api_key": {s.apiKey},
		"q":       {query},
		"num":     {fmt.Sprintf("%d", o.MaxResults)},
		"engine":  {"google"},
	}

	req, err := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/search?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("serpapi request: %w", transportErr(err))
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("serpapi call: %w", transportErr(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, &StatusError{Provider: "serpapi", Status: resp.StatusCode}
	}

	var result serpAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("serpapi decode: %w", err)
	}

	results := make([]Result, 0, len(result.OrganicResults))
	for i, r := range result.OrganicResults {
		if i >= o.MaxResults {
			break
		}
		results = append(results, Result{
			Title:   r.Title,
			URL:     r.Link,
			Content: r.Snippet,
		})
	}
	return results, nil
}
