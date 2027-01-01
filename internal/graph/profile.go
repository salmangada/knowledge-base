package graph

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Profile is how a template shows the page of what its files are about: a
// resume's candidate. Each file about it is a version.
type Profile struct {
	Headline string        `yaml:"headline" json:"headline,omitempty"` // the detail under the name
	Parts    []ProfilePart `yaml:"parts" json:"parts"`
}

// ProfilePart shows the connections of one type.
type ProfilePart struct {
	Connection string `yaml:"connection" json:"connection"`
	Title      string `yaml:"title" json:"title"`
	Show       string `yaml:"show" json:"show"`
	Main       string `yaml:"main" json:"main,omitempty"`   // the detail shown first, as a job's title
	Total      bool   `yaml:"total" json:"total,omitempty"` // adds up the time
	// Off: the section does not look for these yet.
	Off bool `yaml:"-" json:"off,omitempty"`
}

// How a part is shown.
const (
	ShowTimeline = "timeline" // latest first
	ShowCards    = "cards"
	ShowChips    = "chips"
)

// Version is one file about the page's entity. The newest has the highest number.
type Version struct {
	No         int               `json:"no"`
	DocumentID string            `json:"document_id"`
	Title      string            `json:"title"`
	FileName   string            `json:"file_name"`
	SectionID  string            `json:"section_id"`
	AddedAt    time.Time         `json:"added_at"`
	Details    map[string]string `json:"details"`
}

func (p *Profile) validate(s Schema) error {
	if p == nil {
		return nil
	}
	subject, ok := s.EntityTypes[s.DocumentSubject]
	if !ok {
		return fmt.Errorf("a profile needs a document_subject")
	}
	if p.Headline != "" && !slices.Contains(subject.Attrs, p.Headline) {
		return fmt.Errorf("profile: %q is not a detail of %s", p.Headline, s.DocumentSubject)
	}
	for _, part := range p.Parts {
		r, ok := s.RelationTypes[part.Connection]
		switch {
		case !ok || !slices.Contains(r.From, s.DocumentSubject):
			return fmt.Errorf("profile: %q is not a connection of %s", part.Connection, s.DocumentSubject)
		case strings.TrimSpace(part.Title) == "":
			return fmt.Errorf("profile: %q needs a title", part.Connection)
		case !slices.Contains([]string{ShowTimeline, ShowCards, ShowChips}, part.Show):
			return fmt.Errorf("profile: %q cannot be shown as %q", part.Connection, part.Show)
		case part.Main != "" && !slices.Contains(r.Attrs, part.Main):
			return fmt.Errorf("profile: %q is not a detail of %q", part.Main, part.Connection)
		}
	}
	return nil
}

// forSection returns the profile with the parts marked that the section does
// not look for.
func (p Profile) forSection(s Schema) *Profile {
	p.Parts = slices.Clone(p.Parts)
	for i, part := range p.Parts {
		_, ok := s.RelationTypes[part.Connection]
		p.Parts[i].Off = !ok
	}
	return &p
}

// profileOf returns how to show the entity and its versions, newest first;
// nil when no file with a profile is about it.
func profileOf(seen []mentionRow, facts []factRow, types map[string]Section) (*Profile, []Version) {
	var profile *Profile
	var out []Version
	for _, m := range seen {
		sec := types[m.SectionID]
		tpl, ok := TemplateByID(sec.Template)
		if !m.IsSubject || !ok || tpl.Profile == nil {
			continue
		}
		if profile == nil {
			profile = tpl.Profile.forSection(sec.Schema)
		}
		v := Version{DocumentID: m.DocumentID, Title: m.Title, FileName: m.FileName, SectionID: m.SectionID, AddedAt: m.AddedAt, Details: map[string]string{}}
		_ = json.Unmarshal(m.Attrs, &v.Details)
		out = append(out, v)
	}
	latest := latestDates(facts)
	slices.SortStableFunc(out, func(a, b Version) int {
		return cmp.Or(latest[b.DocumentID].Compare(latest[a.DocumentID]), b.AddedAt.Compare(a.AddedAt))
	})
	for i := range out {
		out[i].No = len(out) - i
	}
	return profile, out
}

// latestDates is the latest date each file gives: an old resume that is added
// late is still the older one.
func latestDates(facts []factRow) map[string]time.Time {
	out := map[string]time.Time{}
	for _, f := range facts {
		for _, d := range []*time.Time{f.From, f.To} {
			if d != nil && d.After(out[f.DocumentID]) {
				out[f.DocumentID] = *d
			}
		}
	}
	return out
}
