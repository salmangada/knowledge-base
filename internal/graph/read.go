package graph

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Every read takes the sections the user may see and shows nothing that
// comes from another one, not even an entity's name.

const (
	maxPageFacts  = 2000 // facts loaded for one entity's page
	maxGroupItems = 50   // things listed per group that connect to the page's
	maxOwnItems   = 500  // and that the page's connects to
	maxReviews    = 50   // open ones, and as many decisions
	undoDays      = 30   // how long a merge is listed for undoing
)

// relationLabel words a relation type; one the schema no longer has keeps
// its id in plain letters.
func relationLabel(s Schema, id string) string {
	if t, ok := s.RelationTypes[id]; ok {
		return t.Label
	}
	return strings.ToLower(strings.ReplaceAll(id, "_", " "))
}

func entityLabel(s Schema, id string) string {
	if t, ok := s.EntityTypes[id]; ok {
		return t.Label
	}
	return strings.ReplaceAll(id, "_", " ")
}

// schemas loads the types and names of the sections.
func (s *Store) schemas(ctx context.Context, sections []string) (map[string]Section, error) {
	var rows []sectionRow
	if err := s.db.SelectContext(ctx, &rows, sectionSelect+` AND k.id = ANY($1)`, pq.Array(sections)); err != nil {
		return nil, err
	}
	out := map[string]Section{}
	for _, row := range rows {
		sec, err := row.section()
		if err != nil {
			return nil, err
		}
		out[sec.ID] = sec
	}
	return out, nil
}

// EntityFilter narrows a list of entities.
type EntityFilter struct {
	Type   string // entity type of the section
	Name   string // part of a name
	Across bool   // only those in more than one section
	// MergeWith keeps what can be merged with this entity.
	MergeWith string
	Limit     int
	Offset    int
}

type summaryRow struct {
	ID       string         `db:"id"`
	Kind     Kind           `db:"kind"`
	Name     string         `db:"name"`
	Type     string         `db:"type"`
	Files    int            `db:"files"`
	Sections pq.StringArray `db:"sections"`
	Total    int            `db:"total"`
}

func (r summaryRow) summary(types map[string]Section) EntitySummary {
	out := EntitySummary{ID: r.ID, Name: r.Name, Kind: r.Kind, Type: r.Type, Files: r.Files, Sections: r.Sections}
	out.Label = entityLabel(Schema{}, r.Type)
	for _, id := range r.Sections {
		if t, ok := types[id].Schema.EntityTypes[r.Type]; ok {
			out.Label = t.Label
			break
		}
	}
	return out
}

// shownName is the name the user chose, if a visible file uses it, or else
// the one most files use.
const shownName = `CASE WHEN bool_or(m.raw_name = e.chosen_name) THEN e.chosen_name ELSE mode() WITHIN GROUP (ORDER BY m.raw_name) END`

// summarySelect describes entities. $1: sections.
const summarySelect = `
	SELECT m.entity_id AS id, e.kind, ` + shownName + ` AS name,
		mode() WITHIN GROUP (ORDER BY m.type) AS type, count(DISTINCT m.document_id) AS files,
		array_agg(DISTINCT m.section_id) AS sections, count(*) OVER () AS total
	FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id
	WHERE m.section_id = ANY($1)`

// ListEntities returns a page of the sections' entities, the most mentioned
// first, and how many there are.
func (s *Store) ListEntities(ctx context.Context, sections []string, f EntityFilter) ([]EntitySummary, int, error) {
	types, err := s.schemas(ctx, sections)
	if err != nil {
		return nil, 0, err
	}
	var rows []summaryRow
	if err := s.db.SelectContext(ctx, &rows, summarySelect+`
			AND ($7 = '' OR EXISTS (SELECT 1 FROM graph_entities w WHERE w.id = $7 AND w.id <> e.id AND w.kind = e.kind AND w.scope = e.scope))
		GROUP BY m.entity_id, e.kind, e.chosen_name
		HAVING ($2 = '' OR bool_or(m.type = $2))
			AND ($3 = '' OR bool_or(strpos(lower(m.raw_name), lower($3)) > 0))
			AND (NOT $4 OR count(DISTINCT m.section_id) > 1)
		ORDER BY files DESC, lower(`+shownName+`), id LIMIT $5 OFFSET $6`,
		pq.Array(sections), f.Type, strings.TrimSpace(f.Name), f.Across, f.Limit, f.Offset, f.MergeWith); err != nil {
		return nil, 0, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	related, err := s.related(ctx, sections, ids)
	if err != nil {
		return nil, 0, err
	}
	out, total := make([]EntitySummary, 0, len(rows)), 0
	for _, r := range rows {
		sum := r.summary(types)
		sum.Related = related[r.ID]
		out, total = append(out, sum), r.Total
	}
	return out, total, nil
}

// maxRelated is how many connected names a list shows for each entity.
const maxRelated = 3

// related names a few things each entity is connected to: what goes on now
// and the latest first.
func (s *Store) related(ctx context.Context, sections, ids []string) (map[string][]string, error) {
	var rows []struct {
		ID    string         `db:"id"`
		Names pq.StringArray `db:"names"`
	}
	err := s.db.SelectContext(ctx, &rows, `
		WITH sides AS (
			SELECT a.entity_id AS id, b.entity_id AS other, f.ongoing, f.valid_from, f.confidence, f.type, a.entity_id AS subject, b.entity_id AS object
			FROM graph_facts f JOIN graph_mentions a ON a.id = f.subject_mention JOIN graph_mentions b ON b.id = f.object_mention
			WHERE a.entity_id = ANY($1) AND f.section_id = ANY($2)
			UNION ALL
			SELECT b.entity_id, a.entity_id, f.ongoing, f.valid_from, f.confidence, f.type, a.entity_id, b.entity_id
			FROM graph_facts f JOIN graph_mentions a ON a.id = f.subject_mention JOIN graph_mentions b ON b.id = f.object_mention
			WHERE b.entity_id = ANY($1) AND f.section_id = ANY($2)
		), each AS (
			SELECT s.id, s.other,
				row_number() OVER (PARTITION BY s.id ORDER BY bool_or(s.ongoing) DESC, max(s.valid_from) DESC NULLS LAST, max(s.confidence) DESC, s.other) AS place
			FROM sides s
			WHERE s.id <> s.other AND NOT EXISTS (SELECT 1 FROM graph_corrections c
				WHERE c.subject_entity = s.subject AND c.type = s.type AND c.object_entity = s.object AND c.action = 'hide')
			GROUP BY s.id, s.other
		), named AS (
			SELECT m.entity_id AS id, `+shownName+` AS name FROM graph_mentions m JOIN graph_entities e ON e.id = m.entity_id
			WHERE m.section_id = ANY($2) AND m.entity_id IN (SELECT other FROM each WHERE place <= $3)
			GROUP BY m.entity_id, e.chosen_name)
		SELECT each.id, array_agg(named.name ORDER BY each.place) AS names
		FROM each JOIN named ON named.id = each.other WHERE each.place <= $3 GROUP BY each.id`,
		pq.Array(ids), pq.Array(sections), maxRelated)
	out := map[string][]string{}
	for _, r := range rows {
		out[r.ID] = r.Names
	}
	return out, err
}

// summaries describes the entities by id.
func (s *Store) summaries(ctx context.Context, types map[string]Section, sections, ids []string) (map[string]EntitySummary, error) {
	var rows []summaryRow
	if err := s.db.SelectContext(ctx, &rows, summarySelect+` AND m.entity_id = ANY($2) GROUP BY m.entity_id, e.kind, e.chosen_name`,
		pq.Array(sections), pq.Array(ids)); err != nil {
		return nil, err
	}
	out := map[string]EntitySummary{}
	for _, r := range rows {
		out[r.ID] = r.summary(types)
	}
	return out, nil
}

type mentionRow struct {
	ID         string    `db:"id"`
	EntityID   string    `db:"entity_id"`
	DocumentID string    `db:"document_id"`
	SectionID  string    `db:"section_id"`
	Type       string    `db:"type"`
	RawName    string    `db:"raw_name"`
	Attrs      []byte    `db:"attrs"`
	MatchedBy  string    `db:"matched_by"`
	Title      string    `db:"title"`
	FileName   string    `db:"file_name"`
	AddedAt    time.Time `db:"created_at"`
	IsSubject  bool      `db:"is_subject"` // the file is about it
}

// mentions loads the visible mentions of the entities, newest file first.
func (s *Store) mentions(ctx context.Context, sections, entityIDs []string) ([]mentionRow, error) {
	var rows []mentionRow
	err := s.db.SelectContext(ctx, &rows, `
		SELECT m.id, m.entity_id, m.document_id, m.section_id, m.type, m.raw_name, m.attrs, m.matched_by, d.title, d.file_name, d.created_at,
			EXISTS (SELECT 1 FROM graph_documents g WHERE g.subject_mention = m.id) AS is_subject
		FROM graph_mentions m JOIN documents d ON d.id = m.document_id AND d.deleted_at IS NULL
		WHERE m.entity_id = ANY($1) AND m.section_id = ANY($2) ORDER BY d.created_at DESC, m.id`,
		pq.Array(entityIDs), pq.Array(sections))
	return rows, err
}

// details gathers the values the mentions give for each attribute.
func details(rows []mentionRow) map[string][]string {
	out := map[string][]string{}
	for _, r := range rows {
		var attrs map[string]string
		_ = json.Unmarshal(r.Attrs, &attrs)
		for k, v := range attrs {
			if v != "" && !slices.ContainsFunc(out[k], func(have string) bool { return strings.EqualFold(have, v) }) {
				out[k] = append(out[k], v)
			}
		}
	}
	return out
}

type factRow struct {
	ID             string     `db:"id"`
	DocumentID     string     `db:"document_id"`
	SectionID      string     `db:"section_id"`
	SubjectMention string     `db:"subject_mention"`
	ObjectMention  string     `db:"object_mention"`
	Subject        string     `db:"subject"`
	Object         string     `db:"object"`
	SubjectName    string     `db:"subject_name"`
	ObjectName     string     `db:"object_name"`
	Type           string     `db:"type"`
	Props          []byte     `db:"props"`
	Dates          string     `db:"dates"`
	From           *time.Time `db:"valid_from"`
	To             *time.Time `db:"valid_to"`
	Ongoing        bool       `db:"ongoing"`
	ChunkID        string     `db:"chunk_id"`
	ChunkIndex     int        `db:"chunk_index"`
	Page           int        `db:"page"`
	Quote          string     `db:"quote"`
	Confidence     float64    `db:"confidence"`
	Title          string     `db:"title"`
	FileName       string     `db:"file_name"`
	Action         string     `db:"action"`
}

// factSelect loads facts with their file and what the user said about them.
const factSelect = `
	SELECT f.id, f.document_id, f.section_id, f.subject_mention, f.object_mention, a.entity_id AS subject, b.entity_id AS object,
		a.raw_name AS subject_name, b.raw_name AS object_name, f.type, f.props, f.dates, f.valid_from, f.valid_to, f.ongoing,
		f.chunk_id, COALESCE(k.chunk_index, 0) AS chunk_index, f.page, f.quote, f.confidence, d.title, d.file_name, COALESCE(c.action, '') AS action
	FROM graph_facts f
	JOIN graph_mentions a ON a.id = f.subject_mention JOIN graph_mentions b ON b.id = f.object_mention
	JOIN documents d ON d.id = f.document_id AND d.deleted_at IS NULL
	LEFT JOIN chunks k ON k.id = f.chunk_id
	LEFT JOIN graph_corrections c ON c.subject_entity = a.entity_id AND c.type = f.type AND c.object_entity = b.entity_id`

// facts loads the visible facts of the entities, newest file first.
func (s *Store) facts(ctx context.Context, sections, entityIDs []string, limit int) ([]factRow, error) {
	var rows []factRow
	err := s.db.SelectContext(ctx, &rows, factSelect+`
		WHERE (a.entity_id = ANY($1) OR b.entity_id = ANY($1)) AND f.section_id = ANY($2)
		ORDER BY d.created_at DESC, f.confidence DESC, f.id LIMIT $3`, pq.Array(entityIDs), pq.Array(sections), limit)
	return rows, err
}

// factsByID loads the facts that are visible and not marked as wrong.
func (s *Store) factsByID(ctx context.Context, sections, ids []string) (map[string]factRow, error) {
	var rows []factRow
	err := s.db.SelectContext(ctx, &rows, factSelect+` WHERE f.id = ANY($1) AND f.section_id = ANY($2)`, pq.Array(nonNil(ids)), pq.Array(sections))
	out := make(map[string]factRow, len(rows))
	for _, f := range rows {
		if f.Action != ActionHide {
			out[f.ID] = f
		}
	}
	return out, err
}

// textMention is a thing whose file, or a part of it, has some words.
type textMention struct {
	Entity string
	Evidence
}

// namedInText finds a name that is no known thing in the files' text, and the
// things of a type that those parts are about.
func (s *Store) namedInText(ctx context.Context, name, typ string, sections []string) ([]textMention, error) {
	var chunks []struct {
		ID         string `db:"id"`
		DocumentID string `db:"document_id"`
		Index      int    `db:"chunk_index"`
		Content    string `db:"content"`
		Metadata   string `db:"metadata"`
		Title      string `db:"title"`
		FileName   string `db:"file_name"`
	}
	if err := s.db.SelectContext(ctx, &chunks, `
		SELECT c.id, c.document_id, c.chunk_index, c.content, COALESCE(c.metadata::text, '') AS metadata, d.title, d.file_name
		FROM chunks c JOIN documents d ON d.id = c.document_id AND d.deleted_at IS NULL
		WHERE d.knowledge_base_id = ANY($1) AND c.content ILIKE '%' || $2 || '%' ORDER BY d.created_at DESC, c.chunk_index LIMIT $3`,
		pq.Array(sections), escapeLike(name), maxTextMentions); err != nil {
		return nil, err
	}
	var hits []PassageHit
	found := map[string]Evidence{}
	for _, c := range chunks {
		for _, l := range strings.Split(c.Content, "\n") {
			if findWords(wordsOf(l), wordsOf(name)) >= 0 { // whole words only
				hits = append(hits, PassageHit{DocumentID: c.DocumentID, ChunkID: c.ID})
				found[c.ID] = Evidence{DocumentID: c.DocumentID, Title: c.Title, FileName: c.FileName, Page: chunkPage(c.Metadata),
					ChunkID: c.ID, ChunkIndex: c.Index, Quote: clipQuote(plainText(l))}
				break
			}
		}
	}
	at, err := s.entitiesIn(ctx, hits, typ, sections)
	var out []textMention
	seen := map[string]bool{}
	for _, h := range hits {
		for _, id := range at[h.ChunkID] {
			if !seen[id] {
				seen[id] = true
				out = append(out, textMention{id, found[h.ChunkID]})
			}
		}
	}
	return out, err
}

// entitiesAt lists the things of a type that the passages are about, in their order.
func (s *Store) entitiesAt(ctx context.Context, hits []PassageHit, typ string, sections []string) ([]string, error) {
	at, err := s.entitiesIn(ctx, hits, typ, sections)
	var out []string
	for _, h := range hits {
		for _, id := range at[h.ChunkID] {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out, err
}

// entitiesIn maps each passage to the things of a type it is about: what its
// file is about, or else what the passage names.
func (s *Store) entitiesIn(ctx context.Context, hits []PassageHit, typ string, sections []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(hits) == 0 {
		return out, nil
	}
	docs, chunks := make([]string, len(hits)), make([]string, len(hits))
	for i, h := range hits {
		docs[i], chunks[i] = h.DocumentID, h.ChunkID
	}
	var rows []struct {
		Chunk  string `db:"chunk"`
		Entity string `db:"entity"`
	}
	err := s.db.SelectContext(ctx, &rows, `
		SELECT p.chunk, m.entity_id AS entity
		FROM unnest($1::text[], $2::text[]) AS p(doc, chunk)
		LEFT JOIN graph_documents g ON g.document_id = p.doc AND NOT g.removed
		LEFT JOIN graph_mentions subject ON subject.id = g.subject_mention AND subject.type = $3
		JOIN graph_mentions m ON m.document_id = p.doc AND m.type = $3 AND m.section_id = ANY($4)
			AND (m.id = subject.id OR (subject.id IS NULL AND p.chunk = ANY(m.chunk_ids)))
		ORDER BY m.raw_name, m.id`, pq.Array(docs), pq.Array(chunks), typ, pq.Array(sections))
	for _, r := range rows {
		out[r.Chunk] = append(out[r.Chunk], r.Entity)
	}
	return out, err
}

func (f factRow) evidence() Evidence {
	e := Evidence{FactID: f.ID, DocumentID: f.DocumentID, Title: f.Title, FileName: f.FileName, Page: f.Page,
		ChunkID: f.ChunkID, ChunkIndex: f.ChunkIndex, Quote: f.Quote, Dates: f.Dates, Ongoing: f.Ongoing}
	if f.From != nil {
		e.From = f.From.Format(time.DateOnly)
	}
	if f.To != nil {
		e.To = f.To.Format(time.DateOnly)
	}
	_ = json.Unmarshal(f.Props, &e.Details)
	return e
}

// Entity returns an entity's page, built only from the given sections.
func (s *Store) Entity(ctx context.Context, id string, sections []string) (EntityPage, error) {
	types, err := s.schemas(ctx, sections)
	if err != nil {
		return EntityPage{}, err
	}
	seen, err := s.mentions(ctx, sections, []string{id})
	if err != nil {
		return EntityPage{}, err
	}
	if len(seen) == 0 {
		return EntityPage{}, ErrNotFound
	}
	facts, err := s.facts(ctx, sections, []string{id}, maxPageFacts)
	if err != nil {
		return EntityPage{}, err
	}
	ids := []string{id}
	for _, f := range facts {
		ids = append(ids, f.Subject, f.Object)
	}
	about, err := s.summaries(ctx, types, sections, ids)
	if err != nil {
		return EntityPage{}, err
	}

	page := EntityPage{EntitySummary: about[id], Aliases: []string{}, Details: details(seen), Places: []SectionUse{}, Mentions: []MentionedIn{}}
	files := map[string]map[string]bool{} // section -> documents
	for _, m := range seen {
		if m.RawName != page.Name && !slices.Contains(page.Aliases, m.RawName) {
			page.Aliases = append(page.Aliases, m.RawName)
		}
		if files[m.SectionID] == nil {
			files[m.SectionID] = map[string]bool{}
			page.Places = append(page.Places, SectionUse{SectionID: m.SectionID, Name: types[m.SectionID].Name,
				Label: entityLabel(types[m.SectionID].Schema, m.Type)})
		}
		files[m.SectionID][m.DocumentID] = true
		page.Mentions = append(page.Mentions, MentionedIn{DocumentID: m.DocumentID, Title: m.Title, FileName: m.FileName,
			SectionID: m.SectionID, Name: m.RawName, MatchedBy: m.MatchedBy})
	}
	for i, p := range page.Places {
		page.Places[i].Files = len(files[p.SectionID])
	}
	page.Groups = groupFacts(id, facts, types, about)
	page.Profile, page.Versions = profileOf(seen, facts, types)
	return page, nil
}

// groupFacts gathers the facts about one entity by connection and direction.
func groupFacts(id string, facts []factRow, types map[string]Section, about map[string]EntitySummary) []FactGroup {
	type groupKey struct {
		label   string
		inverse bool
	}
	groups := map[groupKey]*FactGroup{}
	items := map[groupKey]map[string]*ConnectionItem{}
	doubt := map[*ConnectionItem]float64{} // chance that every source is wrong
	for _, f := range facts {
		schema := types[f.SectionID].Schema
		other, key := f.Object, groupKey{relationLabel(schema, f.Type), false}
		if f.Object == id {
			other, key = f.Subject, groupKey{key.label, true}
			if inverse := schema.RelationTypes[f.Type].Inverse; inverse != "" {
				key.label = inverse
			}
		}
		if other == id { // two names that were joined
			continue
		}
		if groups[key] == nil {
			groups[key] = &FactGroup{Type: f.Type, Label: key.label, Inverse: key.inverse}
			items[key] = map[string]*ConnectionItem{}
		}
		item := items[key][other]
		if item == nil {
			item = &ConnectionItem{Entity: about[other], Hidden: f.Action == ActionHide, Confirmed: f.Action == ActionConfirm}
			items[key][other] = item
			doubt[item] = 1
		}
		doubt[item] *= 1 - f.Confidence
		item.Sources = append(item.Sources, f.evidence())
	}

	out := []FactGroup{}
	for key, g := range groups {
		list := slices.Collect(maps.Values(items[key]))
		slices.SortFunc(list, func(a, b *ConnectionItem) int {
			return cmp.Or(cmpBool(a.Hidden, b.Hidden), cmp.Compare(latest(b), latest(a)),
				cmp.Compare(doubt[a], doubt[b]), strings.Compare(strings.ToLower(a.Entity.Name), strings.ToLower(b.Entity.Name)),
				strings.Compare(a.Entity.ID, b.Entity.ID))
		})
		g.Total = len(list)
		limit := maxOwnItems
		if g.Inverse {
			limit = maxGroupItems
		}
		for _, item := range list[:min(len(list), limit)] {
			item.Confidence = confidenceLabel(1 - doubt[item])
			g.Items = append(g.Items, *item)
		}
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b FactGroup) int {
		return cmp.Or(cmpBool(a.Inverse, b.Inverse), strings.Compare(a.Label, b.Label))
	})
	return out
}

func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// latest is when a connection ended, for showing the newest first; those that
// still go on come before all others, the last started first.
func latest(c *ConnectionItem) string {
	best := ""
	for _, e := range c.Sources {
		if e.Ongoing {
			best = max(best, "9999"+e.From)
		}
		best = max(best, cmp.Or(e.To, e.From))
	}
	return best
}

// Reviews lists the open questions and the recent decisions whose two sides
// the user can see completely. section narrows them to one section, "" is all.
func (s *Store) Reviews(ctx context.Context, sections []string, section string) ([]Review, error) {
	types, err := s.schemas(ctx, sections)
	if err != nil {
		return nil, err
	}
	// A merged pair has all its mentions on side A; those of B are the moved ones.
	var rows []reviewRow
	for _, open := range []bool{true, false} {
		var some []reviewRow
		if err := s.db.SelectContext(ctx, &some, `
			SELECT `+reviewColumns+` FROM graph_match_reviews r
			WHERE (r.status = 'open') = $5 AND (r.status = 'merged' OR EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = r.entity_b))
				AND (r.status = 'open' OR ((r.status = 'merged' OR r.decided_by = 'user') AND r.updated_at > now() - make_interval(days => $3)))
				AND EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id = r.entity_a AND m.section_id = ANY($1))
				AND NOT EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id IN (r.entity_a, r.entity_b) AND m.section_id <> ALL($1))
				AND ($2 = '' OR EXISTS (SELECT 1 FROM graph_mentions m WHERE m.entity_id IN (r.entity_a, r.entity_b) AND m.section_id = $2))
			ORDER BY r.updated_at DESC, r.id LIMIT $4`, pq.Array(sections), section, undoDays, maxReviews, open); err != nil {
			return nil, err
		}
		rows = append(rows, some...)
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.EntityA, r.EntityB)
	}
	seen, err := s.mentions(ctx, sections, ids)
	if err != nil {
		return nil, err
	}
	facts, err := s.facts(ctx, sections, ids, maxPageFacts)
	if err != nil {
		return nil, err
	}

	out := []Review{}
	for _, r := range rows {
		inA := func(m string, entity string) bool { return entity == r.EntityA && !slices.Contains(r.Moved, m) }
		inB := func(m string, entity string) bool { return entity == r.EntityB || slices.Contains(r.Moved, m) }
		review := Review{ID: r.ID, Status: r.Status, DecidedBy: r.DecidedBy, Reasons: nonNil(r.Reasons), UpdatedAt: r.UpdatedAt,
			A: side(r.EntityA, seen, facts, types, inA), B: side(r.EntityB, seen, facts, types, inB)}
		if r.apart() {
			review.Status = "apart"
		}
		if review.A.Name == "" || review.B.Name == "" {
			continue // a later merge took one side with it; that one comes first
		}
		out = append(out, review)
	}
	return out, nil
}

// side describes one entity of a review from the mentions that belong to it.
func side(id string, seen []mentionRow, facts []factRow, types map[string]Section, mine func(mention, entity string) bool) ReviewSide {
	out := ReviewSide{EntityID: id, Facts: []string{}, Files: []string{}}
	var rows []mentionRow
	for _, m := range seen {
		if !mine(m.ID, m.EntityID) {
			continue
		}
		rows = append(rows, m)
		if out.Name == "" {
			out.Name, out.Label = m.RawName, entityLabel(types[m.SectionID].Schema, m.Type)
		}
		if name := cmp.Or(m.Title, m.FileName); !slices.Contains(out.Files, name) {
			out.Files = append(out.Files, name)
		}
	}
	out.Details = details(rows)
	for _, f := range facts {
		if len(out.Facts) == 6 {
			break
		}
		if !mine(f.SubjectMention, f.Subject) && !mine(f.ObjectMention, f.Object) {
			continue
		}
		line := f.SubjectName + " " + relationLabel(types[f.SectionID].Schema, f.Type) + " " + f.ObjectName
		if f.Dates != "" {
			line += ", " + f.Dates
		}
		if !slices.Contains(out.Facts, line) {
			out.Facts = append(out.Facts, line)
		}
	}
	return out
}

// FileStates returns the graph part of the section's files by document id.
func (s *Store) FileStates(ctx context.Context, sectionID string) (map[string]FileState, error) {
	types, err := s.schemas(ctx, []string{sectionID})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		DocumentID string `db:"document_id"`
		Entities   int    `db:"entities"`
		Facts      int    `db:"facts"`
		InGraph    bool   `db:"in_graph"`
		Outdated   bool   `db:"outdated"`
		Subject    string `db:"subject"`
	}
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT g.document_id, g.in_graph, g.schema_version < s.schema_version AS outdated, COALESCE(m.entity_id, '') AS subject,
			(SELECT count(*) FROM graph_mentions x WHERE x.document_id = g.document_id) AS entities,
			(SELECT count(*) FROM graph_facts x WHERE x.document_id = g.document_id) AS facts
		FROM graph_documents g JOIN graph_sections s ON s.section_id = g.section_id
		LEFT JOIN graph_mentions m ON m.id = g.subject_mention
		WHERE g.section_id = $1 AND NOT g.removed`, sectionID); err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range rows {
		if r.Subject != "" {
			ids = append(ids, r.Subject)
		}
	}
	about, err := s.summaries(ctx, types, []string{sectionID}, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]FileState{}
	for _, r := range rows {
		state := FileState{DocumentID: r.DocumentID, Entities: r.Entities, Facts: r.Facts, InGraph: r.InGraph, Outdated: r.Outdated}
		if sum, ok := about[r.Subject]; ok {
			state.Subject = &sum
		}
		out[r.DocumentID] = state
	}
	return out, nil
}
