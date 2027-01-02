package graph

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/salman/knowledge-base/internal/service/llm"
)

const (
	maxResults      = 50
	maxPassages     = 40  // parts of files used for the order
	maxTextMentions = 300 // parts of files read for a name that is not known
	searchTimeout   = 20 * time.Second
	rrfK            = 60 // rank fusion constant, as in document search
)

var (
	// ErrSearchOffline: following connections needs the graph database.
	ErrSearchOffline = errors.New("Search needs the graph database (Neo4j), which is not running.")
	// ErrEmptyQuestion: there is nothing to search for.
	ErrEmptyQuestion = errors.New("Write what you are looking for.")
)

// Passages finds the parts of files that are close to a question, by meaning
// and by words, the best first.
type Passages interface {
	FindPassages(ctx context.Context, question string, sections []string, limit int) ([]PassageHit, error)
}

// PassageHit is one part of a file.
type PassageHit struct {
	DocumentID string
	ChunkID    string
}

// Searcher answers questions about the connections of a user's sections.
type Searcher struct {
	store    *Store
	graph    *Syncer  // nil without a graph database
	passages Passages // nil: no order by text
}

func NewSearcher(store *Store, graph *Syncer, passages Passages) *Searcher {
	return &Searcher{store: store, graph: graph, passages: passages}
}

// Question is what to search for. With a Form the text is only used for the
// order of the results, and no model is asked.
type Question struct {
	Text     string
	Form     *Form
	Sections []string // those to search, which the user may see
	Allowed  []string // all the user may see, for what sections share
	Client   llm.Client
	Model    string
}

// Answer is the understood question and what was found.
type Answer struct {
	Form    Form           `json:"form"`
	ByModel bool           `json:"by_model"` // false: known names were looked up in the text
	NoModel bool           `json:"no_model"` // the user has no model to read questions
	NotUsed []string       `json:"not_used"` // parts of the question that no filter covers
	Unknown []string       `json:"unknown"`  // names that nothing in the sections has
	Results []SearchResult `json:"results"`
	Total   int            `json:"total"`
	Closest bool           `json:"closest,omitempty"` // nothing meets a condition: these come nearest by text
	Paths   [][]PathStep   `json:"paths,omitempty"`
	Waiting int            `json:"waiting,omitempty"` // files the graph database does not have yet
}

// SearchResult is one thing with the proof that it fits.
type SearchResult struct {
	Entity  EntitySummary  `json:"entity"`
	With    *EntitySummary `json:"with,omitempty"` // the other one of a pair
	Matched int            `json:"matched"`        // of the conditions
	Wanted  int            `json:"wanted"`
	Missing []string       `json:"missing,omitempty"`
	Why     []Reason       `json:"why,omitempty"`
}

// Reason is one condition that is met or one thing that is shared.
type Reason struct {
	Label  string         `json:"label"`
	Name   string         `json:"name"`
	Entity *EntitySummary `json:"entity,omitempty"`
	// InText: the words are in the file, but not as a connection.
	InText  bool       `json:"in_text,omitempty"`
	Sources []Evidence `json:"sources"`
}

// PathStep is one connection on the way from one thing to another.
type PathStep struct {
	From   EntitySummary `json:"from"`
	To     EntitySummary `json:"to"`
	Label  string        `json:"label"`
	Source Evidence      `json:"source"`
}

// search is one question being answered.
type search struct {
	*Searcher
	Question
	index Finder
	types map[string]Section
	vocab vocabulary
}

// Search answers a question from the given sections only.
func (s *Searcher) Search(ctx context.Context, q Question) (Answer, error) {
	q.Text = strings.TrimSpace(q.Text)
	if q.Form == nil && len(wordsOf(q.Text)) == 0 {
		return Answer{}, ErrEmptyQuestion
	}
	index, ok := s.graph.Finder()
	if !ok {
		return Answer{}, ErrSearchOffline
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	types, err := s.store.schemas(ctx, q.Sections)
	if err != nil {
		return Answer{}, err
	}
	r := &search{Searcher: s, Question: q, index: index, types: types, vocab: vocabularyOf(types)}
	a := Answer{NotUsed: []string{}, Unknown: []string{}, Results: []SearchResult{}}
	if err := r.readQuestion(ctx, &a); err != nil {
		return a, err
	}
	if err := r.linkNames(ctx, &a); err != nil {
		return a, err
	}
	switch a.Form.Action {
	case ActionTogether, ActionSimilar:
		err = r.around(ctx, &a)
	case ActionPath:
		err = r.path(ctx, &a)
	case ActionShared:
		err = r.shared(ctx, &a)
	default:
		err = r.find(ctx, &a)
	}
	if err != nil {
		return a, err
	}
	a.Total = max(a.Total, len(a.Results))
	a.Waiting, err = s.store.Waiting(ctx, q.Sections)
	return a, err
}

// offline says that the graph database failed, unless the caller gave up.
func offline(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	log.Printf("Graph search: %v", err)
	return ErrSearchOffline
}

func (r *search) readQuestion(ctx context.Context, a *Answer) (err error) {
	switch {
	case r.Form != nil:
		if !slices.Contains(actions, r.Form.Action) {
			r.Form.Action = ActionFind
		}
		a.Form = r.vocab.tidy(*r.Form)
		return nil
	case r.Client != nil:
		if a.Form, a.NotUsed, err = understand(ctx, r.Client, r.Model, r.vocab, r.Text); err == nil {
			a.ByModel = true
			return r.checkNames(ctx, &a.Form)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("Graph search: the model did not read the question, looking up names instead: %v", err)
	}
	a.NoModel = r.Client == nil
	known, err := r.store.formFromNames(ctx, r.vocab, r.Sections, r.Text)
	a.Form = known.Form
	return err
}

// checkNames compares the model's form with the known names in the question.
// A name of another type than its filter expects gets the connection that
// fits, and one that was left out, as Java in "Java developers", is added.
func (r *search) checkNames(ctx context.Context, f *Form) error {
	if f.Action != ActionFind {
		return nil
	}
	known, err := r.store.formFromNames(ctx, r.vocab, r.Sections, r.Text)
	if err != nil {
		return err
	}
	for i, c := range f.Conditions {
		typ, ok := known.types[c.Name]
		if !ok || slices.Contains(r.vocab.otherSide(c), typ) {
			continue
		}
		rel := r.vocab.relations[c.Connection]
		if c.Inverse && typ == f.Type && slices.Contains(rel.To, typ) {
			f.Type = rel.From[0] // "Savitri University graduates" lists people, not universities
		}
		f.Conditions[i].Connection, f.Conditions[i].Inverse = r.vocab.connectionTo(f.Type, typ)
	}
	for _, c := range known.Conditions {
		words := wordsOf(c.Name)
		if slices.ContainsFunc(f.Conditions, func(have Condition) bool {
			return findWords(wordsOf(have.Name), words) >= 0 || findWords(words, wordsOf(have.Name)) >= 0
		}) {
			continue
		}
		if c.Connection, c.Inverse = r.vocab.connectionTo(f.Type, known.types[c.Name]); c.Connection != "" {
			f.Conditions = append(f.Conditions, c)
		}
	}
	*f = r.vocab.tidy(*f)
	return nil
}

// linkNames finds the known things the names stand for. A choice the user
// made is kept when it is in the sections.
func (r *search) linkNames(ctx context.Context, a *Answer) error {
	link := func(n *Named, types []string) error {
		chosen := n.IDs
		n.clean()
		got, err := r.store.link(ctx, r.vocab, r.types, r.Sections, n.Name, types)
		if err != nil {
			return err
		}
		if len(chosen) > 0 && !slices.Equal(chosen, got.IDs) {
			about, err := r.store.summaries(ctx, r.types, r.Sections, chosen)
			if err != nil {
				return err
			}
			if first, ok := about[chosen[0]]; ok {
				got.Known = first.Name
				got.IDs = slices.DeleteFunc(slices.Clone(chosen), func(id string) bool { _, ok := about[id]; return !ok })
			}
		}
		*n = got
		if len(n.IDs) == 0 {
			a.Unknown = append(a.Unknown, n.Name)
		}
		return nil
	}
	for i := range a.Form.Conditions {
		c := &a.Form.Conditions[i]
		if err := link(&c.Named, r.vocab.otherSide(*c)); err != nil {
			return err
		}
	}
	for i := range a.Form.About {
		if err := link(&a.Form.About[i], sortedKeys(r.vocab.types)); err != nil {
			return err
		}
	}
	return nil
}

// find lists the things of a type by the conditions they meet.
func (r *search) find(ctx context.Context, a *Answer) error {
	passages := make(chan []PassageHit, 1)
	go func() { passages <- r.closePassages(ctx) }()

	var known []FindCondition
	var place []int // of each in the form
	for i, c := range a.Form.Conditions {
		if len(c.IDs) > 0 {
			known = append(known, FindCondition{Connection: c.Connection, Inverse: c.Inverse, Ongoing: c.Ongoing, Entities: c.IDs})
			place = append(place, i)
		}
	}
	var order []string
	why := map[string]map[int]Reason{}
	add := func(id string, condition int, reason Reason) {
		if why[id] == nil {
			why[id] = map[int]Reason{}
			order = append(order, id)
		}
		if _, ok := why[id][condition]; !ok {
			why[id][condition] = reason
		}
	}
	if len(known) > 0 {
		matches, err := r.index.Find(ctx, r.vocab.types[a.Form.Type].Kind, known, r.Sections)
		if err != nil {
			return offline(ctx, err)
		}
		evidence, err := r.evidence(ctx, matches)
		if err != nil {
			return err
		}
		for _, m := range matches {
			for _, h := range m.Hits {
				c := a.Form.Conditions[place[h.Condition]]
				if sources := evidence.of(h.Facts); len(sources) > 0 {
					add(m.ID, place[h.Condition], Reason{Label: c.Label, Name: c.Known, Sources: sources})
				}
			}
		}
	}
	for i, c := range a.Form.Conditions {
		if len(c.IDs) > 0 || c.Name == "" {
			continue
		}
		inText, err := r.store.namedInText(ctx, c.Name, a.Form.Type, r.Sections)
		if err != nil {
			return err
		}
		for _, t := range inText {
			add(t.Entity, i, Reason{Label: "mentions", Name: c.Name, InText: true, Sources: []Evidence{t.Evidence}})
		}
	}

	near, err := r.store.entitiesAt(ctx, <-passages, a.Form.Type, r.Sections)
	if err != nil {
		return err
	}
	if len(a.Form.Conditions) == 0 {
		return r.listAll(ctx, a, near)
	}
	if len(order) == 0 {
		a.Closest, order = true, near
	}
	about, err := r.ofType(ctx, order, a.Form.Type)
	if err != nil {
		return err
	}
	score := fuse(order, near)
	for _, id := range order {
		sum, ok := about[id]
		if !ok {
			continue
		}
		res := SearchResult{Entity: sum, Matched: len(why[id]), Wanted: len(a.Form.Conditions)}
		for i, c := range a.Form.Conditions {
			if reason, ok := why[id][i]; ok {
				res.Why = append(res.Why, reason)
			} else {
				res.Missing = append(res.Missing, cmp.Or(c.Known, c.Name))
			}
		}
		a.Results = append(a.Results, res)
	}
	slices.SortStableFunc(a.Results, func(x, y SearchResult) int {
		return cmp.Or(y.Matched-x.Matched, cmp.Compare(score[y.Entity.ID], score[x.Entity.ID]), y.Entity.Files-x.Entity.Files)
	})
	a.Total, a.Closest = len(a.Results), a.Closest && len(a.Results) > 0
	a.Results = a.Results[:min(len(a.Results), maxResults)]
	return nil
}

// listAll answers "all candidates", and a question that only the text can
// answer: then what the closest passages are about comes first.
func (r *search) listAll(ctx context.Context, a *Answer, near []string) error {
	list, total, err := r.store.ListEntities(ctx, r.Sections, EntityFilter{Type: a.Form.Type, Limit: maxResults})
	if err != nil {
		return err
	}
	if len(a.NotUsed) > 0 && len(near) > 0 {
		about, err := r.ofType(ctx, near, a.Form.Type)
		if err != nil {
			return err
		}
		var first []EntitySummary
		for _, id := range near {
			if sum, ok := about[id]; ok {
				first = append(first, sum)
			}
		}
		list = append(first, slices.DeleteFunc(list, func(e EntitySummary) bool { return slices.Contains(near, e.ID) })...)
	}
	for _, e := range list[:min(len(list), maxResults)] {
		a.Results = append(a.Results, SearchResult{Entity: e})
	}
	a.Total = total
	return nil
}

// around answers "who was there with X" and "who is like X".
func (r *search) around(ctx context.Context, a *Answer) error {
	id := "" // every pair
	if len(a.Form.About) > 0 {
		if len(a.Form.About[0].IDs) == 0 {
			return nil
		}
		id = a.Form.About[0].IDs[0]
	} else if a.Form.Action != ActionTogether {
		return nil
	}
	var matches []Match
	var err error
	label := "both"
	if a.Form.Action == ActionSimilar {
		matches, err = r.index.Similar(ctx, id, r.Sections)
	} else {
		if a.Form.Connection == "" {
			if a.Form.Connection, err = r.sharedConnection(ctx, id); err != nil {
				return err
			}
		}
		label = r.vocab.label(a.Form.Connection, false)
		matches, err = r.index.Together(ctx, id, a.Form.Connection, a.Form.SameTime, r.Sections)
	}
	if err != nil {
		return offline(ctx, err)
	}
	evidence, err := r.evidence(ctx, matches)
	if err != nil {
		return err
	}
	var ids []string
	for _, m := range matches {
		ids = append(ids, m.ID, m.With)
		for _, h := range m.Hits {
			ids = append(ids, h.Shared)
		}
	}
	about, err := r.store.summaries(ctx, r.types, r.Sections, ids)
	if err != nil {
		return err
	}
	for _, m := range matches {
		res := SearchResult{Entity: about[m.ID]}
		if other, ok := about[m.With]; ok && id == "" {
			second := res.Entity
			res.Entity, res.With = other, &second
		}
		for _, h := range m.Hits {
			shared, ok := about[h.Shared]
			// Every connection on the way must still be there.
			if sources := evidence.of(h.Facts); ok && len(sources) == len(slices.Compact(slices.Sorted(slices.Values(h.Facts)))) {
				res.Why = append(res.Why, Reason{Label: label, Name: shared.Name, Entity: &shared, Sources: sources})
			}
		}
		if res.Entity.ID != "" && len(res.Why) > 0 {
			a.Results = append(a.Results, res)
		}
	}
	a.Total = len(a.Results)
	a.Results = a.Results[:min(len(a.Results), maxResults)]
	return nil
}

// sharedConnection picks what "together" means when the question does not
// say: the dated connection that one thing, or the sections, have most of.
func (r *search) sharedConnection(ctx context.Context, id string) (string, error) {
	dated := []string{}
	for _, name := range sortedKeys(r.vocab.relations) {
		if r.vocab.relations[name].Dates {
			dated = append(dated, name)
		}
	}
	var best []string
	err := r.store.db.SelectContext(ctx, &best, `
		SELECT f.type FROM graph_facts f JOIN graph_mentions m ON m.id = f.subject_mention
		WHERE f.section_id = ANY($1) AND f.type = ANY($2) AND ($3 = '' OR m.entity_id = $3)
		GROUP BY f.type ORDER BY count(*) DESC, f.type LIMIT 1`, pq.Array(r.Sections), pq.Array(dated), id)
	if err != nil || len(best) == 0 {
		return "", err
	}
	return best[0], nil
}

func (r *search) path(ctx context.Context, a *Answer) error {
	if len(a.Form.About) < 2 || len(a.Form.About[0].IDs) == 0 || len(a.Form.About[1].IDs) == 0 {
		return nil
	}
	paths, err := r.index.Paths(ctx, a.Form.About[0].IDs[0], a.Form.About[1].IDs[0], r.Sections)
	if err != nil {
		return offline(ctx, err)
	}
	var ids []string
	for _, p := range paths {
		ids = append(ids, p...)
	}
	facts, err := r.store.factsByID(ctx, r.Sections, ids)
	if err != nil {
		return err
	}
	var ends []string
	for _, f := range facts {
		ends = append(ends, f.Subject, f.Object)
	}
	about, err := r.store.summaries(ctx, r.types, r.Sections, ends)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, p := range paths {
		var steps []PathStep
		key := ""
		for _, id := range p {
			f, ok := facts[id]
			if !ok {
				break
			}
			key += f.Subject + f.Type + f.Object + " "
			steps = append(steps, PathStep{From: about[f.Subject], To: about[f.Object], Label: relationLabel(r.types[f.SectionID].Schema, f.Type), Source: f.evidence()})
		}
		if len(steps) == len(p) && !seen[key] { // two files can say the same
			seen[key] = true
			a.Paths = append(a.Paths, steps)
		}
	}
	a.Total = len(a.Paths)
	return nil
}

// shared lists what connects the user's sections.
func (r *search) shared(ctx context.Context, a *Answer) error {
	list, total, err := r.store.ListEntities(ctx, r.Allowed, EntityFilter{Across: true, Limit: maxResults})
	if err != nil {
		return err
	}
	for _, e := range list {
		a.Results = append(a.Results, SearchResult{Entity: e})
	}
	a.Total = total
	return nil
}

// closePassages returns the passages nearest to the question. They only order
// the results, so a failure is not one of the search.
func (r *search) closePassages(ctx context.Context) []PassageHit {
	if r.passages == nil || r.Text == "" {
		return nil
	}
	hits, err := r.passages.FindPassages(ctx, r.Text, r.Sections, maxPassages)
	if err != nil {
		log.Printf("Graph search: no order by text: %v", err)
	}
	return hits
}

// fuse joins ranked lists: what is high in several comes first.
func fuse(lists ...[]string) map[string]float64 {
	score := map[string]float64{}
	for _, list := range lists {
		for i, id := range list {
			score[id] += 1 / float64(rrfK+i+1)
		}
	}
	return score
}

// ofType describes those of the things that are of the type in a section.
func (r *search) ofType(ctx context.Context, ids []string, typ string) (map[string]EntitySummary, error) {
	var fit []string
	if err := r.store.db.SelectContext(ctx, &fit, `
		SELECT DISTINCT entity_id FROM graph_mentions WHERE entity_id = ANY($1) AND section_id = ANY($2) AND type = $3`,
		pq.Array(nonNil(ids)), pq.Array(r.Sections), typ); err != nil {
		return nil, err
	}
	about, err := r.store.summaries(ctx, r.types, r.Sections, fit)
	if err != nil {
		return nil, err
	}
	related, err := r.store.related(ctx, r.Sections, fit)
	for id, sum := range about {
		sum.Related = related[id]
		about[id] = sum
	}
	return about, err
}

// proof holds facts by id. One the user marked as wrong, or of a section that
// is not searched, is not in it.
type proof map[string]factRow

func (r *search) evidence(ctx context.Context, matches []Match) (proof, error) {
	var ids []string
	for _, m := range matches {
		for _, h := range m.Hits {
			ids = append(ids, h.Facts...)
		}
	}
	return r.store.factsByID(ctx, r.Sections, ids)
}

// of returns the sources, the surest first.
func (p proof) of(ids []string) []Evidence {
	var rows []factRow
	for _, id := range slices.Compact(slices.Sorted(slices.Values(ids))) {
		if f, ok := p[id]; ok {
			rows = append(rows, f)
		}
	}
	slices.SortStableFunc(rows, func(a, b factRow) int { return cmp.Compare(b.Confidence, a.Confidence) })
	out := make([]Evidence, len(rows))
	for i, f := range rows {
		out[i] = f.evidence()
		out[i].Subject = f.Subject
	}
	return out
}
