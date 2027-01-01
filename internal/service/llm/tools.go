package llm

import (
	"encoding/json"
	"errors"
	"net/http"

	openai "github.com/sashabaranov/go-openai"
)

// Tool is a function the model may call while it writes a reply. Pass tools
// in Options.Tools of ChatStream; Chat ignores them.
type Tool struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON Schema of the arguments
}

// ToolCall is one call the model makes. The caller runs it and sends the
// result as a Message with Role "tool" and the call's ID.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON, as the model wrote it
}

// ToolChoice says whether the model may call the tools it is given.
type ToolChoice string

const (
	ToolChoiceAuto ToolChoice = "" // the model decides
	ToolChoiceNone ToolChoice = "none"
)

// toolClient is a Client that passes Options.Tools to its models.
type toolClient interface{ SupportsTools() bool }

// SupportsTools reports whether c passes tools to its models. Single models
// may still refuse them: see Refused.
func SupportsTools(c Client) bool {
	t, ok := c.(toolClient)
	return ok && t.SupportsTools()
}

// StatusError is an error reply of a provider called over plain HTTP.
type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string { return e.Message }

// Refused reports whether the provider rejected the request itself, as it
// does for a model without tool support, and not the key or the quota.
func Refused(err error) bool {
	status := 0
	var apiErr *openai.APIError
	var reqErr *openai.RequestError
	var statusErr *StatusError
	var geminiErr *GeminiError
	switch {
	case errors.As(err, &apiErr):
		status = apiErr.HTTPStatusCode
	case errors.As(err, &reqErr):
		status = reqErr.HTTPStatusCode
	case errors.As(err, &statusErr):
		status = statusErr.Status
	case errors.As(err, &geminiErr) && !geminiErr.KeyRejected:
		status = geminiErr.HTTPStatus
	}
	return status == http.StatusBadRequest || status == http.StatusNotFound || status == http.StatusUnprocessableEntity
}
