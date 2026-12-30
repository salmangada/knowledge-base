package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/repository"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/trace"
)

const (
	// summaryWholeChars: a document this short is summarized in one call
	// over its full text, without sections.
	summaryWholeChars = 16000
	// summarySectionChars is the target text per section call; a longer
	// section is sent as an outline plus excerpts of this size.
	summarySectionChars = 16000
	// summaryMaxSections caps the section calls per document, so the cost of
	// a document is bounded: at most summaryMaxSections+1 model calls.
	summaryMaxSections = 24
	// summaryWorkers is how many section calls run at once.
	summaryWorkers = 3
	// maxSectionTitle caps a section title made of several headings.
	maxSectionTitle = 120
)

const sectionSummaryPrompt = `You are summarizing one part of the document "{{.Title}}": part {{.Part}} of {{.Parts}}{{.Heading}}.

Write 3 to 6 short bullet points with the main facts of this part. Keep exact names, numbers, dates and terms. Write only the bullet points.

Text:
{{.Text}}`

const documentSummaryPrompt = `Below is {{.What}} of the document "{{.Title}}".

Write the summary of the whole document:
- first, one sentence saying what the document is and what it covers;
- then its main points, as up to 8 bullet points;
- keep exact names, numbers and dates, and add nothing that is not below.

{{.Text}}`

// SetSummaries enables document summaries (the ingest stage after
// embedding); nil leaves them off.
func (s *DocumentService) SetSummaries(repo repository.SummaryRepository) { s.summaries = repo }

func (s *DocumentService) summariesEnabled() bool {
	return s.summaries != nil && s.config.KnowledgeBase.SummarizeDocuments
}

// summaryPrefs is the part of the settings service that holds a user's
// summary switch (SettingsService.SummarizeDocuments).
type summaryPrefs interface {
	SummarizeDocuments(ctx context.Context, userID string) (bool, error)
}

// userWantsSummaries reports the user's summary switch. Summaries stay on
// when the switch can't be read, as they were before it existed.
func (s *DocumentService) userWantsSummaries(ctx context.Context, userID string) bool {
	prefs, ok := s.keys.(summaryPrefs)
	if !ok {
		return true
	}
	on, err := prefs.SummarizeDocuments(ctx, userID)
	if err != nil {
		trace.Logf(ctx, "Reading the summary setting of user %s: %v; summarizing", userID, err)
		return true
	}
	return on
}

// sectionSpan is a run of chunks summarized together: positions first..last
// in the document's chunk list.
type sectionSpan struct {
	title       string
	first, last int
}

// planSections splits a document into at most maxSections runs of
// consecutive chunks of about target characters, starting a new run at a
// heading change once the current run is half full. The plan depends only
// on the chunks, so a resumed stage finds the same sections.
func planSections(chunks []*models.Chunk, target, maxSections int) []sectionSpan {
	if len(chunks) == 0 {
		return nil
	}
	total := 0
	for _, c := range chunks {
		total += len(c.Content)
	}
	if need := total/maxSections + 1; need > target {
		target = need
	}

	var spans []sectionSpan
	start, size := 0, 0
	heading := sectionFromMetadata(chunks[0].Metadata)
	for i, c := range chunks {
		sec := sectionFromMetadata(c.Metadata)
		if i > start && ((sec != heading && size >= target/2) || size+len(c.Content) > target) {
			spans = append(spans, sectionSpan{first: start, last: i - 1})
			start, size = i, 0
		}
		heading = sec
		size += len(c.Content)
	}
	spans = append(spans, sectionSpan{first: start, last: len(chunks) - 1})

	// Heading splits can leave more runs than allowed: merge the smallest
	// neighbouring pair until they fit.
	length := func(sp sectionSpan) int {
		n := 0
		for _, c := range chunks[sp.first : sp.last+1] {
			n += len(c.Content)
		}
		return n
	}
	for len(spans) > maxSections {
		best, bestSize := 0, -1
		for i := 0; i+1 < len(spans); i++ {
			if n := length(spans[i]) + length(spans[i+1]); bestSize < 0 || n < bestSize {
				best, bestSize = i, n
			}
		}
		spans[best].last = spans[best+1].last
		spans = append(spans[:best+1], spans[best+2:]...)
	}

	for i := range spans {
		spans[i].title = spanTitle(chunks[spans[i].first : spans[i].last+1])
	}
	return spans
}

// spanTitle names a run by its headings, in order, capped in length.
func spanTitle(chunks []*models.Chunk) string {
	headings := documentOutline(chunks)
	title := strings.Join(headings, "; ")
	if len(title) > maxSectionTitle {
		title = strings.TrimSpace(title[:maxSectionTitle]) + "…"
	}
	return title
}

// summarizeStage writes the document's summary: from its full text when it
// is short, else from summaries of its sections, which are saved one by one
// so a retry continues where it stopped. A ready copy of the same file
// lends its summary instead. Errors other than a lost lease or a cancelled
// context are the caller's to log: a document is usable without a summary.
func (s *DocumentService) summarizeStage(ctx context.Context, doc *models.Document) error {
	if !s.userWantsSummaries(ctx, doc.UserID) {
		trace.Logf(ctx, "Summaries are off for this user: skipping the summary of %s", doc.FileName)
		noteStep(ctx, "skipped", "summaries are turned off in Settings")
		return nil
	}
	model := s.modelFor(ctx)
	if model == nil {
		trace.Logf(ctx, "No model available for %s: skipping the summary", doc.FileName)
		noteStep(ctx, "skipped", "no model key")
		return nil
	}
	// A ready copy's summary is copied only for a first summary.
	if doc.ContentHash != "" && !summarizedBefore(doc) {
		if src, err := s.docRepo.FindReadyCopy(ctx, doc.UserID, doc.ContentHash, doc.ID, s.embeddingModelLabel()); err == nil && src.Summary != "" {
			copied, err := s.summaries.CopyFrom(ctx, src.ID, doc.ID, doc.LeaseToken)
			if err != nil {
				return err
			}
			if copied {
				trace.Logf(ctx, "Copied the summary of %s from ready copy %s", doc.ID, src.ID)
				noteStep(ctx, "copied_from", src.FileName)
				return nil
			}
		}
	}

	chunks, err := s.chunkRepo.ListByDocumentID(ctx, doc.ID)
	if err != nil {
		return fmt.Errorf("failed to load chunks: %w", err)
	}
	if len(chunks) == 0 {
		return nil
	}
	title := firstNonEmpty(doc.Title, doc.FileName)

	if whole := joinChunks(chunks); len(whole) <= summaryWholeChars {
		noteStep(ctx, "sections", 0)
		summary, err := s.callSummary(ctx, model, documentSummaryPrompt, map[string]string{
			"What": "the full text", "Title": title, "Text": whole,
		}, 700)
		if err != nil {
			return err
		}
		return s.summaries.SaveDocumentSummary(ctx, doc.ID, doc.LeaseToken, summary)
	}

	spans := planSections(chunks, summarySectionChars, summaryMaxSections)
	noteStep(ctx, "sections", len(spans))
	if err := s.summarizeSections(ctx, model, doc, title, chunks, spans); err != nil {
		return err
	}
	sections, err := s.summaries.ListSections(ctx, doc.ID)
	if err != nil {
		return err
	}
	if len(sections) == 0 {
		return errors.New("no section could be summarized")
	}
	var b strings.Builder
	for _, sec := range sections {
		fmt.Fprintf(&b, "## Part %d of %d", sec.Seq+1, len(spans))
		if sec.Title != "" {
			b.WriteString(": " + sec.Title)
		}
		b.WriteString("\n" + sec.Summary + "\n\n")
	}
	what := "a summary of each part, in order,"
	noteStep(ctx, "sections_summarized", len(sections))
	if len(sections) < len(spans) {
		what = fmt.Sprintf("a summary of %d of its %d parts (the others could not be read), in order,", len(sections), len(spans))
	}
	summary, err := s.callSummary(ctx, model, documentSummaryPrompt, map[string]string{
		"What": what, "Title": title, "Text": strings.TrimSpace(b.String()),
	}, 700)
	if err != nil {
		return err
	}
	return s.summaries.SaveDocumentSummary(ctx, doc.ID, doc.LeaseToken, summary)
}

// summarizeSections writes the summary of every section not saved yet,
// summaryWorkers at a time. A failed section is skipped (the document
// summary notes the gap); only a cancelled context or a lost lease stops it.
func (s *DocumentService) summarizeSections(ctx context.Context, model llm.Client, doc *models.Document, title string, chunks []*models.Chunk, spans []sectionSpan) error {
	done, err := s.summaries.ListSections(ctx, doc.ID)
	if err != nil {
		return err
	}
	have := map[int]bool{}
	for _, sec := range done {
		have[sec.Seq] = true
	}

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		stopErr error
		failed  int
	)
	slots := make(chan struct{}, summaryWorkers)
	for seq, sp := range spans {
		if have[seq] {
			continue
		}
		mu.Lock()
		stop := stopErr != nil
		mu.Unlock()
		if stop || ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(seq int, sp sectionSpan) {
			defer wg.Done()
			defer func() { <-slots }()

			part := chunks[sp.first : sp.last+1]
			text := joinChunks(part)
			if len(text) > summarySectionChars {
				text = excerptDocument(part, nil, summarySectionChars)
			}
			heading := ""
			if sp.title != "" {
				heading = `, "` + sp.title + `"`
			}
			summary, err := s.callSummary(ctx, model, sectionSummaryPrompt, map[string]string{
				"Title": title, "Part": fmt.Sprint(seq + 1), "Parts": fmt.Sprint(len(spans)),
				"Heading": heading, "Text": text,
			}, 400)
			if err == nil {
				err = s.summaries.SaveSection(ctx, &models.DocumentSection{
					DocumentID: doc.ID, Seq: seq, Title: sp.title,
					FirstChunk: part[0].ChunkIndex, LastChunk: part[len(part)-1].ChunkIndex, Summary: summary,
				})
			}
			if err != nil {
				mu.Lock()
				defer mu.Unlock()
				if ctx.Err() != nil {
					stopErr = ctx.Err()
					return
				}
				failed++
				trace.Logf(ctx, "Summary of part %d of %s failed: %v", seq+1, doc.FileName, err)
			}
		}(seq, sp)
	}
	wg.Wait()
	if stopErr != nil {
		return stopErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	trace.Logf(ctx, "Summarized %d of %d parts of %s (%d failed)", len(spans)-len(have)-failed, len(spans), doc.FileName, failed)
	return nil
}

// callSummary fills prompt and returns the model's trimmed reply.
func (s *DocumentService) callSummary(ctx context.Context, model llm.Client, prompt string, fields map[string]string, maxTokens int) (string, error) {
	pairs := make([]string, 0, 2*len(fields))
	for k, v := range fields {
		pairs = append(pairs, "{{."+k+"}}", v)
	}
	resp, err := model.Chat(ctx, []llm.Message{{Role: "user", Content: strings.NewReplacer(pairs...).Replace(prompt)}},
		llm.Options{Temperature: 0.1, MaxTokens: maxTokens})
	if err != nil {
		return "", err
	}
	resp = strings.TrimSpace(resp)
	if resp == "" {
		return "", errors.New("empty summary")
	}
	return resp, nil
}

// summaryGist is the first sentence of a summary, for one-line listings.
func summaryGist(summary string, max int) string {
	s := strings.TrimSpace(summary)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, ". "); i >= 0 {
		s = s[:i+1]
	}
	s = strings.TrimSpace(strings.TrimLeft(s, "#*- "))
	if len(s) > max {
		cut := strings.LastIndexByte(s[:max], ' ')
		if cut < max/2 {
			cut = max
		}
		s = strings.TrimSpace(s[:cut]) + "…"
	}
	return s
}

// summarizedBefore reports whether doc's trace has a finished summary step.
func summarizedBefore(doc *models.Document) bool {
	var steps []models.IngestStep
	if len(doc.IngestTrace) == 0 || json.Unmarshal(doc.IngestTrace, &steps) != nil {
		return false
	}
	for _, st := range steps {
		if st.Stage == models.StepSummarize && st.Status == models.StepOK {
			return true
		}
	}
	return false
}
