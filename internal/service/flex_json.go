package service

import (
	"encoding/json"
	"strings"
)

// flexString decodes a JSON string, number or boolean as text; null and any
// other shape (object, array) decode as "". It encodes as a plain string.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	raw := strings.TrimSpace(string(b))
	switch {
	case raw == "null" || raw == "":
		*f = ""
	case raw[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(strings.TrimSpace(s))
	case raw[0] == '{' || raw[0] == '[':
		*f = ""
	default: // number or boolean: keep its literal text (2022, 3.5, true)
		*f = flexString(raw)
	}
	return nil
}

// flexStrings decodes a JSON array of scalars, or a single comma-separated
// string, as a list of non-empty strings. It encodes as a JSON string array.
type flexStrings []string

func (f *flexStrings) UnmarshalJSON(b []byte) error {
	raw := strings.TrimSpace(string(b))
	var out []string
	switch {
	case raw == "null" || raw == "":
	case raw[0] == '[':
		var items []flexString
		if err := json.Unmarshal(b, &items); err != nil {
			return err
		}
		for _, it := range items {
			if it != "" {
				out = append(out, string(it))
			}
		}
	default:
		var one flexString
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		for _, part := range strings.Split(string(one), ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	*f = out
	return nil
}
