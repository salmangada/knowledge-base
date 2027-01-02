// Package graph turns a section's documents into people, companies, topics
// and the connections between them, each with the sentence it was read in.
// Postgres holds everything; the graph database is a copy.
package graph

import (
	"bytes"
	"cmp"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"

	graphtemplates "github.com/salman/knowledge-base/config/graph_templates"
	"go.yaml.in/yaml/v3"
)

// Kind is the broad sort of an entity. Kinds are fixed so that differently
// named types of two sections (University, Institution) can be one entity.
type Kind string

const (
	KindPerson       Kind = "person"
	KindOrganization Kind = "organization"
	KindPlace        Kind = "place"
	KindProduct      Kind = "product"
	KindTopic        Kind = "topic"
	KindWork         Kind = "work"
	KindEvent        Kind = "event"
	KindOther        Kind = "other"
)

var Kinds = []Kind{KindPerson, KindOrganization, KindPlace, KindProduct, KindTopic, KindWork, KindEvent, KindOther}

// What to do when two entities of a type have the same name.
const (
	SameNameMerge  = "merge"  // they are the same
	SameNameShared = "shared" // the same if they also share a connection, else ask
	SameNameAsk    = "ask"    // ask the user
	SameNameOwn    = "own"    // the same only if they share a connection: two people's "Portfolio site"
)

// keyTypes are attributes that identify an entity for certain.
var keyTypes = []string{"email", "phone", "domain", "doi"}

// EntityType is one type of thing a section looks for.
type EntityType struct {
	Label    string   `yaml:"label" json:"label"`
	Plural   string   `yaml:"plural" json:"plural,omitempty"`
	Kind     Kind     `yaml:"kind" json:"kind"`
	Keys     []string `yaml:"keys" json:"keys,omitempty"`
	SameName string   `yaml:"same_name" json:"same_name"`
	Attrs    []string `yaml:"attrs" json:"attrs,omitempty"`
	Hint     string   `yaml:"hint" json:"hint,omitempty"`
	// Titled things have a title of their own: a name inside a sentence is not one.
	Titled bool `yaml:"titled" json:"titled,omitempty"`
	// Aliases are other names for the same thing: usual name -> what people also write.
	Aliases map[string][]string `yaml:"aliases" json:"aliases,omitempty"`
}

// RelationType is one type of connection a section looks for.
type RelationType struct {
	Label   string   `yaml:"label" json:"label"`
	Inverse string   `yaml:"inverse" json:"inverse,omitempty"` // heading on the other side's page
	From    []string `yaml:"from" json:"from"`
	To      []string `yaml:"to" json:"to"`
	Attrs   []string `yaml:"attrs" json:"attrs,omitempty"`
	Dates   bool     `yaml:"dates" json:"dates,omitempty"`
	// Lists are details that name other things: detail -> the connection they
	// also are. A project's technologies are skills of its owner.
	Lists map[string]string `yaml:"lists" json:"lists,omitempty"`
}

// Schema is what a section looks for in its documents.
type Schema struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description" json:"description,omitempty"`
	// DocumentSubject is the entity type each file is about, "" for none.
	DocumentSubject string                  `yaml:"document_subject" json:"document_subject,omitempty"`
	EntityTypes     map[string]EntityType   `yaml:"entity_types" json:"entity_types"`
	RelationTypes   map[string]RelationType `yaml:"relation_types" json:"relation_types"`
}

// Template is a schema to start a section from.
type Template struct {
	ID      string   `json:"id"`
	Schema  Schema   `json:"schema"`
	Profile *Profile `json:"-"`
}

// TemplateCustom is the id of a section that starts without a template.
const TemplateCustom = "custom"

const (
	maxTypes       = 30
	maxAttrs       = 12
	maxLabelLength = 60
	maxHintLength  = 300
	maxAliases     = 300 // other names of one type
	maxAliasLength = 100
)

var (
	entityTypeRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	relationTypeRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,59}$`)
)

// Validate reports the first problem that would make the schema unusable.
func (s Schema) Validate() error {
	if len(s.EntityTypes) == 0 {
		return fmt.Errorf("add at least one type of thing to look for")
	}
	if len(s.EntityTypes) > maxTypes || len(s.RelationTypes) > maxTypes {
		return fmt.Errorf("a section can have at most %d types and %d connections", maxTypes, maxTypes)
	}
	for _, id := range s.entityTypeIDs() {
		if err := validateEntityType(id, s.EntityTypes[id]); err != nil {
			return err
		}
	}
	for _, id := range s.relationTypeIDs() {
		if err := s.validateRelationType(id, s.RelationTypes[id]); err != nil {
			return err
		}
	}
	if s.DocumentSubject != "" {
		if _, ok := s.EntityTypes[s.DocumentSubject]; !ok {
			return fmt.Errorf("the files are said to be about %q, which is not one of the types", s.DocumentSubject)
		}
	}
	return nil
}

func validateEntityType(id string, t EntityType) error {
	if !entityTypeRe.MatchString(id) {
		return fmt.Errorf("type %q: use small letters, digits and _", id)
	}
	if err := validateTexts(id, t.Label, t.Hint, t.Attrs); err != nil {
		return err
	}
	if !slices.Contains(Kinds, t.Kind) {
		return fmt.Errorf("type %q: unknown kind %q", id, t.Kind)
	}
	for _, k := range t.Keys {
		if !slices.Contains(keyTypes, k) {
			return fmt.Errorf("type %q: %q cannot identify something for certain (use %s)", id, k, strings.Join(keyTypes, ", "))
		}
	}
	if err := validateAliases(id, t.Aliases); err != nil {
		return err
	}
	switch t.SameName {
	case SameNameAsk, SameNameShared:
	case SameNameMerge, SameNameOwn:
		if t.Kind == KindPerson {
			return fmt.Errorf("type %q: people cannot be told apart by name alone", id)
		}
	default:
		return fmt.Errorf("type %q: same_name must be merge, shared, own or ask", id)
	}
	return nil
}

func validateAliases(id string, aliases map[string][]string) error {
	n := 0
	for usual, others := range aliases {
		n += len(others)
		for _, name := range append([]string{usual}, others...) {
			if strings.TrimSpace(name) == "" || len(name) > maxAliasLength {
				return fmt.Errorf("type %q: other names need 1 to %d characters", id, maxAliasLength)
			}
		}
	}
	if n > maxAliases {
		return fmt.Errorf("type %q has more than %d other names", id, maxAliases)
	}
	return nil
}

func (s Schema) validateRelationType(id string, r RelationType) error {
	if !relationTypeRe.MatchString(id) {
		return fmt.Errorf("connection %q: use capital letters, digits and _", id)
	}
	if err := validateTexts(id, r.Label, "", r.Attrs); err != nil {
		return err
	}
	if len(r.From) == 0 || len(r.To) == 0 {
		return fmt.Errorf("connection %q: say what it connects", id)
	}
	for _, t := range append(slices.Clone(r.From), r.To...) {
		if _, ok := s.EntityTypes[t]; !ok {
			return fmt.Errorf("connection %q uses the type %q, which does not exist", id, t)
		}
	}
	return nil
}

func validateTexts(id, label, hint string, attrs []string) error {
	if strings.TrimSpace(label) == "" || len(label) > maxLabelLength {
		return fmt.Errorf("%q needs a name of at most %d characters", id, maxLabelLength)
	}
	if len(hint) > maxHintLength {
		return fmt.Errorf("%q: the hint is longer than %d characters", id, maxHintLength)
	}
	if len(attrs) > maxAttrs {
		return fmt.Errorf("%q has more than %d details", id, maxAttrs)
	}
	for _, a := range attrs {
		if !entityTypeRe.MatchString(a) {
			return fmt.Errorf("%q: detail %q: use small letters, digits and _", id, a)
		}
	}
	return nil
}

func (s Schema) entityTypeIDs() []string   { return sortedKeys(s.EntityTypes) }
func (s Schema) relationTypeIDs() []string { return sortedKeys(s.RelationTypes) }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// templates are loaded once; a broken shipped file is a programming error.
var templates = mustLoadTemplates(graphtemplates.FS)

// templateOrder is how the templates are listed; others follow by name.
var templateOrder = []string{"resume", "research", "company"}

// Templates lists the templates a section can start from.
func Templates() []Template { return slices.Clone(templates) }

// TemplateByID returns the template with the given id.
func TemplateByID(id string) (Template, bool) {
	for _, t := range templates {
		if t.ID == id {
			return t, true
		}
	}
	return Template{}, false
}

func mustLoadTemplates(files fs.FS) []Template {
	out, err := loadTemplates(files)
	if err != nil {
		panic(err)
	}
	return out
}

func loadTemplates(files fs.FS) ([]Template, error) {
	paths, err := fs.Glob(files, "*.yaml")
	if err != nil {
		return nil, err
	}
	var out []Template
	for _, path := range paths {
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return nil, err
		}
		var file struct {
			Schema  `yaml:",inline"`
			Profile *Profile `yaml:"profile"`
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(&file); err != nil {
			return nil, fmt.Errorf("graph template %s: %w", path, err)
		}
		if err := cmp.Or(file.Schema.Validate(), file.Profile.validate(file.Schema)); err != nil {
			return nil, fmt.Errorf("graph template %s: %w", path, err)
		}
		out = append(out, Template{ID: strings.TrimSuffix(path, ".yaml"), Schema: file.Schema, Profile: file.Profile})
	}
	rank := func(id string) int {
		if i := slices.Index(templateOrder, id); i >= 0 {
			return i
		}
		return len(templateOrder)
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i].ID) < rank(out[j].ID) })
	return out, nil
}
