package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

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
	// ToolCalls is empty for an answer without calls and nil when not known.
	ToolCalls ToolCalls `db:"tool_calls" json:"tool_calls"`
}

// ToolCall is one use of a tool while an answer was written.
type ToolCall struct {
	Tool  string `json:"tool"`
	Input string `json:"input"` // what it was asked, readable for the user
}

// ToolCalls is stored as a JSON array, nil as NULL.
type ToolCalls []ToolCall

// Inputs lists what the tools were asked, joined by "; ".
func (c ToolCalls) Inputs() string {
	inputs := make([]string, len(c))
	for i, call := range c {
		inputs[i] = call.Input
	}
	return strings.Join(inputs, "; ")
}

func (c ToolCalls) Value() (driver.Value, error) {
	if c == nil {
		return nil, nil
	}
	data, err := json.Marshal([]ToolCall(c))
	return string(data), err
}

func (c *ToolCalls) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*c = nil
		return nil
	case []byte:
		return json.Unmarshal(v, c)
	default:
		return fmt.Errorf("tool calls: cannot read %T", src)
	}
}
