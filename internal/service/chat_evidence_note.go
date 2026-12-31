package service

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
)

const (
	// maxEvidenceLines is how many lines of the sources the note repeats.
	maxEvidenceLines = 4
	// maxEvidenceChars caps one of them.
	maxEvidenceChars = 300
	// maxLeads is how many names without a source it lists.
	maxLeads = 3
)

// evidence is what the app itself finds in the sources for a question, by
// comparing words. It costs no model call.
type evidence struct {
	about   string       // the names the question is about
	lines   []sourceLine // closest to the question
	missing []string     // its words, when it asks yes or no and no line about the subject has any
	leads   []string     // named in those lines, but the fact asked for is not given
}

type sourceLine struct {
	source int
	text   string
}

// note tells the model what was found. It goes last, where small models
// follow it best.
func (e evidence) note() string {
	var b strings.Builder
	if len(e.lines) > 0 {
		b.WriteString("Closest lines in the knowledge:\n")
		for _, l := range e.lines {
			fmt.Fprintf(&b, "> %s [%d]\n", truncate(l.text, maxEvidenceChars), l.source)
		}
	}
	if len(e.missing) > 0 {
		fmt.Fprintf(&b, "The knowledge about %s does not have these words of the question: %s. Unless a source says it in other words, the knowledge does not state it: say so, and do not answer yes or no.\n", e.about, strings.Join(e.missing, ", "))
	}
	if len(e.leads) > 0 {
		fmt.Fprintf(&b, "No source is about %s; the knowledge only names it. Facts about other things are not facts about it.\n", strings.Join(e.leads, " or "))
	}
	return strings.TrimSpace(b.String())
}

// evidenceIn finds the evidence for a lookup in its sources. Resume chats
// have none: their profiles are not among the sources.
func (p *chatPipelineContext) evidenceIn(sources []string) evidence {
	if p.plan == nil || p.plan.Op != PlanLookup || p.kbType == "resume" {
		return evidence{}
	}
	question := firstNonEmpty(p.rewrittenQuery, p.request.Query)
	return subjectOf(p.request.Query, p.rewrittenQuery).evidence(question, sources)
}

// candidate is a line with the words and names of the question it has.
type candidate struct {
	sourceLine
	has map[string]bool
}

// evidence picks lines until they have all words and names of the question
// that the sources about the subject have.
func (s subject) evidence(question string, sources []string) evidence {
	var titles, text strings.Builder
	for _, source := range sources {
		title, _, _ := strings.Cut(source, "\n")
		titles.WriteString(title + "\n")
	}
	// The names that have sources of their own. Others, such as "multi-region",
	// are words like the rest.
	names := slices.Compact(slices.Sorted(slices.Values(s.names)))
	inTitles := func(name string) bool { return containsName(titles.String(), name) }
	titled := slices.ContainsFunc(names, inTitles)
	if titled {
		names = slices.DeleteFunc(names, func(name string) bool { return !inTitles(name) })
	}
	found := evidence{about: strings.Join(names, " or ")}
	asked, kinds := askedWords(question, names)
	onlyKinds := len(asked) == 0
	if onlyKinds {
		asked, kinds = kinds, nil
	}
	terms := slices.Concat(asked, kinds, names)

	about := subject{names: names, words: s.words}
	var lines, others []candidate
	for i, source := range sources {
		title, body, _ := strings.Cut(source, "\n")
		related := about.in(source)
		if related {
			text.WriteString(source)
		}
		for _, line := range linesOf(body) {
			c := candidate{sourceLine{i + 1, line}, termsIn(line, terms, names)}
			// In a source about something else, the line itself has to name it.
			if related && (!titled || about.in(title) || hasAny(c.has, names)) {
				lines = append(lines, c)
			} else {
				others = append(others, c)
			}
		}
	}

	relevant := slices.DeleteFunc(slices.Clone(lines), func(c candidate) bool { return !hasAny(c.has, asked) })
	weights := rarity(lines)
	covered := map[string]bool{}
	first := 0.0
	for len(found.lines) < maxEvidenceLines && len(relevant) > 0 {
		best, score := closestLine(relevant, weights, covered, func(fresh float64, c candidate) bool {
			return fresh >= first/5 || slices.ContainsFunc(names, func(name string) bool { return c.has[name] && !covered[name] })
		})
		if best == nil {
			break
		}
		if first == 0 { // from now on lines with just the name help too, such as table rows
			first, relevant = score, lines
		}
		for term := range best.has {
			covered[term] = true
		}
		found.lines = append(found.lines, best.sourceLine)
		if hasAny(best.has, names) {
			for _, name := range leadsIn(*best, question, asked, titles.String(), slices.Concat(lines, others)) {
				if len(found.leads) < maxLeads && !slices.Contains(found.leads, name) {
					found.leads = append(found.leads, name)
				}
			}
		}
	}
	// Other questions may be answered in other words; the model sees that itself.
	if len(found.lines) == 0 && !onlyKinds && asksYesOrNo(question) && sharesWord(withoutNames(question, names), text.String()) {
		found.missing = asked
	}
	return found
}

// closestLine is the line with the rarest words of the question that no line
// has covered yet; nil when none is good enough.
func closestLine(lines []candidate, weights map[string]float64, covered map[string]bool, enough func(fresh float64, c candidate) bool) (best *candidate, score float64) {
	for i, line := range lines {
		fresh, known := 0.0, 0.0
		for term := range line.has {
			if covered[term] {
				known += weights[term]
			} else {
				fresh += weights[term]
			}
		}
		if total := fresh + known/2; fresh > 0 && total > score+1e-9 && enough(fresh, line) {
			best, score = &lines[i], total
		}
	}
	return best, score
}

// leadsIn are the names in a line that may have the rest of the answer: the
// line leaves words of the question open, and nothing says them about the name.
func leadsIn(line candidate, question string, asked []string, titles string, all []candidate) []string {
	open := slices.DeleteFunc(slices.Clone(asked), func(w string) bool { return line.has[w] })
	if len(open) == 0 {
		return nil
	}
	exact, _ := namesIn(truncate(line.text, maxEvidenceChars))
	return slices.DeleteFunc(exact, func(name string) bool {
		return containsName(question, name) || hasEveryWord(splitWords(name), question) || containsName(titles, name) ||
			slices.ContainsFunc(all, func(c candidate) bool { return hasAny(c.has, open) && containsName(c.text, name) })
	})
}

// yesOrNo are the words that start a question for a yes or a no.
var yesOrNo = wordSet(`is are was were do does did has have had can could will would should may might must
	isn't aren't wasn't weren't don't doesn't didn't hasn't haven't can't won't`)

func asksYesOrNo(question string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(question), " ")
	return yesOrNo[strings.ToLower(first)]
}

// askedWords are the words of a question that say what is asked. Those right
// next to a name mostly say what kind of thing it is ("Site A-1", "the
// billing-api service"), so they are kept apart.
func askedWords(question string, names []string) (asked, kinds []string) {
	var tokens []string
	for _, token := range strings.FieldsFunc(question, func(r rune) bool { return !isWordRune(r) && !isJoiner(r) }) {
		if token = strings.ToLower(strings.TrimFunc(token, isJoiner)); token != "" {
			tokens = append(tokens, token)
		}
	}
	isName := func(i int) bool { return i >= 0 && i < len(tokens) && slices.Contains(names, tokens[i]) }
	for i, token := range tokens {
		words := ownWords(token)
		if strings.ContainsFunc(token, isJoiner) {
			words = []string{token} // "multi-region" is not just any region
		}
		for _, w := range words {
			switch {
			case isName(i) || slices.Contains(asked, w) || !strings.ContainsFunc(w, unicode.IsLetter):
			case isName(i-1) || isName(i+1):
				kinds = append(kinds, w)
			default:
				asked = append(asked, w)
			}
		}
	}
	return asked, kinds
}

// withoutNames are all words of a question except its names.
func withoutNames(question string, names []string) []string {
	var parts []string
	for _, name := range names {
		parts = append(parts, splitWords(name)...)
	}
	return slices.DeleteFunc(splitWords(question), func(w string) bool { return slices.Contains(parts, w) })
}

// linesOf splits a source into sentences, list items and table rows.
func linesOf(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "#") || strings.HasPrefix(line, "<!--") {
			continue // a heading or a page mark
		}
		for _, sentence := range strings.SplitAfter(line, ". ") {
			if sentence = strings.TrimSpace(sentence); hasWords(sentence) {
				lines = append(lines, sentence)
			}
		}
	}
	return lines
}

// termsIn are the terms a line has: names and joined words exactly, others in
// any form.
func termsIn(line string, terms, names []string) map[string]bool {
	stems := wordStems(line)
	has := map[string]bool{}
	for _, term := range terms {
		exact := slices.Contains(names, term) || strings.ContainsFunc(term, isJoiner)
		if exact && containsName(line, term) || !exact && stems[wordStem(term)] {
			has[term] = true
		}
	}
	return has
}

// rarity weighs each term by how few of the lines have it.
func rarity(lines []candidate) map[string]float64 {
	count := map[string]float64{}
	for _, line := range lines {
		for term := range line.has {
			count[term]++
		}
	}
	for term, n := range count {
		count[term] = math.Log(1 + float64(len(lines))/n)
	}
	return count
}

func hasAny(has map[string]bool, terms []string) bool {
	return slices.ContainsFunc(terms, func(term string) bool { return has[term] })
}
