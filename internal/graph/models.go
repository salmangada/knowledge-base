package graph

import (
	"errors"
	"time"
)

var (
	// ErrNotFound means the thing is missing, or in no section the user may see.
	ErrNotFound = errors.New("not found")
	// ErrSectionInUse refuses a change that only an empty section allows.
	ErrSectionInUse = errors.New("This can only be changed while the section has no files.")
	// ErrDecided means a question was already answered or its sides are gone.
	ErrDecided = errors.New("This was already decided. Reload the page.")
	// ErrCannotMerge: a person and a company, or things of sections kept apart.
	ErrCannotMerge = errors.New("Only things of the same kind, in connected sections, can be merged.")
)

// Section is a part of Graph with its own types. Counts cover what its
// owner can see.
type Section struct {
	ID            string    `json:"id"`
	UserID        string    `json:"-"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Template      string    `json:"template"`
	Schema        Schema    `json:"schema"`
	SchemaVersion int       `json:"schema_version"`
	LinkAcross    bool      `json:"link_across"`
	CreatedAt     time.Time `json:"created_at"`

	Files    int            `json:"files"`
	Counts   map[string]int `json:"counts"`   // entity type -> how many
	Reviews  int            `json:"reviews"`  // open "same or different?" questions
	Outdated int            `json:"outdated"` // files read with older types
	// OutdatedCalls is about how many model calls reading those again takes.
	OutdatedCalls int `json:"outdated_calls"`
}

// Scope is where the section's entities live: shared by the owner's sections,
// or its own.
func (s Section) Scope() string {
	if s.LinkAcross {
		return "user:" + s.UserID
	}
	return "section:" + s.ID
}

// EntitySummary is one row of a list of entities.
type EntitySummary struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     Kind     `json:"kind"`
	Type     string   `json:"type"`
	Label    string   `json:"label"`
	Files    int      `json:"files"`
	Sections []string `json:"sections"`          // ids
	Related  []string `json:"related,omitempty"` // a few names it is connected to, in lists
}

// EntityPage is everything shown about one entity.
type EntityPage struct {
	EntitySummary
	Aliases  []string            `json:"aliases"` // other spellings in the files
	Details  map[string][]string `json:"details"` // e.g. email -> values
	Places   []SectionUse        `json:"appears_in"`
	Groups   []FactGroup         `json:"connections"`
	Mentions []MentionedIn       `json:"documents"`
	Profile  *Profile            `json:"profile,omitempty"`  // for what the files are about
	Versions []Version           `json:"versions,omitempty"` // those files, newest first
}

// SectionUse says how many files of a section mention an entity.
type SectionUse struct {
	SectionID string `json:"section_id"`
	Name      string `json:"name"`
	Label     string `json:"label"`
	Files     int    `json:"files"`
}

// MentionedIn is a file that mentions an entity.
type MentionedIn struct {
	DocumentID string `json:"document_id"`
	Title      string `json:"title"`
	FileName   string `json:"file_name"`
	SectionID  string `json:"section_id"`
	Name       string `json:"name"`       // as written there
	MatchedBy  string `json:"matched_by"` // how the file was matched to this entity
}

// FactGroup lists the connections of one type in one direction.
type FactGroup struct {
	Type    string           `json:"type"`
	Label   string           `json:"label"`
	Inverse bool             `json:"inverse"` // the page's entity is the object
	Total   int              `json:"total"`   // all of them; Items may hold fewer
	Items   []ConnectionItem `json:"items"`
}

// ConnectionItem is one connected entity with every file that says so.
type ConnectionItem struct {
	Entity     EntitySummary `json:"entity"`
	Confidence string        `json:"confidence"` // high, medium or low
	Confirmed  bool          `json:"confirmed"`
	Hidden     bool          `json:"hidden"` // the user said it is wrong
	Sources    []Evidence    `json:"sources"`
}

// Evidence is one file's statement of a connection.
type Evidence struct {
	FactID     string            `json:"fact_id"`
	Subject    string            `json:"subject,omitempty"` // whose connection it is, in search results
	DocumentID string            `json:"document_id"`
	Title      string            `json:"title"`
	FileName   string            `json:"file_name"`
	Page       int               `json:"page,omitempty"`
	ChunkID    string            `json:"chunk_id"`
	ChunkIndex int               `json:"chunk_index"`
	Quote      string            `json:"quote"`
	Dates      string            `json:"dates,omitempty"`
	From       string            `json:"from,omitempty"` // 2020-01-01
	To         string            `json:"to,omitempty"`
	Ongoing    bool              `json:"ongoing,omitempty"`
	Details    map[string]string `json:"details,omitempty"`
}

// Review is a "same or different?" question, or a decision that can be undone.
type Review struct {
	ID        string     `json:"id"`
	Status    string     `json:"status"` // open, merged or apart
	DecidedBy string     `json:"decided_by,omitempty"`
	Reasons   []string   `json:"reasons"`
	A         ReviewSide `json:"a"`
	B         ReviewSide `json:"b"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// ReviewSide is one of the two entities with what helps to tell them apart.
type ReviewSide struct {
	EntityID string              `json:"entity_id"`
	Name     string              `json:"name"`
	Label    string              `json:"label"`
	Details  map[string][]string `json:"details"`
	Facts    []string            `json:"facts"` // "worked at Acme, Jan 2020 - Jun 2023"
	Files    []string            `json:"files"`
}

// FileState is the graph part of a section's file.
type FileState struct {
	DocumentID string         `json:"document_id"`
	Subject    *EntitySummary `json:"subject,omitempty"` // who or what the file is about
	Entities   int            `json:"entities"`
	Facts      int            `json:"facts"`
	InGraph    bool           `json:"in_graph"`
	Outdated   bool           `json:"outdated"`
}

// confidenceLabel words the confidence of a connection.
func confidenceLabel(c float64) string {
	switch {
	case c >= 0.85:
		return "high"
	case c >= 0.6:
		return "medium"
	}
	return "low"
}
