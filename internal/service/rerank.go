package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type RerankService struct {
	llm    llm.Client
	config *config.Config
}

func NewRerankService(l llm.Client, cfg *config.Config) *RerankService {
	return &RerankService{llm: l, config: cfg}
}

type RerankResult struct {
	Index int     `json:"index"`
	Score float64 `json:"score"`
}

func (r *RerankService) Rerank(ctx context.Context, query string, results []*vectorstore.SearchResult) ([]*vectorstore.SearchResult, error) {
	if len(results) == 0 {
		return results, nil
	}

	// Build passages list
	var passagesBuilder strings.Builder
	for i, sr := range results {
		passagesBuilder.WriteString(fmt.Sprintf("[%d] %s\n\n", i, truncate(sr.Content, 500)))
	}

	prompt := r.config.Prompts.Rerank
	prompt = strings.Replace(prompt, "{{.Query}}", query, 1)
	prompt = strings.Replace(prompt, "{{range $i, $p := .Passages}}\n[{{$i}}] {{$p}}\n{{end}}", passagesBuilder.String(), 1)

	resp, err := r.llm.Chat(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, llm.Options{Temperature: 0.0, MaxTokens: 1024})
	if err != nil {
		log.Printf("Rerank LLM call failed, returning original order: %v", err)
		return results, nil
	}

	// Parse JSON response
	rerankResults := parseRerankResponse(resp)
	if len(rerankResults) == 0 {
		log.Println("Rerank returned no results, using original order")
		return results, nil
	}

	// Apply rerank scores
	threshold := r.config.Conversation.RerankThreshold
	var reranked []*vectorstore.SearchResult

	for _, rr := range rerankResults {
		if rr.Index >= 0 && rr.Index < len(results) && rr.Score >= threshold {
			result := results[rr.Index]
			// Composite score: combine original vector score with rerank score
			result.Score = (result.Score + rr.Score) / 2
			reranked = append(reranked, result)
		}
	}

	if len(reranked) == 0 {
		// Threshold degradation: lower threshold and retry
		degraded := threshold * 0.7
		if degraded < 0.3 {
			degraded = 0.3
		}
		for _, rr := range rerankResults {
			if rr.Index >= 0 && rr.Index < len(results) && rr.Score >= degraded {
				result := results[rr.Index]
				result.Score = (result.Score + rr.Score) / 2
				reranked = append(reranked, result)
			}
		}
	}

	sort.Slice(reranked, func(i, j int) bool {
		return reranked[i].Score > reranked[j].Score
	})

	return reranked, nil
}

func parseRerankResponse(response string) []RerankResult {
	response = strings.TrimSpace(response)

	// Remove markdown code blocks if present
	response = strings.TrimPrefix(response, "```json")
	response = strings.TrimPrefix(response, "```")
	response = strings.TrimSuffix(response, "```")
	response = strings.TrimSpace(response)

	// Find the JSON array
	start := strings.Index(response, "[")
	if start == -1 {
		log.Printf("Rerank response has no JSON array: %s", response)
		return nil
	}

	// Find matching closing bracket by counting brackets
	depth := 0
	end := -1
	for i := start; i < len(response); i++ {
		if response[i] == '[' {
			depth++
		} else if response[i] == ']' {
			depth--
			if depth == 0 {
				end = i
				break
			}
		}
	}

	if end == -1 {
		log.Printf("Rerank response has unbalanced brackets: %s", response)
		return nil
	}

	jsonStr := response[start : end+1]

	// Try parsing as array of objects first: [{"index": 0, "score": 0.9}, ...]
	var results []RerankResult
	if err := json.Unmarshal([]byte(jsonStr), &results); err == nil {
		sort.Slice(results, func(i, j int) bool {
			return results[i].Score > results[j].Score
		})
		return results
	}

	// Try parsing as array of arrays: [[0, 0.9], [1, 0.8], ...]
	var arrayPairs [][]float64
	if err := json.Unmarshal([]byte(jsonStr), &arrayPairs); err == nil {
		for _, pair := range arrayPairs {
			if len(pair) >= 2 {
				results = append(results, RerankResult{
					Index: int(pair[0]),
					Score: pair[1],
				})
			}
		}
		if len(results) > 0 {
			sort.Slice(results, func(i, j int) bool {
				return results[i].Score > results[j].Score
			})
			return results
		}
	}

	// Try parsing as simple array of scores: [0.9, 0.8, 0.7, ...]
	var scores []float64
	if err := json.Unmarshal([]byte(jsonStr), &scores); err == nil {
		for i, score := range scores {
			results = append(results, RerankResult{
				Index: i,
				Score: score,
			})
		}
		if len(results) > 0 {
			sort.Slice(results, func(i, j int) bool {
				return results[i].Score > results[j].Score
			})
			return results
		}
	}

	log.Printf("Failed to parse rerank response in any format. JSON: %s", jsonStr)
	return nil
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
