// Command chateval measures the chat planner and answers on fixed, made-up
// documents (internal/evaldata/planner.json and answers.json). It reads no
// stored data; it only calls the model, with the key in $OPENAI_API_KEY.
//
//	go run ./cmd/chateval                      # both suites
//	go run ./cmd/chateval -suite planner -json # one suite, full JSON report
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/joho/godotenv"
	"github.com/salman/knowledge-base/internal/config"
	"github.com/salman/knowledge-base/internal/evaldata"
	"github.com/salman/knowledge-base/internal/service"
	"github.com/salman/knowledge-base/internal/service/llm"
)

func main() {
	suite := flag.String("suite", "all", "planner, answers or all")
	model := flag.String("model", "", "chat model (default: $CHAT_MODEL, else gpt-4o-mini)")
	judge := flag.String("judge-model", "", "model grading the answers (default: -model)")
	asJSON := flag.Bool("json", false, "print the full report as JSON")
	flag.Parse()

	_ = godotenv.Load()
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		log.Fatal("OPENAI_API_KEY is not set")
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if *model == "" {
		*model = firstNonEmpty(os.Getenv("CHAT_MODEL"), "gpt-4o-mini")
	}
	if *judge == "" {
		*judge = *model
	}
	ctx := llm.WithClients(context.Background(), map[llm.Provider]llm.Client{
		llm.ProviderOpenAI: llm.NewOpenAIClientWithModel(key, cfg.LLM.OpenAIBaseURL, *model),
	})
	log.SetOutput(os.Stderr)

	out := map[string]any{"model": *model, "judge_model": *judge}
	if *suite == "all" || *suite == "planner" {
		data, err := evaldata.LoadPlanner()
		if err != nil {
			log.Fatalf("planner dataset: %v", err)
		}
		r := service.RunPlannerEval(ctx, cfg, data)
		out["planner"] = r
		if !*asJSON {
			printPlanner(r)
		}
	}
	if *suite == "all" || *suite == "answers" {
		data, err := evaldata.LoadAnswers()
		if err != nil {
			log.Fatalf("answer dataset: %v", err)
		}
		r := service.RunAnswerEval(ctx, cfg, *judge, data)
		out["answers"] = r
		if !*asJSON {
			printAnswers(r)
		}
	}
	if *asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
	}
}

func printPlanner(r service.PlannerEvalReport) {
	fmt.Printf("\nPLANNER  %d cases, %d model calls, %d fallbacks\n", r.Cases, r.ModelCalls, r.Fallbacks)
	fmt.Printf("  operation right %.0f%%   documents right %.0f%%   both %.0f%%   split right %.0f%%   query right %.0f%%\n",
		100*r.OpAccuracy, 100*r.DocsAccuracy, 100*r.BothAccuracy, 100*r.PartsAccuracy, 100*r.QueryAccuracy)
	for _, c := range r.Results {
		if c.OpOK && c.DocsOK && c.PartsOK && c.QueryOK {
			continue
		}
		want := strings.Join(c.WantOp, "|")
		if len(c.WantDocs) > 0 {
			want += " " + strings.Join(c.WantDocs, ", ")
		}
		got := c.GotOp
		if len(c.GotDocs) > 0 {
			got += " " + strings.Join(c.GotDocs, ", ")
		}
		if len(c.GotSearches) > 0 {
			got += fmt.Sprintf(" searches %q", c.GotSearches)
		} else if !c.PartsOK {
			got += " not split"
		}
		if !c.QueryOK {
			got += fmt.Sprintf(" query %q", c.GotQuery)
		}
		fmt.Printf("  ✗ %-28s %q\n      want %s\n      got  %s (%s)\n", c.Name, c.Question, want, got, c.Source)
	}
}

func printAnswers(r service.AnswerEvalReport) {
	fmt.Printf("\nANSWERS  %d cases, %d model calls\n", r.Cases, r.ModelCalls)
	fmt.Printf("  fact recall %.0f%%   all facts %.0f%%   faithful %.0f%%   citations right %.0f%%   declines right %.0f%%\n",
		100*r.FactRecall, 100*r.AllFactsRate, 100*r.Faithfulness, 100*r.CitationAccuracy, 100*r.DeclineAccuracy)
	for _, c := range r.Results {
		var issues []string
		if c.Error != "" {
			issues = append(issues, c.Error)
		}
		for i, ok := range c.FactsFound {
			if !ok {
				issues = append(issues, "missing fact: "+c.Facts[i])
			}
		}
		for _, u := range c.Unsupported {
			issues = append(issues, "unsupported: "+u)
		}
		if len(c.InvalidCitations) > 0 {
			issues = append(issues, fmt.Sprintf("cites missing sources %v", c.InvalidCitations))
		}
		if len(c.MissingCitations) > 0 {
			issues = append(issues, fmt.Sprintf("does not cite %v", c.MissingCitations))
		}
		if c.Error == "" && !c.CitationsOK && len(c.InvalidCitations) == 0 && len(c.MissingCitations) == 0 {
			issues = append(issues, "no citations")
		}
		if c.Error == "" && c.Unanswerable && !c.DeclineOK {
			issues = append(issues, "did not say the sources lack the answer")
		}
		if len(issues) == 0 {
			continue
		}
		fmt.Printf("  ✗ %-24s %q\n", c.Name, c.Question)
		for _, i := range issues {
			fmt.Printf("      - %s\n", i)
		}
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
