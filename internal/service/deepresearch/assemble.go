package deepresearch

import (
	"context"
	"strings"
	"time"

	"github.com/salman/knowledge-base/internal/service/llm"
)

const conclusionMarker = ":::conclusion"

// assemble streams the introduction and conclusion for the written sections,
// emitting EvDelta chunks as they arrive. A failed stream is retried once
// after RetryDelay; if it still fails the report has no intro or conclusion
// (not an error). A retry happens only when the failed attempt streamed nothing, so
// deltas are never duplicated; a stream that fails midway keeps its partial
// text. Each attempt consumes LLM budget.
func (p *Pipeline) assemble(ctx context.Context, st *runState, outline Outline, sections []string) (intro, conclusion string) {
	prompt := fill(p.Prompts.DRAssemble, map[string]string{
		"Title":    outline.Title,
		"Question": st.req.Query,
		"Outline":  formatOutline(outline),
		"Sections": neutralizeSourceTags(strings.Join(sections, "\n")),
	})
	msgs := []llm.Message{{Role: "user", Content: prompt}}
	opts := llm.Options{Model: st.req.Model, Temperature: 0.3, MaxTokens: maxTokensAssemble, NumCtx: st.req.NumCtx}

	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ""
			case <-time.After(p.RetryDelay):
			}
		}
		if ctx.Err() != nil || !st.budget.Take(ResLLM) {
			return "", ""
		}
		text, ok := p.streamOnce(ctx, st, msgs, opts)
		if ok {
			return splitConclusion(text)
		}
	}
	return "", ""
}

func (p *Pipeline) streamOnce(ctx context.Context, st *runState, msgs []llm.Message, opts llm.Options) (string, bool) {
	ch, err := st.req.LLM.ChatStream(ctx, msgs, opts)
	if err != nil {
		return "", false
	}
	var b strings.Builder
	for {
		select {
		case <-ctx.Done():
			return "", false
		case c, open := <-ch:
			if !open {
				return b.String(), b.Len() > 0
			}
			if c.Content != "" {
				b.WriteString(c.Content)
				st.em.Emit(ctx, EvDelta, map[string]string{"content": c.Content})
			}
			if c.Error != nil {
				// Content already streamed is kept; only an empty attempt retries.
				return b.String(), b.Len() > 0
			}
			if c.Done {
				return b.String(), b.Len() > 0
			}
		}
	}
}

// splitConclusion splits on a line equal to ":::conclusion". Without the
// marker everything is intro.
func splitConclusion(text string) (intro, conclusion string) {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == conclusionMarker {
			return strings.TrimSpace(strings.Join(lines[:i], "\n")), strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
		}
	}
	return strings.TrimSpace(text), ""
}
