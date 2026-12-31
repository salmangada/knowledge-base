package models

import "time"

type MessageRole string

const (
	RoleUser      MessageRole = "user"
	RoleAssistant MessageRole = "assistant"
)

// MessageStatus is how a message ended. Stopped and failed answers keep the
// text written until then, which may be empty.
type MessageStatus string

const (
	MessageComplete MessageStatus = "complete"
	MessageStopped  MessageStatus = "stopped" // the user stopped it or left
	MessageFailed   MessageStatus = "failed"
)

type Message struct {
	ID         string        `db:"id" json:"id"`
	SessionID  string        `db:"session_id" json:"session_id"`
	Role       MessageRole   `db:"role" json:"role"`
	Content    string        `db:"content" json:"content"`
	References string        `db:"references" json:"references"`
	Status     MessageStatus `db:"status" json:"status"`
	CreatedAt  time.Time     `db:"created_at" json:"created_at"`
	// ReplyTo is the question an answer belongs to; "" when not known.
	ReplyTo string `db:"reply_to" json:"-"`
	Rating  Rating `db:"rating" json:"rating,omitempty"`
}
