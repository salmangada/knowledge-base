package graph

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// token is one word of a text with its place in it. Words are compared
// without case, accents and punctuation, so a quote is found whatever the
// PDF did to its spacing.
type token struct {
	word       string
	start, end int // byte offsets
}

// pageMarkerRe matches the page markers the PDF parser writes into chunks.
var pageMarkerRe = regexp.MustCompile(`<!-- PAGE \d+ -->`)

// tokenize splits text into words. + and # belong to a word, so that C, C++
// and C# are different words.
func tokenize(text string) []token {
	text = pageMarkerRe.ReplaceAllStringFunc(text, func(m string) string { return strings.Repeat(" ", len(m)) })
	var out []token
	start := -1
	flush := func(end int) {
		if start >= 0 {
			if w := cleanWord(text[start:end]); w != "" {
				out = append(out, token{w, start, end})
			}
			start = -1
		}
	}
	for i, r := range text {
		inWord := unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '+' || r == '#' ||
			r == '\'' || r == '’' || (r == '.' && start >= 0 && letterFollows(text[i+1:]))
		switch {
		case inWord && start < 0:
			start = i
		case !inWord:
			flush(i)
		}
	}
	flush(len(text))
	return out
}

func letterFollows(rest string) bool {
	r, _ := utf8.DecodeRuneInString(rest)
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// cleanWord returns the comparable form of a word, "" when it has no letter
// or digit.
func cleanWord(w string) string {
	for _, possessive := range []string{"'s", "’s"} {
		w = strings.TrimSuffix(w, possessive) // "Acme's platform" names Acme
	}
	hasText := false
	w = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r):
			hasText = true
			return r
		case r == '+', r == '#':
			return r
		}
		return -1
	}, foldText(w))
	if !hasText {
		return ""
	}
	return strings.TrimLeft(w, "#+") // "#1", "+91"
}

func tokenWords(tokens []token) []string {
	out := make([]string, len(tokens))
	for i, t := range tokens {
		out[i] = t.word
	}
	return out
}

func wordsOf(text string) []string { return tokenWords(tokenize(text)) }

// findWords returns where needle starts in hay as whole words, -1 if nowhere.
func findWords(hay, needle []string) int {
	if len(needle) == 0 {
		return -1
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		if slices.Equal(hay[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

// minJoinedLength is the shortest text compared without its spaces; shorter
// ones would be found inside other words.
const minJoinedLength = 8

// containsText reports whether the words of needle appear in hay. Longer ones
// may be split differently ("soft-\nware").
func containsText(hay, needle []string) bool {
	if findWords(hay, needle) >= 0 {
		return true
	}
	joined := strings.Join(needle, "")
	return len(joined) >= minJoinedLength && strings.Contains(strings.Join(hay, ""), joined)
}

// plainText makes an excerpt of a chunk readable: one line, no markdown marks.
func plainText(s string) string {
	s = pageMarkerRe.ReplaceAllString(s, " ")
	s = strings.NewReplacer("**", "", "__", "", "`", "", "|", " ").Replace(s)
	return strings.Trim(strings.Join(strings.Fields(s), " "), " #>-–•*")
}
