package service

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// titled is a source as the model sees it.
func titled(title string, lines ...string) string {
	return "--- Source [1] · " + title + " ---\n" + strings.Join(lines, "\n") + "\n\n"
}

func evidenceFor(question string, sources ...string) evidence {
	return subjectOf(question, question).evidence(question, sources)
}

func TestEvidence_TheClosestLines(t *testing.T) {
	features := titled("billing-api > Features", "- billing-api does not support webhooks.", "- billing-api supports bulk import.", "- billing-api supports multi-region writes.")
	other := titled("orders-api > Features", "- orders-api does not support multi-region writes.")
	sites := []string{titled("Site A-1", "Site A-1 opened in 2011. Site A-1 has 13 dock doors."), titled("Site B-2", "Site B-2 has 49 dock doors.", "Site B-2 is a hub.")}
	incidents := titled("Incidents", "| Incident | Severity | Root cause |", "|---|---|---|", "| INC-7 | SEV2 | disk full |", "| INC-8 | SEV3 | bad deploy |")
	for _, c := range []struct {
		question string
		sources  []string
		want     []string
	}{
		{"Does billing-api support multi-region writes?", []string{other, features}, []string{"- billing-api supports multi-region writes."}},
		{"Which has more dock doors, Site A-1 or Site B-2?", sites, []string{"Site A-1 has 13 dock doors.", "Site B-2 has 49 dock doors."}},
		{"What severity was incident INC-8?", []string{incidents}, []string{"| Incident | Severity | Root cause |", "| INC-8 | SEV3 | bad deploy |"}},
		{"how long are refunds open", []string{titled("Policy", "Refund requests stay open for 30 days.", "Shipping is free.")}, []string{"Refund requests stay open for 30 days."}},
		{"Which port does ship-api-batch listen on (not ship-api)?", []string{titled("ship-api", "ship-api listens on port 80."), titled("ship-api-batch", "ship-api-batch listens on port 81.", "ship-api-batch has 2 replicas.", "ship-api-batch retries.", "ship-api-batch logs.")}, []string{"ship-api listens on port 80.", "ship-api-batch listens on port 81."}},
		{"How long did it take to resolve INC-8?", []string{titled("Incidents", "INC-7 was resolved in 5 minutes.", "INC-8 was resolved in 45 minutes.")}, []string{"INC-8 was resolved in 45 minutes."}},
		{"Which tool alerts the on-call engineer of billing-api?", []string{titled("orders-api > Alerts", "orders-api is called by billing-api.", "Its alerts go to the on-call engineer by PagerTool."), titled("billing-api", "billing-api pages its engineer by BeepTool.", "<!-- PAGE 7, tool list -->")}, []string{"billing-api pages its engineer by BeepTool."}},
		{"Who owns billing-api-v2?", []string{features}, nil},
		{"billing-api का मालिक कौन है", []string{features}, nil},
	} {
		var got []string
		for _, l := range evidenceFor(c.question, c.sources...).lines {
			got = append(got, l.text)
		}
		slices.Sort(got)
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: lines %q, want %q", c.question, got, c.want)
		}
	}
	if l := evidenceFor("Does billing-api support multi-region writes?", other, features).lines; l[0].source != 2 {
		t.Errorf("the line comes from source %d, want 2", l[0].source)
	}
}

func TestEvidence_NamesWithoutASource(t *testing.T) {
	const question = "Which team owns the service that billing-api uses for audit logging?"
	overview := titled("billing-api > Overview", "billing-api is owned by Team Heron.")
	uses := titled("billing-api > Dependencies", "billing-api depends on log-sink for audit logging.")
	for name, c := range map[string]struct {
		question string
		sources  []string
		want     []string
	}{
		"its owner is not there":       {question, []string{overview, uses}, []string{"log-sink"}},
		"it has a source":              {question, []string{overview, uses, titled("log-sink > Overview", "Owner: Team Skua.")}, nil},
		"another line has the owner":   {question, []string{overview, uses, titled("Notes", "log-sink is owned by Team Skua.")}, nil},
		"the name is the answer":       {"Which datastore does billing-api use?", []string{titled("billing-api", "The datastore of billing-api is postgres-14.")}, nil},
		"words of the question":        {"Is billing-api restarted the same day an alert fires?", []string{titled("billing-api", "billing-api has same-day restarts.")}, nil},
		"not next to the thing asked":  {question, []string{overview, titled("orders-api", "orders-api depends on queue-9 for audit logging.")}, nil},
		"a long list of names":         {question, []string{titled("billing-api", "Audit logging of billing-api goes to a-1, a-1, a-2, a-3, a-4 and a-5.")}, []string{"a-1", "a-2", "a-3"}},
		"a question without any names": {"which team owns the audit logging", []string{titled("Notes", "Audit logging runs on log-sink.")}, nil},
	} {
		if got := evidenceFor(c.question, c.sources...).leads; !slices.Equal(got, c.want) {
			t.Errorf("%s: leads %q, want %q", name, got, c.want)
		}
	}
}

func TestEvidence_WordsNoSourceHas(t *testing.T) {
	source := titled("billing-api > Features", "- billing-api does not support webhooks.", "**Language:** Kotlin | **Region:** North", "It is deployed daily.")
	other := titled("orders-api > Features", "- orders-api supports multi-region writes and gRPC streaming.")
	for question, want := range map[string][]string{
		"Does billing-api support gRPC streaming?":        {"grpc", "streaming"},
		"Does billing-api support multi-region writes?":   {"multi-region", "writes"},
		"Which database engine powers billing-api?":       nil, // may be there in other words
		"Is it true that billing-api has a paid plan?":    {"true", "paid", "plan"},
		"Who is in charge of billing-api?":                nil,
		"What programming language is billing-api using?": nil, // a line has one of the words
		"Who runs billing-api?":                           nil, // too little to go by
		"billing-api का मालिक कौन है और वह कहाँ रहता है": nil, // another language
		"Does stock-api support gRPC streaming?": nil, // no source about it at all
	} {
		if got := evidenceFor(question, other, source).missing; !slices.Equal(got, want) {
			t.Errorf("%q: missing %q, want %q", question, got, want)
		}
	}
}

func TestEvidence_TheNoteIsTheLastThingTheModelReads(t *testing.T) {
	const question = "Which team owns the system Site X runs its warehouse on?"
	f, model, repo := toolChat(t, looksUp(ownerQuery), says("Team Heron [2]."))
	repo.hits[question] = repo.hits[siteQuestion]
	if err := f.ask(context.Background(), question); err != nil {
		t.Fatal(err)
	}
	prompt := model.answered[0][len(model.answered[0])-1].Content
	asks, rule := strings.Index(prompt, "Question: "+question), strings.Index(prompt, "about slot-sync, such as")
	line, lead := strings.Index(prompt, "> Site X runs on slot-sync. [1]"), strings.LastIndex(prompt, "slot-sync")
	if asks < 0 || rule < asks || line < rule || lead < line+len("> Site X runs on slot-sync. [1]") {
		t.Fatalf("want question, rule, closest line, name without a source; got %q", prompt[max(0, asks):])
	}
	if note := (evidence{}).note(); note != "" {
		t.Fatalf("nothing found, but the note is %q", note)
	}
}

func TestEvidence_OnlyForLookups(t *testing.T) {
	for name, c := range map[string]struct {
		op   PlanOp
		kb   string
		want bool
	}{
		"lookup":  {PlanLookup, "general", true},
		"summary": {PlanSummarize, "general", false},
		"resumes": {PlanLookup, "resume", false}, // the profiles are not in the sources
	} {
		const question = "What does Site X-1 run on?"
		p := &chatPipelineContext{kbType: c.kb, plan: &QueryPlan{Op: c.op}, request: &ChatRequest{Query: question}, rewrittenQuery: question}
		if got := p.evidenceIn([]string{titled("Site X-1", "Site X-1 runs on slot-sync.")}); (len(got.lines) > 0) != c.want {
			t.Errorf("%s: evidence = %+v", name, got)
		}
	}
}
