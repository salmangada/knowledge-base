package deepresearch

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Citation group: [3], [S3], [3, 4], [3-5]. Go's regexp has no lookahead, so
// the character after the closing bracket is checked by hand (see Renumber).
var (
	citeGroupRe = regexp.MustCompile(`\[S?(\d{1,3}(?:\s*[,–-]\s*S?\d{1,3})*)\]`)
	citeRangeRe = regexp.MustCompile(`^S?(\d{1,3})\s*[–-]\s*S?(\d{1,3})$`)
)

// maxRangeSpan: ranges expand only when b-a is below this (matches the frontend).
const maxRangeSpan = 10

// Renumber rewrites every citation group so IDs become 1..n in order of first
// appearance, drops IDs for which valid returns false, removes groups left empty,
// and normalises `[S12]` labels to `[12]`. Code spans and fenced blocks are left
// untouched. order[i] is the original ID now numbered i+1.
func Renumber(md string, valid func(id int) bool) (out string, order []int) {
	return rewriteCitations(md, valid, true)
}

// FilterCitations drops citation IDs for which valid returns false, keeping
// the remaining IDs unchanged.
func FilterCitations(md string, valid func(id int) bool) string {
	out, _ := rewriteCitations(md, valid, false)
	return out
}

func rewriteCitations(md string, valid func(id int) bool, remap bool) (out string, order []int) {
	newID := map[int]int{}
	buf := make([]byte, 0, len(md))
	last := 0 // start of the plain text not yet flushed
	for _, seg := range plainSegments(md) {
		buf = append(buf, md[last:seg[0]]...) // code, verbatim
		last = seg[0]
		text := md[seg[0]:seg[1]]
		pos := 0
		for _, m := range citeGroupRe.FindAllStringSubmatchIndex(text, -1) {
			end := seg[0] + m[1]
			if end < len(md) && md[end] == '(' {
				continue // link
			}
			if end < len(md) && md[end] == ':' && atLineStart(md, seg[0]+m[0]) {
				continue // footnote or link reference definition
			}
			var kept []int
			seen := map[int]bool{}
			for _, id := range parseGroup(text[m[2]:m[3]]) {
				if !valid(id) || seen[id] {
					continue
				}
				seen[id] = true
				n, ok := newID[id]
				if !remap {
					n, ok = id, true
					if newID[id] == 0 {
						order = append(order, id)
						newID[id] = id
					}
				}
				if !ok {
					order = append(order, id)
					n = len(order)
					newID[id] = n
				}
				kept = append(kept, n)
			}
			buf = append(buf, text[pos:m[0]]...)
			if len(kept) > 0 {
				parts := make([]string, len(kept))
				for i, n := range kept {
					parts[i] = strconv.Itoa(n)
				}
				buf = append(buf, "["+strings.Join(parts, ", ")+"]"...)
			} else if end >= len(md) || strings.IndexByte(".,;:!?)\r\n", md[end]) >= 0 {
				// The group is gone: don't leave "ranking ." behind.
				buf = trimTrailingBlanks(buf)
			}
			pos = m[1]
		}
		buf = append(buf, text[pos:]...)
		last = seg[1]
	}
	buf = append(buf, md[last:]...)
	return string(buf), order
}

// atLineStart reports whether only spaces or tabs precede i on its line.
func atLineStart(md string, i int) bool {
	for i > 0 {
		i--
		switch md[i] {
		case '\n':
			return true
		case ' ', '\t':
		default:
			return false
		}
	}
	return true
}

func trimTrailingBlanks(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	return b
}

// parseGroup expands the inside of a citation group into original IDs.
func parseGroup(s string) []int {
	var ids []int
	for _, part := range splitGroup(s) {
		part = strings.TrimSpace(part)
		if m := citeRangeRe.FindStringSubmatch(part); m != nil {
			a, _ := strconv.Atoi(m[1])
			b, _ := strconv.Atoi(m[2])
			if b >= a && b-a < maxRangeSpan {
				for i := a; i <= b; i++ {
					ids = append(ids, i)
				}
			} else {
				ids = append(ids, a, b)
			}
			continue
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(part, "S")); err == nil {
			ids = append(ids, n)
		}
	}
	return ids
}

func splitGroup(s string) []string { return strings.Split(s, ",") }

// plainSegments returns [start,end) byte ranges of md outside fenced code
// blocks and inline code spans.
func plainSegments(md string) [][2]int {
	var segs [][2]int
	proseStart := 0
	inFence := false
	var fenceCh byte
	fenceLen := 0
	for ls := 0; ls < len(md); {
		le := len(md)
		if i := strings.IndexByte(md[ls:], '\n'); i >= 0 {
			le = ls + i + 1
		}
		ch, n := fenceMarker(md[ls:le])
		if !inFence && ch == '`' && strings.Contains(strings.TrimLeft(md[ls:le], " `"), "`") {
			n = 0 // CommonMark: a backtick fence's info string has no backticks
		}
		if !inFence && n >= 3 {
			segs = append(segs, inlineSegments(md, proseStart, ls)...)
			inFence, fenceCh, fenceLen = true, ch, n
		} else if inFence && ch == fenceCh && n >= fenceLen && strings.Trim(strings.TrimSpace(md[ls:le]), string(ch)) == "" {
			inFence = false
			proseStart = le
		}
		ls = le
	}
	if !inFence { // an unclosed fence swallows the rest of the document
		segs = append(segs, inlineSegments(md, proseStart, len(md))...)
	}
	return segs
}

// fenceMarker reports the fence character and run length if line starts
// (after up to 3 spaces) with a run of ` or ~.
func fenceMarker(line string) (byte, int) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0
	}
	ch := line[i]
	n := 0
	for i+n < len(line) && line[i+n] == ch {
		n++
	}
	return ch, n
}

// inlineSegments splits md[from:to] around inline code spans (a backtick run
// closed by a run of the same length).
func inlineSegments(md string, from, to int) [][2]int {
	var segs [][2]int
	start := from
	for i := from; i < to; {
		if md[i] != '`' {
			i++
			continue
		}
		j := i
		for j < to && md[j] == '`' {
			j++
		}
		runLen := j - i
		k := j
		closed := -1
		for k < to {
			if md[k] == '\n' && blankLineAt(md, k+1, to) {
				break // spans pair within one paragraph only
			}
			if md[k] != '`' {
				k++
				continue
			}
			e := k
			for e < to && md[e] == '`' {
				e++
			}
			if e-k == runLen {
				closed = e
				break
			}
			k = e
		}
		if closed < 0 {
			i = j
			continue
		}
		if i > start {
			segs = append(segs, [2]int{start, i})
		}
		start, i = closed, closed
	}
	if to > start {
		segs = append(segs, [2]int{start, to})
	}
	return segs
}

// blankLineAt reports whether the line starting at i (before to) is blank.
func blankLineAt(md string, i, to int) bool {
	for ; i < to; i++ {
		if md[i] == '\n' {
			return true
		}
		if md[i] != ' ' && md[i] != '\t' && md[i] != '\r' {
			return false
		}
	}
	return false
}

// ReferenceList renders the numbered reference section; sources must already be
// in final citation order. Built in code, never by the model. Titles are
// escaped so they can't form citations or links; only http(s) URLs are linked.
func ReferenceList(sources []*Source) string {
	var sb strings.Builder
	sb.WriteString("## References\n\n")
	for i, s := range sources {
		title := escapeMarkdown(s.Title)
		if s.Kind == SourceWeb {
			u, err := url.Parse(strings.TrimSpace(s.URL))
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				fmt.Fprintf(&sb, "%d. %s\n", i+1, title)
				continue
			}
			dom := strings.TrimPrefix(u.Hostname(), "www.")
			fmt.Fprintf(&sb, "%d. [%s](%s) — %s\n", i+1, title, linkDest(strings.TrimSpace(s.URL)), escapeMarkdown(dom))
		} else {
			fmt.Fprintf(&sb, "%d. %s — %s\n", i+1, title, escapeMarkdown(s.KBName))
		}
	}
	return sb.String()
}

var (
	mdEscaper   = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`, "`", "\\`", "<", `\<`, ">", `\>`)
	destEscaper = strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E")
)

// escapeMarkdown makes s inline-safe: one line, markdown punctuation escaped.
func escapeMarkdown(s string) string {
	return mdEscaper.Replace(strings.Join(strings.Fields(s), " "))
}

// linkDest percent-encodes the characters that would end a markdown link
// destination early.
func linkDest(u string) string { return destEscaper.Replace(u) }

// CountWords counts whitespace-separated words.
func CountWords(md string) int { return len(strings.Fields(md)) }
