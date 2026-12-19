package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestParseResumeProfile_AcceptsNumbersNullsAndStringLists(t *testing.T) {
	// The reported failure: "year" as a number. Also: phone as a number,
	// null fields, skills as one comma-separated string, numeric list items.
	resp := "```json\n" + `{
	  "candidate_name": " Jane Doe ",
	  "email": null,
	  "phone": 9876543210,
	  "summary": "Backend engineer.",
	  "skills": "Go, AWS , ,Kafka",
	  "experience": [{"company": "Northwind Cloud", "role": "Software Engineer", "duration": "September 2022 - Present", "description": null}],
	  "education": [{"institution": "State University", "degree": "MCA", "year": 2022}],
	  "certifications": ["AWS SAA", 2023, null]
	}` + "\n```"

	p := parseResumeProfile(resp, "doc", "kb")
	if p == nil {
		t.Fatal("profile must parse despite numeric and null fields")
	}
	if p.CandidateName != "Jane Doe" || p.Email != "" || p.Phone != "9876543210" {
		t.Fatalf("scalar fields: %+v", p)
	}
	if p.Skills != `["Go","AWS","Kafka"]` {
		t.Fatalf("skills: %s", p.Skills)
	}
	if p.Certifications != `["AWS SAA","2023"]` {
		t.Fatalf("certifications: %s", p.Certifications)
	}
	var edu []struct{ Year string }
	if err := json.Unmarshal([]byte(p.Education), &edu); err != nil || len(edu) != 1 || edu[0].Year != "2022" {
		t.Fatalf("education must store the year as text: %s (%v)", p.Education, err)
	}
	if !strings.Contains(formatResumeProfile(p, time.Now()), "- MCA, State University (2022)") {
		t.Fatalf("profile block must show the education:\n%s", formatResumeProfile(p, time.Now()))
	}
}

func TestParseResumeProfile_StillRejectsMissingName(t *testing.T) {
	if p := parseResumeProfile(`{"candidate_name": null, "skills": ["Go"]}`, "doc", "kb"); p != nil {
		t.Fatalf("a profile without a name must be rejected: %+v", p)
	}
}
