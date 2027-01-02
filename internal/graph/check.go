package graph

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Starting confidence of a fact, from what its quote shows.
const (
	confidenceBoth = 0.9 // the quote names both things
	confidenceOne  = 0.7 // it names one; the other is the subject or named elsewhere
)

// Entity is one thing a document mentions.
type Entity struct {
	Type     string            `json:"type"`
	Name     string            `json:"name"`
	Attrs    map[string]string `json:"attrs,omitempty"`
	ChunkIDs []string          `json:"chunks"`
}

// Fact is one connection a document states. From and To index Entities.
type Fact struct {
	From       int               `json:"from"`
	To         int               `json:"to"`
	Type       string            `json:"type"`
	Attrs      map[string]string `json:"attrs,omitempty"`
	Dates      string            `json:"dates,omitempty"` // as written
	Period     Period            `json:"period,omitzero"` // what they mean
	ChunkID    string            `json:"chunk"`
	Page       int               `json:"page,omitempty"`
	Quote      string            `json:"quote"`
	Confidence float64           `json:"confidence"`
}

// Extraction is what was found, and proven, in a window or a document.
type Extraction struct {
	Subject  int            `json:"subject"` // index in Entities, -1 for none
	Entities []Entity       `json:"entities"`
	Facts    []Fact         `json:"facts"`
	Dropped  map[string]int `json:"dropped,omitempty"` // reason -> how many
}

// SubjectOf returns what the document is about, nil when unknown.
func (e Extraction) SubjectOf() *Subject {
	if e.Subject < 0 || e.Subject >= len(e.Entities) {
		return nil
	}
	return &Subject{Type: e.Entities[e.Subject].Type, Name: e.Entities[e.Subject].Name}
}

// Reasons something the model returned is not kept, shown in the file's trace.
const (
	dropUnknownType   = "unknown type"
	dropNotInText     = "name not in the document"
	dropNoTitle       = "named in a sentence, not as a title"
	dropDetail        = "detail not in the document"
	dropUnknownLink   = "connection not allowed between these types"
	dropNoThing       = "connects something not in the document"
	dropNoLine        = "names no line of the document"
	dropLineUnrelated = "its line names neither side"
	dropDates         = "dates not in the document"
)

const (
	maxNameChars   = 200
	maxDetailChars = 300
	maxQuoteChars  = 400
	// quoteReach is how many words may lie between a line and the name it
	// belongs to for the quote to be widened to both.
	quoteReach = 25
)

// checker holds a window prepared for checking the model's reply.
type checker struct {
	schema   Schema
	passages []checkedPassage
	lines    []line
	subject  *Subject // known from an earlier window
	words    []string // of the whole window
	out      Extraction
	index    map[string]int // type and name -> index in out.Entities, or twoOfName
}

// twoOfName marks a name that two people of the document have: a connection
// that gives only the name could belong to either.
const twoOfName = -1

func indexKey(entityType, name string) string {
	return entityType + "\x00" + strings.Join(wordsOf(name), " ")
}

type checkedPassage struct {
	Passage
	tokens []token
	words  []string
}

// checkReply keeps the entities and facts of a reply that the window's text
// proves, and counts the rest by reason.
func checkReply(s Schema, w Window, reply modelReply, subject *Subject) Extraction {
	c := &checker{schema: s, lines: w.lines(), subject: subject, index: map[string]int{}, out: Extraction{Subject: -1, Dropped: map[string]int{}}}
	for _, p := range w.Passages {
		tokens := tokenize(p.Text)
		c.passages = append(c.passages, checkedPassage{Passage: p, tokens: tokens, words: tokenWords(tokens)})
		c.words = append(c.words, tokenWords(tokens)...)
	}
	for _, e := range reply.Entities {
		c.addEntity(e)
	}
	c.setSubject(reply)
	for _, f := range reply.Facts {
		c.addFact(f)
	}
	for _, f := range reply.Facts {
		c.addListed(f)
	}
	return c.out
}

func (c *checker) drop(reason string) { c.out.Dropped[reason]++ }

func (c *checker) addEntity(e replyEntity) {
	t, ok := c.schema.EntityTypes[e.Type]
	if !ok {
		c.drop(dropUnknownType)
		return
	}
	name := strings.Trim(strings.Join(strings.Fields(e.Name), " "), " ,;:-–•|*")
	if r := []rune(name); len(r) > maxNameChars {
		name = string(r[:maxNameChars])
	}
	isSubject := c.subject != nil && c.subject.Type == e.Type && sameCleanName(t.Kind, c.subject.Name, name)
	chunks := c.chunksNaming(name)
	if len(NameForms(t.Kind, name).Names) == 0 || (len(chunks) == 0 && !isSubject) {
		c.drop(dropNotInText)
		return
	}
	if t.Titled && !c.isTitle(name) {
		c.drop(dropNoTitle)
		return
	}
	add := Entity{
		Type: e.Type, Name: name, ChunkIDs: chunks,
		Attrs: c.checkedDetails(e.Attrs, detailNames(t), c.words),
	}
	key := indexKey(e.Type, name)
	if i, ok := c.index[key]; !ok {
		c.index[key] = len(c.out.Entities)
	} else if i >= 0 && otherPerson(t, c.out.Entities[i], add) {
		c.index[key] = twoOfName
	}
	c.out.Entities = append(c.out.Entities, add)
}

// find returns the thing of one of the types with this name. One that the
// model only named in a connection is added, when its type is certain.
func (c *checker) find(name string, types []string) (int, bool) {
	if t := c.listedAs(name, types); t != "" {
		i := c.index[indexKey(t, name)]
		return i, i != twoOfName
	}
	if len(types) != 1 || strings.TrimSpace(name) == "" {
		return 0, false
	}
	c.addEntity(replyEntity{Type: types[0], Name: name})
	i, ok := c.index[indexKey(types[0], name)]
	return i, ok
}

// listedAs returns the first of the types a thing of this name has, "" for none.
func (c *checker) listedAs(name string, types []string) string {
	for _, t := range types {
		if _, ok := c.index[indexKey(t, name)]; ok {
			return t
		}
	}
	return ""
}

func sameCleanName(kind Kind, a, b string) bool {
	return nameKey(kind, a) == nameKey(kind, b)
}

// chunksNaming lists the chunks that contain the name.
func (c *checker) chunksNaming(name string) []string {
	needle := wordsOf(name)
	var out []string
	for _, p := range c.passages {
		if containsText(p.words, needle) {
			out = append(out, p.ChunkID)
		}
	}
	if len(out) == 0 { // cut in two by a chunk border
		for i := 1; i < len(c.passages); i++ {
			a, b := c.passages[i-1], c.passages[i]
			if containsText(slices.Concat(a.words, b.words), needle) {
				return []string{a.ChunkID, b.ChunkID}
			}
		}
	}
	return out
}

// beforeTitleRe is what may stand before a title on its line: nothing, a
// number, or anything that ends in a label, bullet or divider.
var beforeTitleRe = regexp.MustCompile(`^(?:\d+[.)]|.*[:|•·●▪◦–—]|.*\s-|-)?$`)

// isTitle reports whether the name stands as a title somewhere in the text.
func (c *checker) isTitle(name string) bool {
	needle := wordsOf(name)
	for _, p := range c.passages {
		for i := 0; i+len(needle) <= len(p.words); i++ {
			if !slices.Equal(p.words[i:i+len(needle)], needle) {
				continue
			}
			at := p.tokens[i].start
			before := p.Text[strings.LastIndexByte(p.Text[:at], '\n')+1 : at]
			if beforeTitleRe.MatchString(strings.Trim(before, " \t\r*_#>[(\"'“‘`")) {
				return true
			}
		}
	}
	return false
}

// checkedDetails keeps the allowed details whose value is in the text.
func (c *checker) checkedDetails(details replyDetails, allowed []string, text []string) map[string]string {
	out := map[string]string{}
	for _, name := range sortedKeys(details) {
		value := strings.Join(strings.Fields(details[name]), " ")
		if value == "" || !slices.Contains(allowed, name) {
			continue
		}
		if len(value) > maxDetailChars || !c.detailInText(name, value, text) {
			c.drop(dropDetail)
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *checker) detailInText(name, value string, text []string) bool {
	if slices.Contains(keyTypes, name) {
		key := KeyValue(name, value)
		return key != "" && slices.ContainsFunc(c.passages, func(p checkedPassage) bool {
			return slices.Contains(keysIn(name, p.Text), key)
		})
	}
	return containsText(text, wordsOf(value))
}

var (
	phoneRe   = regexp.MustCompile(`\+?\(?\d[\d \t\x{00a0}().\-]{6,18}\d`)
	webAddrRe = regexp.MustCompile(`(?i)\b(?:https?://)?(?:[a-z0-9\-]+\.)+[a-z]{2,}\b(?:/[^\s)>\]]*)?`)
)

// keysIn lists the identifying values of one type written in a text.
func keysIn(keyType, text string) []string {
	var found []string
	switch keyType {
	case "email":
		found = emailRe.FindAllString(text, -1)
	case "phone":
		for _, at := range phoneRe.FindAllStringIndex(text, -1) {
			// Part of an address, a DOI or a code is not a phone number.
			if before, _ := utf8.DecodeLastRuneInString(text[:at[0]]); before == '/' || unicode.IsLetter(before) || unicode.IsDigit(before) {
				continue
			}
			if after, _ := utf8.DecodeRuneInString(text[at[1]:]); after == '/' || unicode.IsLetter(after) || unicode.IsDigit(after) {
				continue
			}
			found = append(found, text[at[0]:at[1]])
		}
	case "domain":
		// A company's own mail address names its domain too.
		found = append(webAddrRe.FindAllString(text, -1), emailRe.FindAllString(text, -1)...)
		for i, f := range found {
			if _, host, ok := strings.Cut(f, "@"); ok {
				found[i] = host
			}
		}
	case "doi":
		found = doiRe.FindAllString(text, -1)
	}
	var out []string
	for _, f := range found {
		if k := KeyValue(keyType, f); k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// setSubject finds what the document is about, and removes an email or phone
// from everyone it was not written next to, the subject excepted.
func (c *checker) setSubject(reply modelReply) {
	want := c.schema.DocumentSubject
	if want != "" {
		if i, ok := c.find(reply.Subject, []string{want}); ok {
			c.out.Subject = i
		} else if only := c.onlyOfType(want); only >= 0 {
			c.out.Subject = only
		}
		if c.subject != nil { // a later window: the subject is already known
			c.out.Subject = -1
			for i, e := range c.out.Entities {
				if e.Type == want && sameCleanName(c.schema.EntityTypes[want].Kind, e.Name, c.subject.Name) {
					c.out.Subject = i
				}
			}
		}
	}
	for i := range c.out.Entities {
		if i != c.out.Subject {
			c.removeDistantContacts(i)
		}
	}
	if c.out.Subject >= 0 && c.subject == nil {
		c.addOnlyContacts(c.out.Subject)
	}
}

func (c *checker) onlyOfType(t string) int {
	found := -1
	for i, e := range c.out.Entities {
		if e.Type == t {
			if found >= 0 {
				return -1
			}
			found = i
		}
	}
	return found
}

// removeDistantContacts drops an email or phone that is not in a chunk that
// also names the entity: it likely belongs to someone else.
func (c *checker) removeDistantContacts(i int) {
	e := &c.out.Entities[i]
	for _, k := range []string{"email", "phone"} {
		value := KeyValue(k, e.Attrs[k])
		if value == "" {
			continue
		}
		if !c.writtenNextTo(*e, k, value) {
			delete(e.Attrs, k)
			c.drop(dropDetail)
		}
	}
}

// addOnlyContacts gives the subject the document's email or phone when the
// model left it out: the only one, next to the subject's name, and nobody else's.
func (c *checker) addOnlyContacts(i int) {
	e := &c.out.Entities[i]
	for _, k := range c.schema.EntityTypes[e.Type].Keys {
		if (k != "email" && k != "phone") || e.Attrs[k] != "" {
			continue
		}
		var all []string
		for _, p := range c.passages {
			for _, v := range keysIn(k, p.Text) {
				if !slices.Contains(all, v) {
					all = append(all, v)
				}
			}
		}
		if len(all) == 1 && c.writtenNextTo(*e, k, all[0]) && !c.belongsToAnother(i, k, all[0]) {
			if e.Attrs == nil {
				e.Attrs = map[string]string{}
			}
			e.Attrs[k] = all[0]
		}
	}
}

// writtenNextTo reports whether a passage naming the entity holds the value.
func (c *checker) writtenNextTo(e Entity, keyType, value string) bool {
	return slices.ContainsFunc(c.passages, func(p checkedPassage) bool {
		return slices.Contains(e.ChunkIDs, p.ChunkID) && slices.Contains(keysIn(keyType, p.Text), value)
	})
}

func (c *checker) belongsToAnother(i int, keyType, value string) bool {
	for j, e := range c.out.Entities {
		if j != i && KeyValue(keyType, e.Attrs[keyType]) == value {
			return true
		}
	}
	return false
}

func (c *checker) addFact(f replyFact) {
	r, ok := c.schema.RelationTypes[f.Type]
	if !ok {
		c.drop(dropUnknownType)
		return
	}
	fits := func(name string, types []string) bool {
		return c.listedAs(name, types) != "" || c.listedAs(name, c.schema.entityTypeIDs()) == ""
	}
	if !fits(f.From, r.From) || !fits(f.To, r.To) {
		if !fits(f.From, r.To) || !fits(f.To, r.From) {
			c.drop(dropUnknownLink)
			return
		}
		f.From, f.To = f.To, f.From // written the wrong way round
	}
	from, okFrom := c.find(f.From, r.From)
	to, okTo := c.find(f.To, r.To)
	if !okFrom || !okTo || from == to {
		c.drop(dropNoThing)
		return
	}

	p, at, length, ok := c.lineWords(int(f.Line))
	if !ok {
		c.drop(dropNoLine)
		return
	}
	evidence := p.words[at : at+length]
	hasFrom, hasTo := c.names(evidence, from), c.names(evidence, to)
	if !hasFrom && !hasTo {
		// The layout may put the name on the line above or below.
		if at, length, ok = c.widen(p, at, length, from, to); !ok {
			c.drop(dropLineUnrelated)
			return
		}
		evidence = p.words[at : at+length]
		hasFrom, hasTo = c.names(evidence, from), c.names(evidence, to)
	}
	confidence := confidenceOne
	if hasFrom && hasTo {
		confidence = confidenceBoth
	}

	near := c.nearby(p)
	fact := Fact{
		From: from, To: to, Type: f.Type, ChunkID: p.ChunkID, Page: p.Page, Confidence: confidence,
		Attrs: c.factDetails(f, r, near),
		Quote: clipQuote(plainText(p.Text[p.tokens[at].start:p.tokens[at+length-1].end])),
	}
	if r.Dates {
		fact.Dates, fact.Period = c.checkedDates(f, near)
	}
	c.out.Facts = append(c.out.Facts, fact)
}

// factDetails checks a connection's details. One that lists things is checked
// name by name, as the text may have other words between them.
func (c *checker) factDetails(f replyFact, r RelationType, text []string) map[string]string {
	plain, listed := maps.Clone(f.Attrs), map[string]string{}
	for detail := range r.Lists {
		var proven []string
		for _, name := range listParts(plain[detail]) {
			if containsText(text, wordsOf(name)) {
				proven = append(proven, name)
			}
		}
		if delete(plain, detail); len(proven) > 0 && slices.Contains(r.Attrs, detail) {
			listed[detail] = strings.Join(proven, ", ")
		}
	}
	out := c.checkedDetails(plain, r.Attrs, text)
	if out == nil && len(listed) > 0 {
		return listed
	}
	maps.Copy(out, listed)
	return out
}

// addListed adds the connections that a detail stands for, such as the skills
// in a project's technologies, also when the project itself was not kept.
func (c *checker) addListed(f replyFact) {
	lists := c.schema.RelationTypes[f.Type].Lists
	for _, detail := range sortedKeys(lists) {
		for _, name := range listParts(f.Attrs[detail]) {
			if _, ok := c.schema.RelationTypes[lists[detail]]; ok && len(c.chunksNaming(name)) > 0 {
				c.addFact(replyFact{From: f.From, Type: lists[detail], To: name, Line: f.Line})
			}
		}
	}
}

var listSepRe = regexp.MustCompile(`\s*[,;|•]\s*(?:and\s+)?|\s+(?:and|&)\s+`)

// listParts splits "Go, React and Kafka" into its names.
func listParts(s string) []string {
	return slices.DeleteFunc(listSepRe.Split(strings.TrimSpace(s), -1), func(p string) bool { return p == "" })
}

func clipQuote(s string) string {
	if r := []rune(s); len(r) > maxQuoteChars {
		return string(r[:maxQuoteChars]) + "…"
	}
	return s
}

// lineWords returns the passage of a numbered line and the line's words in it.
func (c *checker) lineWords(no int) (p checkedPassage, start, length int, ok bool) {
	if no < 1 || no > len(c.lines) {
		return p, 0, 0, false
	}
	l := c.lines[no-1]
	p = c.passages[l.passage]
	for i, t := range p.tokens {
		switch {
		case t.start >= l.end:
			return p, start, length, length > 0
		case t.start < l.start:
			start = i + 1
		default:
			length++
		}
	}
	return p, start, length, length > 0
}

// names reports whether the words name the entity, by its full name, its
// cleaned name or acronym, or for a person by one of their names.
func (c *checker) names(words []string, entity int) bool {
	e := c.out.Entities[entity]
	full := wordsOf(e.Name)
	if containsText(words, full) {
		return true
	}
	switch kind := c.schema.EntityTypes[e.Type].Kind; kind {
	case KindPerson:
		return slices.ContainsFunc(full, func(w string) bool {
			return len([]rune(w)) >= 3 && !titleWords[w] && slices.Contains(words, w)
		})
	case KindOrganization:
		forms := NameForms(kind, e.Name)
		for _, name := range append(slices.Clone(forms.Names), forms.hints()...) {
			if findWords(words, strings.Fields(name)) >= 0 {
				return true
			}
		}
	}
	return false
}

// widen extends a line that names neither side to the nearest name of one of
// them in the same passage, the less common side (to) first.
func (c *checker) widen(p checkedPassage, at, length, from, to int) (int, int, bool) {
	for _, entity := range []int{to, from} {
		name := wordsOf(c.out.Entities[entity].Name)
		if len(name) == 0 {
			continue
		}
		best, bestGap := -1, quoteReach+1
		for i := 0; i+len(name) <= len(p.words); i++ {
			if !slices.Equal(p.words[i:i+len(name)], name) {
				continue
			}
			gap := max(at-(i+len(name)), i-(at+length), 0)
			if gap < bestGap {
				best, bestGap = i, gap
			}
		}
		if best >= 0 {
			start, end := min(at, best), max(at+length, best+len(name))
			return start, end - start, true
		}
	}
	return 0, 0, false
}

// nearby returns the words of a passage and the ones next to it, as
// details or dates may be cut off into the neighbour.
func (c *checker) nearby(p checkedPassage) []string {
	i := p.No - 1
	var out []string
	for j := max(0, i-1); j <= min(len(c.passages)-1, i+1); j++ {
		out = append(out, c.passages[j].words...)
	}
	return out
}

var yearRe = regexp.MustCompile(`(?:19|20)\d\d`)

// checkedDates returns the dates when the text has them, and the period the
// model read from them when its years are in those dates.
func (c *checker) checkedDates(f replyFact, text []string) (string, Period) {
	dates := strings.Join(strings.Fields(f.Dates), " ")
	if dates == "" {
		return "", Period{}
	}
	if len(dates) > maxDetailChars || !datesInText(dates, text) {
		c.drop(dropDates)
		return "", Period{}
	}
	p := newPeriod(f.Start, f.End)
	for _, year := range yearRe.FindAllString(p.Start+" "+p.End, -1) {
		if !strings.Contains(dates, year) && !slices.Contains(wordsOf(dates), year[2:]) { // "Jan '20"
			c.drop(dropDates)
			return dates, Period{}
		}
	}
	if !p.valid() {
		c.drop(dropDates)
		return dates, Period{}
	}
	return dates, p
}

// datesInText reports whether every year of the dates is in the text, or
// without a year the words.
func datesInText(dates string, text []string) bool {
	years := yearRe.FindAllString(dates, -1)
	if len(years) == 0 {
		return containsText(text, wordsOf(dates))
	}
	joined := strings.Join(text, " ")
	return !slices.ContainsFunc(years, func(y string) bool { return !strings.Contains(joined, y) })
}

// Combine joins the results of a document's windows: each thing once, each
// connection once per period.
func Combine(s Schema, parts []Extraction) Extraction {
	out := Extraction{Subject: -1, Dropped: map[string]int{}}
	known := map[string]int{} // type, form of name -> index
	for _, part := range parts {
		place := make([]int, len(part.Entities))
		for i, e := range part.Entities {
			place[i] = out.addEntity(s, known, e, place[:i])
		}
		if out.Subject < 0 && part.Subject >= 0 && part.Subject < len(place) {
			out.Subject = place[part.Subject]
		}
		for _, f := range part.Facts {
			f.From, f.To = place[f.From], place[f.To]
			if f.From != f.To {
				out.addFact(f)
			}
		}
		for reason, n := range part.Dropped {
			out.Dropped[reason] += n
		}
	}
	return out
}

// addEntity returns the place of a thing, adding it when it is new. mine are
// the places of the other things in the same reply.
func (e *Extraction) addEntity(s Schema, known map[string]int, add Entity, mine []int) int {
	forms := s.EntityTypes[add.Type].nameForms(add.Name)
	keys := make([]string, 0, len(forms.Names)+len(forms.Acronyms))
	for _, name := range append(slices.Clone(forms.Names), forms.Acronyms...) {
		keys = append(keys, add.Type+"\x00"+name)
	}
	at := -1
	for _, k := range keys {
		if i, ok := known[k]; ok {
			at = i
			break
		}
	}
	// Two people of one name, each with an own email, are two.
	if at >= 0 && slices.Contains(mine, at) && otherPerson(s.EntityTypes[add.Type], e.Entities[at], add) {
		at = -1
	}
	if at < 0 {
		at = len(e.Entities)
		e.Entities = append(e.Entities, Entity{Type: add.Type, Name: add.Name})
	}
	have := &e.Entities[at]
	for _, id := range add.ChunkIDs {
		if !slices.Contains(have.ChunkIDs, id) {
			have.ChunkIDs = append(have.ChunkIDs, id)
		}
	}
	for name, value := range add.Attrs {
		if have.Attrs == nil {
			have.Attrs = map[string]string{}
		}
		if have.Attrs[name] == "" {
			have.Attrs[name] = value
		}
	}
	for _, k := range keys {
		if _, ok := known[k]; !ok {
			known[k] = at
		}
	}
	return at
}

func otherPerson(t EntityType, a, b Entity) bool {
	return t.Kind == KindPerson && slices.ContainsFunc(t.Keys, func(k string) bool {
		x, y := KeyValue(k, a.Attrs[k]), KeyValue(k, b.Attrs[k])
		return x != "" && y != "" && x != y
	})
}

// addFact adds a connection unless the same one is there. Two different
// periods are two facts; a mention without dates adds nothing to a dated one.
func (e *Extraction) addFact(add Fact) {
	for i, f := range e.Facts {
		if f.From != add.From || f.To != add.To || f.Type != add.Type {
			continue
		}
		if f.Dates != "" && add.Dates != "" && !samePeriod(f, add) {
			continue
		}
		if (f.Dates == "" && add.Dates != "") || (f.Dates == "") == (add.Dates == "") && add.Confidence > f.Confidence {
			e.Facts[i] = add
		}
		return
	}
	e.Facts = append(e.Facts, add)
}

func samePeriod(a, b Fact) bool {
	if a.Period != (Period{}) && b.Period != (Period{}) {
		return a.Period.same(b.Period)
	}
	return slices.Equal(wordsOf(a.Dates), wordsOf(b.Dates))
}
