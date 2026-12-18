package deepresearch

import (
	"encoding/json"
	"errors"
	"strings"
)

// ExtractJSON decodes JSON from raw model output into v. It tolerates code
// fences and surrounding prose.
func ExtractJSON(raw string, v any) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return errors.New("empty input")
	}
	err := json.Unmarshal([]byte(s), v)
	if err == nil {
		return nil
	}
	if i := strings.Index(s, "```"); i >= 0 {
		body := s[i+3:]
		if nl := strings.IndexByte(body, '\n'); nl >= 0 {
			body = body[nl+1:]
		}
		if j := strings.Index(body, "```"); j >= 0 {
			body = body[:j]
		}
		if e := json.Unmarshal([]byte(strings.TrimSpace(body)), v); e == nil {
			return nil
		} else {
			err = e
		}
	}
	if sub := balancedSpan(s); sub != "" {
		if e := json.Unmarshal([]byte(sub), v); e == nil {
			return nil
		} else {
			err = e
		}
	}
	return err
}

// balancedSpan returns the substring from the first '{' or '[' to its matching
// closer, honouring string literals and escapes. Empty if none is balanced.
func balancedSpan(s string) string {
	start := strings.IndexAny(s, "{[")
	if start < 0 {
		return ""
	}
	depth := 0
	inStr, esc := false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return s[start : i+1]
			}
		}
	}
	return ""
}
