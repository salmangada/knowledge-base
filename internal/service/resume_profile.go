package service

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/salman/knowledge-base/internal/models"
)

// profileDescriptionMax caps each role's description in the profile block;
// the full text is in the resume chunks sent alongside it.
const profileDescriptionMax = 300

type profileRole struct {
	Company     string `json:"company"`
	Role        string `json:"role"`
	Duration    string `json:"duration"`
	Description string `json:"description"`
}

type profileEducation struct {
	Institution string `json:"institution"`
	Degree      string `json:"degree"`
	Year        string `json:"year"`
}

// formatResumeProfile renders one saved resume profile as the Markdown block
// the chat model reads under "Candidate Profile": contact line, summary,
// experience (in the resume's order, most recent first as resumes list it),
// education, skills and certifications. Fields that are missing or do not
// parse are left out.
//
// Each role whose dates parse also gets its period and length, and the
// profile gets a total, all computed against now.
func formatResumeProfile(p *models.ResumeProfile, now time.Time) string {
	var b strings.Builder
	b.WriteString("### " + firstNonEmpty(strings.TrimSpace(p.CandidateName), "Candidate"))
	if p.Email != "" {
		b.WriteString(" | " + p.Email)
	}
	b.WriteString("\n")
	if s := strings.TrimSpace(p.Summary); s != "" {
		b.WriteString("Summary: " + s + "\n")
	}

	var roles []profileRole
	if json.Unmarshal([]byte(p.Experience), &roles) == nil && len(roles) > 0 {
		b.WriteString("Experience:\n")
		var periods []period
		for _, r := range roles {
			head := joinNonEmpty(" at ", strings.TrimSpace(r.Role), strings.TrimSpace(r.Company))
			if head == "" {
				continue
			}
			if d := strings.TrimSpace(r.Duration); d != "" {
				head += " (" + d + ")"
			}
			if per, ok := parsePeriod(r.Duration, now); ok {
				periods = append(periods, per)
				head += " [" + per.String() + ", " + formatMonths(per.months()) + "]"
			}
			b.WriteString("- " + head)
			if d := strings.TrimSpace(r.Description); d != "" {
				b.WriteString(": " + truncate(d, profileDescriptionMax))
			}
			b.WriteString("\n")
		}
		if len(periods) > 0 {
			b.WriteString("Total experience: " + formatMonths(totalMonths(periods)) +
				" (as of " + monthOf(now).String() + "; overlapping roles counted once)\n")
		}
	}

	var edu []profileEducation
	if json.Unmarshal([]byte(p.Education), &edu) == nil && len(edu) > 0 {
		b.WriteString("Education:\n")
		for _, e := range edu {
			line := joinNonEmpty(", ", strings.TrimSpace(e.Degree), strings.TrimSpace(e.Institution))
			if line == "" {
				continue
			}
			if y := strings.TrimSpace(e.Year); y != "" {
				line += " (" + y + ")"
			}
			b.WriteString("- " + line + "\n")
		}
	}

	if list := jsonStringList(p.Skills); list != "" {
		b.WriteString("Skills: " + list + "\n")
	}
	if list := jsonStringList(p.Certifications); list != "" {
		b.WriteString("Certifications: " + list + "\n")
	}
	return b.String()
}

// jsonStringList renders a JSON array of strings as "a, b, c"; anything else
// yields "".
func jsonStringList(raw string) string {
	var items []string
	if json.Unmarshal([]byte(raw), &items) != nil {
		return ""
	}
	var kept []string
	for _, it := range items {
		if it = strings.TrimSpace(it); it != "" {
			kept = append(kept, it)
		}
	}
	return strings.Join(kept, ", ")
}

func joinNonEmpty(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

// profileRoles returns the profile's parsed roles for shared-employment
// checks.
func profileRoles(p *models.ResumeProfile, now time.Time) []candidateRole {
	var roles []profileRole
	if json.Unmarshal([]byte(p.Experience), &roles) != nil {
		return nil
	}
	return candidateRoles(roles, now)
}
