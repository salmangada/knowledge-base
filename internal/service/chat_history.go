package service

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// minHistoryAnswer is the least of an older answer worth sending.
const minHistoryAnswer = 200

// modelHistory is the conversation as the models get it: answered questions
// only, answers without citation numbers (they point at earlier sources) and
// follow-up suggestions. The last round is whole; older ones, newest first,
// share what is left of budget characters (0 = no limit).
func modelHistory(messages []*models.Message, budget int) []llm.Message {
	type round struct{ question, answer string }
	var rounds []round
	for i := 0; i+1 < len(messages); i++ {
		q, a := messages[i], messages[i+1]
		if q.Role != models.RoleUser || a.Role != models.RoleAssistant {
			continue
		}
		if answer := stripCitations(StripFollowups(a.Content)); strings.TrimSpace(answer) != "" {
			rounds = append(rounds, round{q.Content, answer})
		}
	}

	first := len(rounds)
	left := budget
	for i := len(rounds) - 1; i >= 0; i-- {
		r := &rounds[i]
		if budget > 0 && i < len(rounds)-1 {
			room := left - len(r.question)
			if len(r.answer) > room {
				if room < minHistoryAnswer {
					break
				}
				r.answer = truncate(r.answer, room)
			}
		}
		left -= len(r.question) + len(r.answer)
		first = i
	}

	history := make([]llm.Message, 0, 2*(len(rounds)-first))
	for _, r := range rounds[first:] {
		history = append(history,
			llm.Message{Role: string(models.RoleUser), Content: r.question},
			llm.Message{Role: string(models.RoleAssistant), Content: r.answer})
	}
	return history
}

// citationOrCode matches code (left alone) or, as group 1, a run of
// citations such as " [1][2], [3-5]".
var citationOrCode = func() *regexp.Regexp {
	const cite = `\[\d{1,3}(?:\s*[,–-]\s*\d{1,3})*\]`
	return regexp.MustCompile("```[\\s\\S]*?(?:```|$)|~~~[\\s\\S]*?(?:~~~|$)|`[^`\n]+`|([ \t]*" + cite + "(?:[ \t]*,?[ \t]*" + cite + ")*)")
}()

var numberOrRange = regexp.MustCompile(`(\d{1,3})(?:\s*[–-]\s*(\d{1,3}))?`)

// citedNumbers returns the source numbers an answer cites, in order, with
// repeats.
func citedNumbers(text string) []int {
	var out []int
	for _, m := range citationOrCode.FindAllStringSubmatchIndex(text, -1) {
		isLink := m[1] < len(text) && text[m[1]] == '('
		if m[2] < 0 || isLink {
			continue
		}
		for _, r := range numberOrRange.FindAllStringSubmatch(text[m[2]:m[3]], -1) {
			from, _ := strconv.Atoi(r[1])
			to, err := strconv.Atoi(r[2])
			if err != nil {
				to = from
			}
			for n := from; n <= to; n++ {
				out = append(out, n)
			}
		}
	}
	return out
}

// stripCitations removes [n] source numbers from an answer, but not Markdown
// links or code.
func stripCitations(text string) string {
	var b strings.Builder
	pos := 0
	for _, m := range citationOrCode.FindAllStringSubmatchIndex(text, -1) {
		isLink := m[1] < len(text) && text[m[1]] == '('
		if m[2] < 0 || isLink {
			continue
		}
		b.WriteString(text[pos:m[0]])
		pos = m[1]
	}
	b.WriteString(text[pos:])
	return b.String()
}
