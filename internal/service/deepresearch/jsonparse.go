package deepresearch

import "github.com/salman/knowledge-base/internal/service/llm"

// ExtractJSON decodes JSON from raw model output into v. It tolerates code
// fences and surrounding prose. See llm.ExtractJSON.
func ExtractJSON(raw string, v any) error { return llm.ExtractJSON(raw, v) }

// balancedSpan returns the first balanced JSON object or array in s.
func balancedSpan(s string) string { return llm.BalancedSpan(s) }
