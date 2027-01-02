package graph

import "context"

// Index is the graph database: a copy of what Postgres holds, for following
// connections. Losing it loses nothing; it is filled again.
type Index interface {
	// ReplaceDocument writes a document in place of its earlier version.
	ReplaceDocument(ctx context.Context, d IndexDocument) error
	RemoveDocument(ctx context.Context, documentID string) error
	// Clear removes everything this package wrote.
	Clear(ctx context.Context) error
	// Prepare checks the connection and creates what the writes need.
	Prepare(ctx context.Context) error
}

// IndexDocument is a document as the graph database stores it.
type IndexDocument struct {
	ID        string
	SectionID string
	Title     string
	Entities  []IndexEntity
	Facts     []IndexFact
}

type IndexEntity struct {
	ID    string `db:"id"`
	Scope string `db:"scope"`
	Kind  string `db:"kind"`
	Name  string `db:"name"`
}

// IndexFact is one connection. From and To are dates (2020-01-01) or "".
type IndexFact struct {
	ID         string  `db:"id"`
	Subject    string  `db:"subject"`
	Object     string  `db:"object"`
	Type       string  `db:"type"`
	From       string  `db:"valid_from"`
	To         string  `db:"valid_to"`
	Ongoing    bool    `db:"ongoing"`
	Confidence float64 `db:"confidence"`
}

// Finder follows connections in the graph database. Each question may use
// only the connections of the given sections.
type Finder interface {
	// Find returns things of a kind that meet the conditions, those that meet
	// the most first.
	Find(ctx context.Context, kind Kind, conditions []FindCondition, sections []string) ([]Match, error)
	// Together returns who has the same thing at the other end of a connection,
	// if asked only at the same time, the longest first. Without an id it
	// returns every such pair.
	Together(ctx context.Context, id, connection string, sameTime bool, sections []string) ([]Match, error)
	// Similar returns things of the same kind that share the most; what few
	// share counts more.
	Similar(ctx context.Context, id string, sections []string) ([]Match, error)
	// Paths returns the shortest ways from one thing to another as the facts
	// along them.
	Paths(ctx context.Context, from, to string, sections []string) ([][]string, error)
}

// FindCondition is met by a thing connected to one of the entities.
type FindCondition struct {
	Connection string // "" for any
	Inverse    bool   // the entity is the one the connection starts from
	Ongoing    bool   // only what still goes on
	Entities   []string
}

// Match is a thing that was found and the facts that show why.
type Match struct {
	ID   string
	With string // the other one of a pair, for Together
	Hits []Hit
}

// Hit is one reason: the condition that is met, or the thing that is shared.
type Hit struct {
	Condition int // place in the conditions, for Find
	Shared    string
	Facts     []string
}
