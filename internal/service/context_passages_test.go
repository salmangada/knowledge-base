package service

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

// sizedChunks makes one document whose chunks have the given lengths, each
// starting with its own marker "<i>".
func sizedChunks(doc string, sizes ...int) []*models.Chunk {
	chunks := docChunks(doc, len(sizes))
	for i, c := range chunks {
		mark := fmt.Sprintf("<%s%d>", doc, i)
		c.Content = mark + strings.Repeat("z", max(0, sizes[i]-len(mark)))
	}
	return chunks
}

// passagesOf runs the hits (positions in chunks, best first) through
// buildPassages.
func passagesOf(chunks []*models.Chunk, hits ...int) []*vectorstore.SearchResult {
	svc := &ChatService{chunkRepo: &windowRepo{chunks: chunks}}
	pCtx := &chatPipelineContext{}
	for rank, i := range hits {
		h := hitFor(chunks[i])
		h.Score = 1 - float64(rank)/100
		pCtx.rerankResults = append(pCtx.rerankResults, h)
	}
	svc.buildPassages(context.Background(), pCtx)
	return pCtx.rerankResults
}

func allText(results []*vectorstore.SearchResult) string {
	var b strings.Builder
	for _, r := range results {
		b.WriteString(r.Content + "\n")
	}
	return b.String()
}

func TestBuildPassages_LongNeighboursNeverPushTheHitOut(t *testing.T) {
	chunks := sizedChunks("d", 500, 500, 200, 500)
	got := passagesOf(chunks, 2)
	if len(got) != 1 || !strings.Contains(got[0].Content, chunks[2].Content) {
		t.Fatalf("the hit is missing from its own passage:\n%s", allText(got))
	}
	if !strings.Contains(got[0].Content, chunks[3].Content) || len(got[0].Content) > passageChars {
		t.Errorf("want the hit and the next chunk within %d chars, got %d", passageChars, len(got[0].Content))
	}
}

func TestBuildPassages_KeepsAllOfThreeAdjacentHits(t *testing.T) {
	chunks := sizedChunks("d", 400, 400, 400)
	text := allText(passagesOf(chunks, 0, 1, 2))
	for i, c := range chunks {
		if strings.Count(text, c.Content) != 1 {
			t.Errorf("hit %d appears %d times, want once", i, strings.Count(text, c.Content))
		}
	}
}

func TestBuildPassages_NeighbouringShortHitsShareOnePassage(t *testing.T) {
	got := passagesOf(sizedChunks("d", 150, 150, 150, 150, 150), 2, 1, 3)
	if len(got) != 1 {
		t.Fatalf("%d passages, want one", len(got))
	}
	for i := 0; i < 5; i++ {
		if n := strings.Count(got[0].Content, fmt.Sprintf("<d%d>", i)); n != 1 {
			t.Errorf("chunk %d appears %d times, want once", i, n)
		}
	}
}

func TestBuildPassages_HeadingGetsTheChunkBelowItEvenIfLong(t *testing.T) {
	got := passagesOf(sizedChunks("d", 900, 12, 900), 1)
	if !strings.Contains(got[0].Content, "<d1>") || !strings.Contains(got[0].Content, "<d2>") || strings.Contains(got[0].Content, "<d0>") {
		t.Fatalf("a tiny hit needs the chunk after it, and only that one: %d chars", len(got[0].Content))
	}
}

func TestBuildPassages_TakesThePlaceAndIdentityOfItsBestHit(t *testing.T) {
	a, b := sizedChunks("a", 100, 100, 100), sizedChunks("b", 600)
	got := passagesOf(append(a, b...), 2, 3, 0) // a2 best, then b0, then a0
	if len(got) != 2 || got[0].ChunkID != "a-2" || got[0].Score != 1 || got[1].ChunkID != "b-0" {
		t.Fatalf("got %d passages, first %+v", len(got), got[0])
	}
}

func TestBuildPassages_NeverCutsACharacter(t *testing.T) {
	chunks := docChunks("d", 5)
	for i, c := range chunks {
		c.Content = fmt.Sprint(i) + strings.Repeat("é", 150)
	}
	if got := passagesOf(chunks, 2); !utf8.ValidString(got[0].Content) {
		t.Fatal("passage is not valid UTF-8")
	}
}

func TestBuildPassages_GraphHitsPassThrough(t *testing.T) {
	graph := &vectorstore.SearchResult{Content: "[Entity: Kafka]", DocumentID: "d", MatchType: "graph"}
	svc := &ChatService{chunkRepo: &windowRepo{chunks: sizedChunks("d", 100, 100)}}
	pCtx := &chatPipelineContext{rerankResults: []*vectorstore.SearchResult{graph}}
	svc.buildPassages(context.Background(), pCtx)
	if len(pCtx.rerankResults) != 1 || pCtx.rerankResults[0].Content != "[Entity: Kafka]" {
		t.Fatalf("got %+v", pCtx.rerankResults)
	}
}

// Whatever the document and the hits: every hit is in the context, whole, and
// no chunk is sent twice.
func TestBuildPassages_NoHitLostNoneRepeated(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for run := 0; run < 500; run++ {
		sizes := make([]int, 3+rng.Intn(12))
		for i := range sizes {
			sizes[i] = 10 + rng.Intn(700)
		}
		chunks := sizedChunks("d", sizes...)
		hits := rng.Perm(len(chunks))[:1+rng.Intn(len(chunks))]
		text := allText(passagesOf(chunks, hits...))
		for i, c := range chunks {
			n := strings.Count(text, fmt.Sprintf("<d%d>", i))
			if n > 1 {
				t.Fatalf("sizes %v hits %v: chunk %d sent %d times", sizes, hits, i, n)
			}
			for _, h := range hits {
				if h == i && !strings.Contains(text, c.Content) {
					t.Fatalf("sizes %v hits %v: hit %d lost", sizes, hits, i)
				}
			}
		}
	}
}

func TestJoinChunks_UsesOffsets(t *testing.T) {
	at := func(content string, start int) *models.Chunk {
		return &models.Chunk{Content: content, Metadata: fmt.Sprintf(`{"start":%d,"end":%d}`, start, start+utf8.RuneCountInString(content))}
	}
	// A later part of a long table: header repeated in front of its rows.
	part := func(header, content string, start int) *models.Chunk {
		return &models.Chunk{Content: header + content, Metadata: fmt.Sprintf(`{"start":%d,"end":%d,"header_chars":%d}`,
			start, start+utf8.RuneCountInString(content), utf8.RuneCountInString(header))}
	}
	header := "| Café | Seats |\n| --- | --- |\n"
	cases := []struct {
		name   string
		chunks []*models.Chunk
		want   string
	}{
		{"a table's header appears once", []*models.Chunk{at(header+"| A | 1 |", 0), part(header, "| B | 2 |", 42), part(header, "| C | 3 |", 52)},
			header + "| A | 1 |\n| B | 2 |\n| C | 3 |"},
		{"rows shared by two parts appear once", []*models.Chunk{part(header, "| B | 2 |\n| C | 3 |", 42), part(header, "| C | 3 |\n| D | 4 |", 52)},
			header + "| B | 2 |\n| C | 3 |\n| D | 4 |"},
		{"shared text appears once", []*models.Chunk{at("Café opens. It closes late.", 0), at("It closes late. Ask staff.", 12)}, "Café opens. It closes late. Ask staff."},
		{"a letter in common is not shared text", []*models.Chunk{at("Open the", 0), at("every door", 9)}, "Open the\nevery door"},
		{"without offsets the longest overlap is dropped", []*models.Chunk{{Content: "alpha beta"}, {Content: "beta gamma"}}, "alpha beta gamma"},
	}
	for _, c := range cases {
		if got := joinChunks(c.chunks); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
