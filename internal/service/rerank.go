package service

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/salman/knowledge-base/internal/trace"
	"log"
	"sort"
	"strings"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

type RerankService struct {
	llmClients   map[llm.Provider]llm.Client
	crossEncoder *CrossEncoderClient
	config       *config.Config
}

func NewRerankService(clients map[llm.Provider]llm.Client, crossEncoder *CrossEncoderClient, cfg *config.Config) *RerankService {
	return &RerankService{llmClients: clients, crossEncoder: crossEncoder, config: cfg}
}

type RerankResult struct {
	Index int     `json:"index"`
	Score float64 `json:"score"`
}

func (r *RerankService) Rerank(ctx context.Context, query string, results []*vectorstore.SearchResult) ([]*vectorstore.SearchResult, error) {
	return r.rerank(ctx, query, results, true)
}

// ErrNoCrossEncoder: RerankCrossEncoderOnly could not reach the cross-encoder.
var ErrNoCrossEncoder = fmt.Errorf("cross-encoder reranker unavailable")

// CrossEncoderAvailable reports whether the cross-encoder service answers.
func (r *RerankService) CrossEncoderAvailable(ctx context.Context) bool {
	return r != nil && r.crossEncoder != nil && r.crossEncoder.Healthy(ctx)
}

// RerankCrossEncoderOnly reranks with the cross-encoder and never falls back
// to asking the chat model, which would spend the user's model credits; it
// returns ErrNoCrossEncoder instead.
func (r *RerankService) RerankCrossEncoderOnly(ctx context.Context, query string, results []*vectorstore.SearchResult) ([]*vectorstore.SearchResult, error) {
	return r.rerank(ctx, query, results, false)
}

func (r *RerankService) rerank(ctx context.Context, query string, results []*vectorstore.SearchResult, allowLLM bool) ([]*vectorstore.SearchResult, error) {
	if len(results) == 0 {
		return results, nil
	}

	// Remove near-duplicate candidates so rerank slots are not wasted on
	// chunks that say the same thing.
	results = dedupeResultsForRerank(results)
	if len(results) == 0 {
		return results, nil
	}

	// Build truncated passages used by both reranking strategies.
	documents := make([]string, len(results))
	for i, sr := range results {
		documents[i] = enrichedPassage(sr)
	}

	// Stage 1: cross-encoder reranking when the local service is available.
	var rerankResults []RerankResult
	fromCrossEncoder := false
	if r.crossEncoder != nil {
		scores, err := r.crossEncoder.Rerank(ctx, query, documents)
		if err == nil && len(scores) == len(documents) {
			for i, score := range scores {
				rerankResults = append(rerankResults, RerankResult{Index: i, Score: score})
			}
			sort.Slice(rerankResults, func(i, j int) bool {
				return rerankResults[i].Score > rerankResults[j].Score
			})
			fromCrossEncoder = true
			trace.Logf(ctx, "Rerank: using cross-encoder scores")
		} else {
			trace.Logf(ctx, "Cross-encoder rerank unavailable (%v); falling back to LLM", err)
		}
	}

	// Stage 2: LLM reranking fallback.
	if len(rerankResults) == 0 && !allowLLM {
		return nil, ErrNoCrossEncoder
	}
	if len(rerankResults) == 0 {
		client := llm.ResolveContext(ctx, r.llmClients, "")
		if client == nil {
			trace.Logf(ctx, "Rerank skipped: no LLM client available")
			return results, nil
		}

		var passagesBuilder strings.Builder
		for i, doc := range documents {
			passagesBuilder.WriteString(fmt.Sprintf("[%d] %s\n\n", i, doc))
		}

		prompt := r.config.Prompts.Rerank
		prompt = strings.Replace(prompt, "{{.Query}}", query, 1)
		prompt = strings.Replace(prompt, "{{range $i, $p := .Passages}}\n[{{$i}}] {{$p}}\n{{end}}", passagesBuilder.String(), 1)

		resp, err := client.Chat(ctx, []llm.Message{
			{Role: "user", Content: prompt},
		}, llm.Options{Temperature: 0.0, MaxTokens: 1024})
		if err != nil {
			trace.Logf(ctx, "Rerank LLM call failed, returning original order: %v", err)
			return results, nil
		}

		rerankResults = parseRerankResponse(resp)
		if len(rerankResults) == 0 {
			trace.Logf(ctx, "Rerank returned no results, using original order")
			return results, nil
		}
	}

	// Apply composite scoring: 60% rerank + 30% original + 10% source weight
	threshold := r.config.Conversation.RerankThreshold
	var reranked []*vectorstore.SearchResult

	for _, rr := range rerankResults {
		if rr.Index >= 0 && rr.Index < len(results) {
			result := results[rr.Index]

			// Source weight: different match types contribute differently
			sourceWeight := 1.0
			switch result.MatchType {
			case "graph":
				sourceWeight = 0.9
			case "keyword":
				sourceWeight = 0.95
			case "fuzzy":
				sourceWeight = 0.9
			case "history":
				sourceWeight = 0.85
			}

			// Composite score
			composite := (0.6*rr.Score + 0.3*result.OriginalScore + 0.1*sourceWeight) * positionPrior(result)
			composite = clamp01(composite)
			// Cross-encoders return calibrated 0..1 scores, so keep every
			// candidate and let MMR choose the top-K. The absolute threshold
			// is only meaningful for the LLM fallback.
			if fromCrossEncoder || composite >= threshold {
				result.Score = composite
				reranked = append(reranked, result)
			}
		}
	}

	if !fromCrossEncoder && len(reranked) == 0 {
		// Threshold degradation: lower threshold and retry
		degraded := threshold * 0.7
		if degraded < 0.3 {
			degraded = 0.3
		}
		for _, rr := range rerankResults {
			if rr.Index >= 0 && rr.Index < len(results) {
				result := results[rr.Index]
				sourceWeight := 1.0
				if result.MatchType == "graph" {
					sourceWeight = 0.9
				}
				composite := (0.6*rr.Score + 0.3*result.OriginalScore + 0.1*sourceWeight) * positionPrior(result)
				composite = clamp01(composite)
				if composite >= degraded {
					result.Score = composite
					reranked = append(reranked, result)
				}
			}
		}
	}

	sort.Slice(reranked, func(i, j int) bool {
		return reranked[i].Score > reranked[j].Score
	})

	// Apply MMR to reduce redundancy
	topK := r.config.Conversation.RerankTopK
	if topK <= 0 {
		topK = 5
	}
	reranked = applyMMR(reranked, topK, 0.9)

	trace.Logf(ctx, "Rerank: %d -> %d results (after composite + MMR)", len(results), len(reranked))
	return reranked, nil
}

// applyMMR applies Maximal Marginal Relevance to select diverse results.
// lambda controls relevance vs diversity tradeoff (0.7 = favor relevance).
func applyMMR(results []*vectorstore.SearchResult, topK int, lambda float64) []*vectorstore.SearchResult {
	if len(results) <= 1 || len(results) <= topK {
		return results
	}

	// Pre-compute token sets for Jaccard similarity
	tokenSets := make([]map[string]bool, len(results))
	for i, r := range results {
		tokenSets[i] = tokenize(r.Content)
	}

	selected := make([]*vectorstore.SearchResult, 0, topK)
	selectedIdx := make([]int, 0, topK)
	used := make(map[int]bool)

	// Always select the highest-scored result first
	selected = append(selected, results[0])
	selectedIdx = append(selectedIdx, 0)
	used[0] = true

	for len(selected) < topK {
		bestCandidate := -1
		bestMMR := -1.0

		for i := range results {
			if used[i] {
				continue
			}
			relevance := results[i].Score

			// Max similarity to any already-selected result
			maxSim := 0.0
			for _, si := range selectedIdx {
				sim := jaccardSimilarity(tokenSets[i], tokenSets[si])
				if sim > maxSim {
					maxSim = sim
				}
			}

			mmrScore := lambda*relevance - (1-lambda)*maxSim
			if bestCandidate == -1 || mmrScore > bestMMR {
				bestCandidate = i
				bestMMR = mmrScore
			}
		}

		if bestCandidate == -1 {
			break
		}
		selected = append(selected, results[bestCandidate])
		selectedIdx = append(selectedIdx, bestCandidate)
		used[bestCandidate] = true
	}

	return selected
}

// jaccardSimilarity computes Jaccard similarity between two token sets
func jaccardSimilarity(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}

	intersection := 0
	for token := range a {
		if b[token] {
			intersection++
		}
	}

	union := len(a) + len(b) - intersection
	if union == 0 {
		return 0
	}

	return float64(intersection) / float64(union)
}

// tokenize splits content into a set of lowercase word tokens
func tokenize(content string) map[string]bool {
	words := strings.Fields(strings.ToLower(content))
	tokens := make(map[string]bool, len(words))
	for _, w := range words {
		w = strings.Trim(w, "?!.,;:'\"()[]{}#*-_~`")
		if len(w) > 1 {
			tokens[w] = true
		}
	}
	return tokens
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
	return strings.ToValidUTF8(s[:maxLen], "") + "..." // no half character at the cut
}

// enrichedPassage combines the chunk text with its section and generated
// questions so the reranker has richer context than the raw content alone.
func enrichedPassage(sr *vectorstore.SearchResult) string {
	var b strings.Builder
	if section := sectionFromMetadata(sr.Metadata); section != "" {
		b.WriteString("Section: ")
		b.WriteString(section)
		b.WriteString("\n")
	}
	b.WriteString(sr.Content)
	if questions := questionsFromMetadata(sr.Metadata); len(questions) > 0 {
		b.WriteString("\nQuestions:\n")
		for _, q := range questions {
			b.WriteString("- ")
			b.WriteString(q)
			b.WriteString("\n")
		}
	}
	return truncate(b.String(), 700)
}

// positionPrior adds a small bonus to chunks that appear earlier in the
// document, mirroring the intuition that lead paragraphs are often more
// answer-like. The effect is bounded to ±0.05.
func positionPrior(sr *vectorstore.SearchResult) float64 {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(sr.Metadata), &parsed); err != nil {
		return 1.0
	}

	start := 0
	end := 0
	if v, ok := parsed["start"].(float64); ok {
		start = int(v)
	}
	if v, ok := parsed["end"].(float64); ok {
		end = int(v)
	}
	if end <= start {
		return 1.0
	}

	prior := 1.0 - float64(start)/float64(end+1)
	if prior > 0.05 {
		prior = 0.05
	} else if prior < -0.05 {
		prior = -0.05
	}
	return 1.0 + prior
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// dedupeResultsForRerank drops chunks whose normalized content is identical to
// an earlier chunk, preserving order.
func dedupeResultsForRerank(results []*vectorstore.SearchResult) []*vectorstore.SearchResult {
	seen := make(map[string]bool, len(results))
	out := make([]*vectorstore.SearchResult, 0, len(results))
	for _, r := range results {
		sig := contentSignature(r.Content)
		if sig == "" || seen[sig] {
			continue
		}
		seen[sig] = true
		out = append(out, r)
	}
	return out
}

func contentSignature(content string) string {
	normalized := strings.Join(strings.Fields(strings.ToLower(content)), " ")
	if normalized == "" {
		return ""
	}
	sum := md5.Sum([]byte(normalized))
	return hex.EncodeToString(sum[:])
}
