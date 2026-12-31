package models

import (
	"time"

	"github.com/lib/pq"
)

// Rating is a user's verdict on an answer; "" means none.
type Rating string

const (
	RatingUp   Rating = "up"
	RatingDown Rating = "down"
)

// Feedback is a rating with a copy of the turn it is about.
type Feedback struct {
	MessageID        string         `db:"message_id" json:"message_id"`
	Rating           Rating         `db:"rating" json:"rating"`
	Reason           string         `db:"reason" json:"reason"`
	Question         string         `db:"question" json:"question"`
	Answer           string         `db:"answer" json:"answer"`
	KnowledgeBaseIDs pq.StringArray `db:"knowledge_base_ids" json:"knowledge_base_ids"`
	UpdatedAt        time.Time      `db:"updated_at" json:"updated_at"`
}

// GoldenQuestion is one of a user's own evaluation questions. Evidence is text
// a right passage contains; any one of them is enough.
type GoldenQuestion struct {
	ID               string         `db:"id" json:"id"`
	UserID           string         `db:"user_id" json:"-"`
	Query            string         `db:"query" json:"query"`
	KnowledgeBaseIDs pq.StringArray `db:"knowledge_base_ids" json:"knowledge_base_ids"`
	Evidence         pq.StringArray `db:"evidence" json:"evidence"`
	CreatedAt        time.Time      `db:"created_at" json:"created_at"`
}
