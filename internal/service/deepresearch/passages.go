package deepresearch

import (
	"math"
	"strings"
	"unicode"
)

// SplitPassages splits text into passages of about size runes, each starting
// with the last overlap runes of the previous one. Boundaries prefer the last
// whitespace within 80 runes before the cut.
func SplitPassages(text string, size, overlap int) []string {
	r := []rune(text)
	if size <= 0 || len(r) <= size {
		return []string{text}
	}
	if overlap < 0 || overlap >= size {
		overlap = 0
	}
	var out []string
	start := 0
	for {
		end := start + size
		if end >= len(r) {
			out = append(out, string(r[start:]))
			return out
		}
		for i := end; i > end-80 && i > start+overlap+1; i-- {
			if unicode.IsSpace(r[i-1]) {
				end = i
				break
			}
		}
		out = append(out, string(r[start:end]))
		start = end - overlap
	}
}

func tokenize(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c)
	})
}

// BM25Scores scores each doc against query (k1=1.2, b=0.75).
func BM25Scores(query string, docs []string) []float64 {
	const k1, b = 1.2, 0.75
	scores := make([]float64, len(docs))
	q := tokenize(query)
	if len(docs) == 0 || len(q) == 0 {
		return scores
	}
	tfs := make([]map[string]int, len(docs))
	lens := make([]float64, len(docs))
	df := map[string]int{}
	total := 0.0
	for i, d := range docs {
		toks := tokenize(d)
		tf := map[string]int{}
		for _, t := range toks {
			tf[t]++
		}
		for t := range tf {
			df[t]++
		}
		tfs[i], lens[i] = tf, float64(len(toks))
		total += lens[i]
	}
	avg := total / float64(len(docs))
	if avg == 0 {
		return scores
	}
	n := float64(len(docs))
	for i := range docs {
		for _, t := range q {
			f := float64(tfs[i][t])
			if f == 0 {
				continue
			}
			idf := math.Log(1 + (n-float64(df[t])+0.5)/(float64(df[t])+0.5))
			scores[i] += idf * f * (k1 + 1) / (f + k1*(1-b+b*lens[i]/avg))
		}
	}
	return scores
}
