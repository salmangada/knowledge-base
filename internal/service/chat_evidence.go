package service

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What an answer may be based on. The app decides this in code, so no model
// can answer another question than the user's or look up something unrelated.

// keepsMessage reports whether rewrite still asks what the user wrote: it has
// one of the message's own words, or the message only points back to the
// conversation ("why?", "the second one").
func keepsMessage(message, rewrite string) bool {
	own := ownWords(message)
	if len(own) == 0 {
		return hasWords(message)
	}
	kept := splitWords(rewrite)
	return slices.ContainsFunc(own, func(w string) bool {
		return slices.ContainsFunc(kept, func(k string) bool { return similarWords(w, k) })
	})
}

// subject is what a question is about: the names in it, or its own words when
// it has none.
type subject struct {
	names, words []string
	question     string
}

// subjectOf reads the subject from the message and from the self-contained
// question made of it, which names what "it" is.
func subjectOf(message, question string) subject {
	s := subject{question: message + "\n" + question}
	exact, capitalised := namesIn(message)
	e, c := namesIn(question)
	if s.names = append(exact, e...); len(s.names) == 0 {
		s.names = append(capitalised, c...)
	}
	if s.words = ownWords(message); len(s.words) == 0 {
		s.words = ownWords(question)
	}
	return s
}

// in reports whether text is about the subject. A name must be there exactly:
// "billing-api-v2" is not "billing-api". Without names or words, all text is.
func (s subject) in(text string) bool {
	if len(s.names) > 0 {
		return slices.ContainsFunc(s.names, func(name string) bool { return containsName(text, name) })
	}
	return len(s.words) == 0 || sharesWord(s.words, text)
}

// leadsTo reports whether query follows a lead: it asks about something new
// that a source about the subject names.
func (s subject) leadsTo(query string, sources []string) bool {
	var about []string
	for _, text := range sources {
		if s.in(text) {
			about = append(about, text)
		}
	}
	exact, capitalised := namesIn(query)
	names := slices.DeleteFunc(append(exact, capitalised...), func(n string) bool { return containsName(s.question, n) })
	if len(names) > 0 {
		return slices.ContainsFunc(about, func(text string) bool { return subject{names: names}.in(text) })
	}
	words := slices.DeleteFunc(ownWords(query), func(w string) bool { return sharesWord([]string{w}, s.question) })
	return len(words) > 0 && slices.ContainsFunc(about, func(text string) bool { return sharesWord(words, text) })
}

// follow adds what a look-up was about, so that its sources can lead on.
func (s *subject) follow(query string) {
	exact, capitalised := namesIn(query)
	if len(s.names) > 0 {
		s.names = append(append(s.names, exact...), capitalised...)
	} else {
		s.words = append(s.words, ownWords(query)...)
	}
}

// subject is what this question and the look-ups made for it are about.
func (p *chatPipelineContext) subject() subject {
	s := subjectOf(p.request.Query, p.rewrittenQuery)
	for _, call := range p.toolCalls {
		s.follow(call.Input)
	}
	return s
}

// ---------- words and names ----------

// pointerWords refer to the conversation or carry no topic. With stopwords
// they are the words a rewrite may replace.
var pointerWords = wordSet(`i me my mine you your yours we us our he him his she her hers they them their there here
	yes yeah yep no nope ok okay sure please thanks more most less again also too just only now go continue next
	first second third last latter former previous earlier same other others another one ones both all any each every some
	thing things stuff tell show give say said mean explain elaborate expand describe clarify detail details example examples
	let lets got get long many much often far take takes took happen happens happened current currently`)

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

// ownWords are the words of text that say what it is about.
func ownWords(text string) []string {
	return slices.DeleteFunc(splitWords(text), func(w string) bool {
		return stopwords[w] || pointerWords[w] || len(w) == 1
	})
}

// splitWords are the lowercased words of text. Scripts written without spaces
// (Chinese, Japanese, Thai) are left out: they can't be split here.
func splitWords(text string) []string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !isWordRune(r) })
	return slices.DeleteFunc(words, func(w string) bool {
		return strings.ContainsFunc(w, func(r rune) bool {
			return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer)
		})
	})
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }

func hasWords(text string) bool { return strings.ContainsFunc(text, isWordRune) }

// onlySigns reports whether text is just punctuation, such as "??". An emoji
// can be a reply, so it is not.
func onlySigns(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPunct(r) && !unicode.IsSpace(r) })
}

func sharesWord(words []string, text string) bool {
	in := wordStems(text)
	return slices.ContainsFunc(words, func(w string) bool { return in[wordStem(w)] })
}

func hasEveryWord(words []string, text string) bool {
	in := wordStems(text)
	return !slices.ContainsFunc(words, func(w string) bool { return !in[wordStem(w)] })
}

func wordStems(text string) map[string]bool {
	stems := map[string]bool{}
	for _, w := range splitWords(text) {
		stems[wordStem(w)] = true
	}
	return stems
}

// wordStem drops the usual English endings, so "using" is "use".
func wordStem(w string) string {
	for _, end := range []string{"ing", "ed", "es", "s", "e"} {
		if stem, ok := strings.CutSuffix(w, end); ok && len(stem) > 1 {
			return stem
		}
	}
	return w
}

// similarWords allows other endings and, in longer words, small typos.
func similarWords(a, b string) bool {
	if wordStem(a) == wordStem(b) {
		return true
	}
	return min(len(a), len(b)) >= 5 && a[0] == b[0] && editDistance(a, b) <= 2
}

func editDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i := range x {
		diagonal := row[0]
		row[0] = i + 1
		for j := range y {
			cost := diagonal
			if x[i] != y[j] {
				cost++
			}
			diagonal = row[j+1]
			row[j+1] = min(cost, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(y)]
}

// namesIn returns the lowercased names in text: exact ones, with a digit or
// parts joined by "-", "_" or ".", and words with a capital after the first
// word.
func namesIn(text string) (exact, capitalised []string) {
	for i, w := range strings.FieldsFunc(text, func(r rune) bool { return !isWordRune(r) && !isJoiner(r) }) {
		w = strings.TrimFunc(w, isJoiner)
		switch {
		case len(w) < 2 || !strings.ContainsFunc(w, unicode.IsLetter):
		case strings.ContainsFunc(w, unicode.IsDigit) || strings.ContainsFunc(w, isJoiner):
			exact = append(exact, strings.ToLower(w))
		case i > 0 && strings.ContainsFunc(w, unicode.IsUpper):
			capitalised = append(capitalised, strings.ToLower(w))
		}
	}
	return exact, capitalised
}

func isJoiner(r rune) bool { return r == '-' || r == '_' || r == '.' }

// containsName reports whether text has the lowercased name as a whole, not
// as part of a longer one.
func containsName(text, name string) bool {
	text = strings.ToLower(text)
	for {
		before, after, found := strings.Cut(text, name)
		if !found {
			return false
		}
		if !joins(lastRunes(before)) && !joins(firstRunes(after)) {
			return true
		}
		text = text[len(before)+1:]
	}
}

// joins reports whether the two runes next to a name, nearest first, make it
// part of a longer one: "x", "-x" or ".5". A dot before a letter may just be
// the end of a sentence.
func joins(near [2]rune) bool {
	if near[0] == '.' {
		return unicode.IsDigit(near[1])
	}
	return isWordRune(near[0]) || isJoiner(near[0]) && isWordRune(near[1])
}

func firstRunes(text string) (near [2]rune) {
	for i := range near {
		r, size := utf8.DecodeRuneInString(text)
		near[i], text = r, text[size:]
	}
	return near
}

func lastRunes(text string) (near [2]rune) {
	for i := range near {
		r, size := utf8.DecodeLastRuneInString(text)
		near[i], text = r, text[:len(text)-size]
	}
	return near
}
