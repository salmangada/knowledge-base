package websearch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

type SerpAPISearcher struct {
	apiKey string
}

func NewSerpAPISearcher(apiKey string) *SerpAPISearcher {
	return &SerpAPISearcher{apiKey: apiKey}
}

type serpAPIResponse struct {
	OrganicResults []struct {
		Title   string `json:"title"`
		Link    string `json:"link"`
		Snippet string `json:"snippet"`
	} `json:"organic_results"`
}

func (s *SerpAPISearcher) Search(ctx context.Context, query string, maxResults int) ([]Result, error) {
	params := url.Values{
		"api_key": {s.apiKey},
		"q":       {query},
		"num":     {fmt.Sprintf("%d", maxResults)},
		"engine":  {"google"},
	}

	req, err := http.NewRequestWithContext(ctx, "GET", "https://serpapi.com/search?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("serpapi request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("serpapi call: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("serpapi error (status %d): %s", resp.StatusCode, string(body))
	}

	var result serpAPIResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("serpapi decode: %w", err)
	}

	results := make([]Result, 0, len(result.OrganicResults))
	for i, r := range result.OrganicResults {
		if i >= maxResults {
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
