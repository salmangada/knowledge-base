package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/salman/knowledge-base/internal/vectorstore"
)

// matchDocument is the MatchType of a source that is a whole document.
const matchDocument = "document"

// sourceHeader introduces a source to the answer model:
// "--- Source [1] · Kafka.pdf · Retention · p. 12 ---".
func sourceHeader(n int, title string, r *vectorstore.SearchResult) string {
	header := fmt.Sprintf("--- Source [%d]", n)
	if title != "" {
		header += " · " + title
	}
	section, page := sourcePlace(r)
	if section != "" {
		header += " · " + section
	}
	if page > 0 {
		header += fmt.Sprintf(" · p. %d", page)
	}
	return header + " ---\n"
}

// sourcePlace is the section and page a source comes from ("" and 0 when
// unknown, or when the source is a whole document).
func sourcePlace(r *vectorstore.SearchResult) (section string, page int) {
	if r.MatchType == matchDocument {
		return "", 0
	}
	var m struct {
		Page int `json:"page"`
	}
	if json.Unmarshal([]byte(r.Metadata), &m) != nil {
		return "", 0
	}
	return plainHeading(sectionPathFromMetadata(r.Metadata)), m.Page
}

var (
	headingLink   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	headingStars  = regexp.MustCompile(`\*{1,3}([^\s*](?:[^*]*[^\s*])?)\*{1,3}`)
	headingLines  = regexp.MustCompile(`(^|[^\p{L}\p{N}_])_{1,3}([^\s_](?:.*?[^\s_])?)_{1,3}($|[^\p{L}\p{N}_])`)
	headingQuotes = regexp.MustCompile("`([^`]+)`")
)

// plainHeading is a heading without Markdown emphasis, code marks and links.
func plainHeading(heading string) string {
	heading = headingLink.ReplaceAllString(heading, "$1")
	heading = headingStars.ReplaceAllString(heading, "$1")
	heading = headingLines.ReplaceAllString(heading, "$1$2$3")
	return strings.TrimSpace(headingQuotes.ReplaceAllString(heading, "$1"))
}
