package models

import "time"

type MessageRole string

const (
	RoleUser      MessageRole = "user"
	RoleAssistant MessageRole = "assistant"
)

type Message struct {
	ID         string      `db:"id" json:"id"`
	SessionID  string      `db:"session_id" json:"session_id"`
	Role       MessageRole `db:"role" json:"role"`
	Content    string      `db:"content" json:"content"`
	References string      `db:"references" json:"references"`
	CreatedAt  time.Time   `db:"created_at" json:"created_at"`
}
