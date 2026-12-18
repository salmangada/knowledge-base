package deepresearch

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/service/websearch"
)

const scoutKBTopK = 5

// scout runs one cheap web and/or KB search on the raw question and returns a
// text digest used to ground the plan. Failures only shrink the digest. The
// digest is placed inside a <source> block, so tags in it are neutralised.
func (p *Pipeline) scout(ctx context.Context, st *runState) string {
	var b strings.Builder
	req := st.req
	if req.SourcesMode != "kb" && req.Web != nil && st.budget.Take(ResWebSearch) {
		res, err := req.Web.Search(ctx, req.Query, websearch.Options{MaxResults: req.Preset.WebResultsPerQuery})
		st.searchDone(ctx, false, err)
		if err == nil {
			for _, r := range res {
				fmt.Fprintf(&b, "- %s: %s\n", neutralizeSourceTags(r.Title), neutralizeSourceTags(clip(r.Content, 300)))
			}
		}
	}
	if req.SourcesMode != "web" && len(req.KBIDs) > 0 && p.KB != nil && st.budget.Take(ResKBSearch) {
		hits, err := p.KB.Search(ctx, req.Query, req.KBIDs, scoutKBTopK)
		st.searchDone(ctx, true, err)
		if err == nil {
			for _, h := range hits {
				fmt.Fprintf(&b, "- %s: %s\n", neutralizeSourceTags(h.DocumentTitle), neutralizeSourceTags(clip(h.Content, 300)))
			}
		}
	}
	if b.Len() == 0 {
		return "(no results)"
	}
	return b.String()
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

var (
	reMDImage   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reMDLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reMDLineMk  = regexp.MustCompile(`(?m)^[ \t]*(?:>|[-*+]|\d+\.)[ \t]+`)
	reMDHeading = regexp.MustCompile(`(^|\s)#{1,6}\s+`)
	reMDUnder   = regexp.MustCompile(`(^|\W)_([^_\n]+)_(\W|$)`)
	reMDBold    = regexp.MustCompile(`\*\*([^*\n]+?)\*\*`)
	reMDEmph    = regexp.MustCompile(`\*([^*\s](?:[^*\n]*[^*\s])?)\*`)
	mdStripper  = strings.NewReplacer("~~", "", "`", "", "¶", "")
)

// cleanSnippet turns raw page markdown into a short plain-text snippet: it
// drops heading, list and quote markers, emphasis pairs, link syntax and "¶"
// anchors, collapses whitespace, then clips to n characters. A lone "*" (e.g.
// multiplication) is kept. When cleaning leaves nothing, the raw text is used.
// It is for display only; passage text used for notes is never cleaned.
func cleanSnippet(raw string, n int) string {
	s := reMDImage.ReplaceAllString(raw, "$1")
	s = reMDLink.ReplaceAllString(s, "$1")
	s = reMDLineMk.ReplaceAllString(s, "")
	s = reMDHeading.ReplaceAllString(s, "$1")
	s = reMDUnder.ReplaceAllString(s, "$1$2$3")
	s = reMDBold.ReplaceAllString(s, "$1")
	s = reMDEmph.ReplaceAllString(s, "$1")
	s = mdStripper.Replace(s)
	if strings.TrimSpace(s) == "" {
		return clip(raw, n)
	}
	return clip(s, n)
}

type planSection struct {
	Index   int    `json:"index"`
	Heading string `json:"heading"`
	Goal    string `json:"goal"`
}

type planEvent struct {
	Title    string        `json:"title"`
	Sections []planSection `json:"sections"`
}

// plan asks the model for an outline, retrying once on invalid JSON and then
// falling back to a single-section outline. It emits EvPlan. The only error
// returned is a failed LLM call or a canceled context.
func (p *Pipeline) plan(ctx context.Context, st *runState, scout string) (Outline, error) {
	req := st.req
	prompt := fill(p.Prompts.DRPlan, map[string]string{
		"Question": req.Query,
		"Scout":    scout,
		"Sections": strconv.Itoa(req.Preset.Sections),
		"Queries":  strconv.Itoa(req.Preset.QueriesPerSection),
		"Today":    p.today(),
	})
	msgs := []llm.Message{{Role: "user", Content: prompt}}
	var outline Outline
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := p.chat(ctx, st, msgs, maxTokensPlan)
		if err != nil {
			return Outline{}, err
		}
		o, perr := parseOutline(raw, req.Preset)
		if perr == nil {
			outline = o
			break
		}
		msgs = append(msgs,
			llm.Message{Role: "assistant", Content: raw},
			llm.Message{Role: "user", Content: fmt.Sprintf("Your previous reply was not valid JSON: %v. Reply with JSON only.", perr)},
		)
	}
	if len(outline.Sections) == 0 {
		outline = fallbackOutline(req.Query)
	}
	if strings.TrimSpace(outline.Title) == "" {
		outline.Title = fallbackOutline(req.Query).Title
	}
	ev := planEvent{Title: outline.Title}
	for i, s := range outline.Sections {
		ev.Sections = append(ev.Sections, planSection{Index: i, Heading: s.Heading, Goal: s.Goal})
	}
	st.em.Emit(ctx, EvPlan, ev)
	return outline, nil
}

// parseOutline decodes the model's outline and trims it to the preset. It
// decodes into a fresh value and returns it only on success.
func parseOutline(raw string, preset config.DeepResearchPreset) (Outline, error) {
	var parsed Outline
	if err := ExtractJSON(raw, &parsed); err != nil {
		return Outline{}, err
	}
	out := Outline{Title: strings.TrimSpace(parsed.Title)}
	for _, s := range parsed.Sections {
		s.Heading = strings.TrimSpace(s.Heading)
		if s.Heading == "" {
			continue
		}
		s.Goal = strings.TrimSpace(s.Goal)
		var qs []string
		for _, q := range s.Queries {
			if q = strings.TrimSpace(q); q != "" {
				qs = append(qs, q)
			}
		}
		if preset.QueriesPerSection > 0 && len(qs) > preset.QueriesPerSection {
			qs = qs[:preset.QueriesPerSection]
		}
		if len(qs) == 0 {
			qs = []string{s.Heading}
		}
		s.Queries = qs
		out.Sections = append(out.Sections, s)
		if preset.Sections > 0 && len(out.Sections) == preset.Sections {
			break
		}
	}
	if len(out.Sections) == 0 {
		return Outline{}, errors.New("outline has no sections")
	}
	return out, nil
}

// fallbackOutline is used when the model cannot produce a usable plan.
func fallbackOutline(query string) Outline {
	return Outline{
		Title:    clip(query, 120),
		Sections: []SectionPlan{{Heading: "Findings", Goal: query, Queries: []string{query}}},
	}
}
