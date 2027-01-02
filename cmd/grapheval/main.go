// Command grapheval measures how well a model finds the things and
// connections in documents. By default it reads made-up documents with known
// answers (internal/evaldata/graph) and scores the result. It stores nothing;
// it only calls the model, with the key in $OPENAI_API_KEY.
//
//	go run ./cmd/grapheval -dry-run            # calls and cost, no model call
//	go run ./cmd/grapheval                     # score the made-up documents
//	go run ./cmd/grapheval -questions          # how questions to Graph search are understood
//	go run ./cmd/grapheval -files tmp/resume   # show what real files give (no score)
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/graph"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
	pb "github.com/salman/knowledge-base/proto/docreader"
	"golang.org/x/sync/errgroup"
)

// Targets from the plan: below them, extraction is changed before more is
// built on it.
const (
	targetPrecision = 0.90
	targetRecall    = 0.80
)

// readAtOnce is how many documents are read at the same time.
const readAtOnce = 8

// document is one text to read, with its answers when they are known.
type document struct {
	title    string
	template graph.Template
	chunks   []*models.Chunk
	answers  *evaldata.GraphDoc
}

func main() {
	model := flag.String("model", "", "chat model (default: $CHAT_MODEL, else gpt-4o-mini)")
	files := flag.String("files", "", "read the files in this folder instead, through DocReader; prints what was found, no score")
	template := flag.String("template", "resume", "template for -files")
	only := flag.String("only", "", "only documents whose id or file name starts with this")
	questions := flag.Bool("questions", false, "test how search questions are understood instead (one short call each)")
	dryRun := flag.Bool("dry-run", false, "print the number of model calls and the likely cost, and stop")
	priceIn := flag.Float64("price-in", 0.15, "dollars per million input tokens, for -dry-run")
	priceOut := flag.Float64("price-out", 0.60, "dollars per million output tokens, for -dry-run")
	asJSON := flag.Bool("json", false, "print the full report as JSON")
	flag.Parse()
	log.SetFlags(0)

	_ = godotenv.Load()
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	var docs []document
	if !*questions {
		if docs, err = load(cfg, *files, *template, *only); err != nil {
			log.Fatal(err)
		}
		if len(docs) == 0 {
			log.Fatal("no documents to read")
		}
	}
	if *model == "" {
		*model = os.Getenv("CHAT_MODEL")
	}
	if *model == "" {
		*model = "gpt-4o-mini"
	}
	if *dryRun && !*questions {
		printCost(docs, *model, *priceIn, *priceOut)
		return
	}
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		log.Fatal("OPENAI_API_KEY is not set")
	}
	client := llm.NewOpenAIClientWithModel(key, cfg.LLM.OpenAIBaseURL, *model)
	if *questions {
		askQuestions(client, *model)
		return
	}
	run(docs, client, *model, *asJSON)
}

// askQuestions prints the questions that did not become the expected form.
func askQuestions(client llm.Client, model string) {
	sets, err := evaldata.LoadQuestions()
	if err != nil {
		log.Fatal(err)
	}
	right, all := 0, 0
	for _, set := range sets {
		tpl, ok := graph.TemplateByID(set.Template)
		if !ok {
			log.Fatalf("unknown template %q", set.Template)
		}
		for _, q := range set.Questions {
			all++
			form, notUsed, err := graph.ReadQuestion(context.Background(), client, model, tpl.Schema, q[0])
			got := form.String()
			if len(notUsed) > 0 {
				got += " | " + strings.Join(notUsed, ", ")
			}
			if err == nil && strings.EqualFold(got, q[1]) {
				right++
				continue
			}
			fmt.Printf("%s\n  want %s\n  got  %s %v\n", q[0], q[1], got, err)
		}
	}
	fmt.Printf("%s: %d of %d questions understood\n", model, right, all)
}

func load(cfg *config.Config, dir, templateID, only string) ([]document, error) {
	if dir != "" {
		return loadFiles(cfg, dir, templateID, only)
	}
	sets, err := evaldata.LoadGraph()
	if err != nil {
		return nil, err
	}
	var out []document
	for _, set := range sets {
		tpl, ok := graph.TemplateByID(set.Template)
		if !ok {
			return nil, fmt.Errorf("unknown template %q", set.Template)
		}
		for _, d := range set.Documents {
			if strings.HasPrefix(d.ID, only) {
				out = append(out, document{title: d.Title, template: tpl, chunks: splitText(d.Text), answers: &d})
			}
		}
	}
	return out, nil
}

// splitText cuts a made-up text at blank lines, about as DocReader would.
func splitText(text string) []*models.Chunk {
	var out []*models.Chunk
	for part := range strings.SplitSeq(text, "\n\n") {
		if n := len(out); n > 0 && len(out[n-1].Content)+len(part) < 500 {
			out[n-1].Content += "\n\n" + part
			continue
		}
		out = append(out, &models.Chunk{ID: fmt.Sprintf("p%d", len(out)+1), Content: part, Metadata: `{"page":1}`})
	}
	return out
}

func loadFiles(cfg *config.Config, dir, templateID, only string) ([]document, error) {
	tpl, ok := graph.TemplateByID(templateID)
	if !ok {
		return nil, fmt.Errorf("unknown template %q", templateID)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	reader := service.NewDocReaderClient(cfg.DocReader.Addr, 5*time.Minute)
	var out []document
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), only) {
			continue
		}
		chunks, err := parseFile(reader, cfg, filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		out = append(out, document{title: entry.Name(), template: tpl, chunks: chunks})
	}
	return out, nil
}

func parseFile(reader *service.DocReaderClient, cfg *config.Config, path string) ([]*models.Chunk, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	var chunks []*models.Chunk
	_, err = reader.ParseStream(context.Background(), f, info.Size(), filepath.Base(path), strings.TrimPrefix(filepath.Ext(path), "."),
		cfg.KnowledgeBase.ChunkSize, cfg.KnowledgeBase.ChunkOverlap, func(batch []*pb.DocChunk) error {
			for _, c := range batch {
				chunks = append(chunks, &models.Chunk{ID: fmt.Sprintf("c%d", c.GetSeq()), Content: c.GetContent(), Metadata: c.GetMetadata()})
			}
			return nil
		})
	return chunks, err
}

func printCost(docs []document, model string, priceIn, priceOut float64) {
	calls, in, out := 0, 0, 0
	for _, d := range docs {
		e := graph.EstimateCost(d.template.Schema, d.title, graph.Windows(d.chunks))
		calls, in, out = calls+e.Calls, in+e.InputTokens, out+e.OutputTokens
	}
	fmt.Printf("%d documents, %d model calls to %s, about %d tokens in and %d out: about $%.3f at $%.2f / $%.2f per million.\n",
		len(docs), calls, model, in, out, (float64(in)*priceIn+float64(out)*priceOut)/1e6, priceIn, priceOut)
}

// result is the outcome for one document.
type result struct {
	ID         string           `json:"id"`
	Error      string           `json:"error,omitempty"`
	Score      *graph.DocScore  `json:"score,omitempty"`
	Extraction graph.Extraction `json:"extraction"`
}

func run(docs []document, client llm.Client, model string, asJSON bool) {
	started := time.Now()
	total := map[string]*graph.Score{}
	var order []string
	var results []result
	failed := 0
	read := make([]result, len(docs))
	var g errgroup.Group
	g.SetLimit(readAtOnce)
	for i, d := range docs {
		g.Go(func() error {
			reader := graph.Reader{Client: client, Model: model, Schema: d.template.Schema}
			e, err := reader.ReadDocument(context.Background(), d.title, graph.Windows(d.chunks), nil)
			read[i] = result{ID: d.title, Extraction: e}
			if err != nil {
				read[i].Error = err.Error()
			}
			return nil
		})
	}
	_ = g.Wait()
	for i, d := range docs {
		r, e := read[i], read[i].Extraction
		if r.Error != "" {
			failed++
		}
		if d.answers != nil {
			r.ID = d.answers.ID
			s, err := graph.ScoreDoc(d.template.Schema, *d.answers, e)
			if err != nil {
				log.Fatal(err)
			}
			r.Score = &s
			if total[d.template.ID] == nil {
				total[d.template.ID] = &graph.Score{}
				order = append(order, d.template.ID)
			}
			total[d.template.ID].Add(s.Score)
		}
		results = append(results, r)
		if !asJSON {
			printResult(r)
		}
	}
	if asJSON {
		b, _ := json.MarshalIndent(map[string]any{"model": model, "totals": total, "results": results}, "", "  ")
		fmt.Println(string(b))
		return
	}
	fmt.Printf("\n%s, %d documents, %d failed, %s\n", model, len(docs), failed, time.Since(started).Round(time.Second))
	var all graph.Score
	for _, id := range order {
		printScore(id, *total[id])
		all.Add(*total[id])
	}
	if len(order) == 0 {
		return
	}
	printScore("all", all)
	verdict := "reached"
	if failed > 0 || all.Precision() < targetPrecision || all.Recall() < targetRecall {
		verdict = "NOT reached"
	}
	fmt.Printf("target (%.0f%% correct, %.0f%% found): %s\n", 100*targetPrecision, 100*targetRecall, verdict)
}

func printScore(name string, s graph.Score) {
	fmt.Printf("  %-9s correct %3.0f%% (%d of %d kept)   found %3.0f%% (%d of %d)   dates right %3.0f%% (%d of %d)\n",
		name, 100*s.Precision(), s.Correct, s.Kept, 100*s.Recall(), s.Found, s.Expected, 100*s.DateAccuracy(), s.DatesOK, s.Dated)
}

func printResult(r result) {
	if r.Error != "" {
		fmt.Printf("\n✗ %s: %s\n", r.ID, r.Error)
		return
	}
	if r.Score == nil {
		printFound(r)
		return
	}
	if len(r.Score.Missing)+len(r.Score.Wrong)+len(r.Score.BadDates) == 0 {
		return
	}
	fmt.Printf("\n%s\n", r.ID)
	for label, lines := range map[string][]string{"missing": r.Score.Missing, "wrong": r.Score.Wrong, "dates": r.Score.BadDates} {
		for _, line := range lines {
			fmt.Printf("  %-8s %s\n", label, line)
		}
	}
	if len(r.Extraction.Dropped) > 0 {
		fmt.Printf("  dropped  %v\n", r.Extraction.Dropped)
	}
}

func printFound(r result) {
	e := r.Extraction
	fmt.Printf("\n%s\n", r.ID)
	if s := e.SubjectOf(); s != nil {
		fmt.Printf("  about: %s %v\n", s.Name, e.Entities[e.Subject].Attrs)
	}
	for _, f := range e.Facts {
		fmt.Printf("  %-18s %-35s %-28s %-20s %.1f  %q\n", f.Type, e.Entities[f.To].Name, f.Dates, f.Period.Start+" "+f.Period.End, f.Confidence, f.Quote)
	}
	fmt.Printf("  dropped: %v\n", e.Dropped)
}
