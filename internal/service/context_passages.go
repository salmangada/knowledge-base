package service

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/trace"
	"github.com/salman/knowledge-base/internal/vectorstore"
)

const (
	// shortHitChars: a hit below this size gets its neighbours.
	shortHitChars = 350
	// passageChars is the size a passage grows to.
	passageChars = 850
	// neighborRadius is how many chunks are read on each side of a short hit.
	neighborRadius = 2
)

// passage is a run of chunks lo..hi of one document, around its hits.
type passage struct {
	best   *vectorstore.SearchResult // its best-ranked hit
	rank   int                       // that hit's position in the results
	score  float64
	lo, hi int
}

// docText holds one document's loaded chunks by chunk_index.
type docText map[int]*models.Chunk

// buildPassages turns ranked hits into passages: a short hit grows with the
// chunks around it, and hits of one document that overlap or touch become
// one passage at the best hit's rank. A hit is never cut, and no chunk
// appears in two passages.
func (s *ChatService) buildPassages(ctx context.Context, pCtx *chatPipelineContext) {
	if len(pCtx.rerankResults) == 0 || s.chunkRepo == nil {
		return
	}

	docs := s.loadNeighbours(ctx, pCtx.rerankResults)
	out := make([]*vectorstore.SearchResult, len(pCtx.rerankResults)) // by rank; nil when joined into another
	byDoc := map[string][]passage{}
	for i, r := range pCtx.rerankResults {
		if r.DocumentID == "" || r.ChunkID == "" {
			out[i] = r // a graph hit: not a chunk
			continue
		}
		p := passage{best: r, rank: i, score: r.Score, lo: r.ChunkIndex, hi: r.ChunkIndex}
		if len(r.Content) < shortHitChars {
			p.lo, p.hi = docs[r.DocumentID].grow(r.ChunkIndex)
		}
		byDoc[r.DocumentID] = append(byDoc[r.DocumentID], p)
	}

	for docID, passages := range byDoc {
		doc := docs[docID]
		for _, p := range doc.join(passages) {
			joined := *p.best
			joined.Score = p.score
			if p.lo < p.hi {
				joined.Content, joined.Hit = doc.text(p.lo, p.hi), p.best.Content
			}
			out[p.rank] = &joined
		}
	}

	pCtx.rerankResults = pCtx.rerankResults[:0:0]
	for _, r := range out {
		if r != nil {
			pCtx.rerankResults = append(pCtx.rerankResults, r)
		}
	}
	trace.Logf(ctx, "Passages: %d hits -> %d passages", len(out), len(pCtx.rerankResults))
}

// loadNeighbours returns the text around the hits, by document: the hits
// themselves and, with one query, the chunks around the short ones.
func (s *ChatService) loadNeighbours(ctx context.Context, hits []*vectorstore.SearchResult) map[string]docText {
	docs := map[string]docText{}
	add := func(c *models.Chunk) {
		if docs[c.DocumentID] == nil {
			docs[c.DocumentID] = docText{}
		}
		docs[c.DocumentID][c.ChunkIndex] = c
	}
	var short []string
	for _, r := range hits {
		if r.DocumentID == "" || r.ChunkID == "" {
			continue
		}
		add(&models.Chunk{ID: r.ChunkID, DocumentID: r.DocumentID, ChunkIndex: r.ChunkIndex, Content: r.Content, Metadata: r.Metadata})
		if len(r.Content) < shortHitChars {
			short = append(short, r.ChunkID)
		}
	}
	if len(short) == 0 {
		return docs
	}
	window, err := s.chunkRepo.ListWindows(ctx, short, neighborRadius)
	if err != nil {
		trace.Logf(ctx, "Loading neighbours of %d short chunks failed: %v", len(short), err)
	}
	for _, c := range window {
		add(c)
	}
	return docs
}

// grow extends a hit chunk by chunk (next, previous, next…) while the passage
// is still short or the chunk fits in passageChars.
func (d docText) grow(hit int) (lo, hi int) {
	lo, hi = hit, hit
	size := len(d[hit].Content)
	take := func(i int) bool {
		c := d[i]
		if c == nil || i < hit-neighborRadius || i > hit+neighborRadius ||
			(size >= shortHitChars && size+len(c.Content) > passageChars) {
			return false
		}
		size += len(c.Content)
		return true
	}
	for next, prev := true, true; next || prev; {
		if next = next && take(hi+1); next {
			hi++
		}
		if prev = prev && take(lo-1); prev {
			lo--
		}
	}
	return lo, hi
}

// join merges the passages of one document that overlap, and those that
// touch while they fit in passageChars.
func (d docText) join(passages []passage) []passage {
	sort.Slice(passages, func(i, j int) bool { return passages[i].lo < passages[j].lo })
	out := passages[:1]
	for _, p := range passages[1:] {
		last := &out[len(out)-1]
		touches := p.lo == last.hi+1 && d.size(last.lo, p.hi) <= passageChars
		if p.lo > last.hi && !touches {
			out = append(out, p)
			continue
		}
		last.hi = max(last.hi, p.hi)
		last.score = max(last.score, p.score)
		if p.rank < last.rank {
			last.best, last.rank = p.best, p.rank
		}
	}
	return out
}

func (d docText) size(lo, hi int) int {
	n := 0
	for i := lo; i <= hi; i++ {
		n += len(d[i].Content)
	}
	return n
}

func (d docText) text(lo, hi int) string {
	chunks := make([]*models.Chunk, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		chunks = append(chunks, d[i])
	}
	return joinChunks(chunks)
}

// joinChunks returns the text of consecutive chunks without the overlap
// between neighbours.
func joinChunks(chunks []*models.Chunk) string {
	var text string
	var prev *models.Chunk
	for _, c := range chunks {
		text = appendChunk(text, prev, c)
		prev = c
	}
	return text
}

// appendChunk adds next to text, which ends with prev, without the table
// header repeated in front of it. The splitter's offsets say how much the two
// share; without them the longest overlap is dropped.
func appendChunk(text string, prev, next *models.Chunk) string {
	if text == "" || prev == nil {
		return next.Content
	}
	before, ok := chunkOffsets(prev)
	at, ok2 := chunkOffsets(next)
	if !ok || !ok2 {
		return concatNoOverlap(text, next.Content)
	}
	runes := []rune(next.Content)
	runes = runes[min(max(at.HeaderChars, 0), len(runes)):]
	if shared := before.End - at.Start; shared > 0 && shared <= len(runes) && strings.HasSuffix(text, string(runes[:shared])) {
		return text + string(runes[shared:])
	}
	return text + "\n" + string(runes)
}

// offsets is where a chunk starts and ends in its document's text, and how
// much of its content is a table header repeated in front, in characters.
type offsets struct {
	Start       int `json:"start"`
	End         int `json:"end"`
	HeaderChars int `json:"header_chars"`
}

// chunkOffsets reads a chunk's offsets; ok is false when it has none.
func chunkOffsets(c *models.Chunk) (o offsets, ok bool) {
	err := json.Unmarshal([]byte(c.Metadata), &o)
	return o, err == nil && o.End > o.Start
}
