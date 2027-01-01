package service

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestFlexStrings_AcceptNearMisses(t *testing.T) {
	for in, want := range map[string][]string{
		`["Go", " AWS ", "", 2023, null]`: {"Go", "AWS", "2023"},
		`"Go, AWS , ,Kafka"`:              {"Go", "AWS", "Kafka"},
		`null`:                            nil,
	} {
		var got flexStrings
		if err := json.Unmarshal([]byte(in), &got); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: got %v (%v), want %v", in, got, err, want)
		}
	}
}
