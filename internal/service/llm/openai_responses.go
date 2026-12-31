package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// OpenAI's Responses API (POST {base}/responses), used for requests with
// tools. Nothing is stored at OpenAI: the whole conversation is sent each time.

type responsesRequest struct {
	Model           string            `json:"model"`
	Input           []json.RawMessage `json:"input"`
	Tools           []responsesTool   `json:"tools"`
	ToolChoice      string            `json:"tool_choice,omitempty"`
	Temperature     float64           `json:"temperature,omitempty"`
	MaxOutputTokens int               `json:"max_output_tokens,omitempty"`
	Include         []string          `json:"include,omitempty"`
	Stream          bool              `json:"stream"`
	Store           bool              `json:"store"`
}

type responsesTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// responsesItem holds the fields used here of one input or output item: a
// message, a function call or a call's result.
type responsesItem struct {
	Type      string  `json:"type,omitempty"`
	Role      string  `json:"role,omitempty"`
	Content   string  `json:"content,omitempty"`
	CallID    string  `json:"call_id,omitempty"`
	Name      string  `json:"name,omitempty"`
	Arguments string  `json:"arguments,omitempty"`
	Output    *string `json:"output,omitempty"`
}

type responsesEvent struct {
	Type        string          `json:"type"`
	OutputIndex int             `json:"output_index"`
	Delta       string          `json:"delta"`
	Item        json.RawMessage `json:"item"`
	Message     string          `json:"message"` // of an "error" event
	Error       struct {
		Message string `json:"message"`
	} `json:"error"`
	Response struct {
		Output []json.RawMessage `json:"output"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
		IncompleteDetails struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
	} `json:"response"`
}

func buildResponsesRequest(model string, messages []Message, opts Options) (responsesRequest, error) {
	req := responsesRequest{Model: model, ToolChoice: string(opts.ToolChoice), Stream: true}
	if reasoningModel(model) {
		// The reasoning comes back encrypted and is sent again with the results.
		req.Include = []string{"reasoning.encrypted_content"}
		if opts.MaxTokens > 0 {
			req.MaxOutputTokens = reasoningBudget(opts.MaxTokens)
		}
	} else {
		req.Temperature, req.MaxOutputTokens = opts.Temperature, opts.MaxTokens
	}
	for _, t := range opts.Tools {
		req.Tools = append(req.Tools, responsesTool{Type: "function", Name: t.Name, Description: t.Description, Parameters: t.Parameters})
	}
	for _, m := range messages {
		items, err := responsesInput(m)
		if err != nil {
			return req, err
		}
		req.Input = append(req.Input, items...)
	}
	return req, nil
}

// responsesInput is m as input items. A reply with calls goes back as the
// items it came in (ProviderData), reasoning included.
func responsesInput(m Message) ([]json.RawMessage, error) {
	if len(m.ToolCalls) > 0 && len(m.ProviderData) > 0 {
		var items []json.RawMessage
		err := json.Unmarshal(m.ProviderData, &items)
		return items, err
	}
	var items []responsesItem
	if m.Role == "tool" {
		items = append(items, responsesItem{Type: "function_call_output", CallID: m.ToolCallID, Output: &m.Content})
	} else if m.Content != "" {
		items = append(items, responsesItem{Role: m.Role, Content: m.Content})
	}
	for _, c := range m.ToolCalls {
		items = append(items, responsesItem{Type: "function_call", CallID: c.ID, Name: c.Name, Arguments: c.Arguments})
	}
	out := make([]json.RawMessage, len(items))
	for i, item := range items {
		data, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		out[i] = data
	}
	return out, nil
}

func (c *OpenAIClient) streamResponses(ctx context.Context, model string, messages []Message, opts Options) (<-chan StreamChunk, error) {
	body, err := buildResponsesRequest(model, messages, opts)
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("openai: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/responses", bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai stream failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, fmt.Errorf("openai stream failed: %w", responsesStatusError(resp))
	}

	ch := make(chan StreamChunk, 64)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		send := func(chunk StreamChunk) bool {
			select {
			case ch <- chunk:
				return true
			case <-ctx.Done():
				return false
			}
		}
		if err := readResponses(resp.Body, send); err != nil {
			send(StreamChunk{Error: fmt.Errorf("openai stream: %w", err), Done: true})
		}
	}()
	return ch, nil
}

// readResponses reads a reply's events and sends its text as it comes, then
// its calls. It stops without an error when send returns false.
func readResponses(body io.Reader, send func(StreamChunk) bool) error {
	var items []json.RawMessage
	commentary := map[int]bool{} // messages that are not part of the answer
	wrote := false
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024) // the last event repeats the whole reply
	for scanner.Scan() {
		payload, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		var e responsesEvent
		if json.Unmarshal([]byte(payload), &e) != nil {
			continue
		}
		switch e.Type {
		case "response.output_item.added":
			var item struct {
				Phase string `json:"phase"`
			}
			_ = json.Unmarshal(e.Item, &item)
			commentary[e.OutputIndex] = item.Phase == "commentary"
		case "response.output_text.delta", "response.refusal.delta":
			if e.Delta == "" || commentary[e.OutputIndex] {
				continue
			}
			wrote = true
			if !send(StreamChunk{Content: e.Delta}) {
				return nil
			}
		case "response.output_item.done":
			items = append(items, e.Item)
		case "response.completed", "response.incomplete":
			if len(e.Response.Output) > 0 {
				items = e.Response.Output
			}
			calls := responsesCalls(items)
			if e.Type == "response.incomplete" {
				if !wrote {
					return fmt.Errorf("the reply ended before any answer (%s)", e.Response.IncompleteDetails.Reason)
				}
				calls = nil // the last one may be cut off
			}
			if len(calls) > 0 {
				data, err := json.Marshal(items)
				if err != nil {
					return err
				}
				if !send(StreamChunk{ToolCalls: calls, ProviderData: data}) {
					return nil
				}
			}
			send(StreamChunk{Done: true})
			return nil
		case "response.failed":
			return errors.New(e.Response.Error.Message)
		case "error":
			return errors.New(e.Message + e.Error.Message) // one of the two is set
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("the reply ended early")
}

// responsesCalls returns the function calls among a reply's items.
func responsesCalls(items []json.RawMessage) []ToolCall {
	var calls []ToolCall
	for _, raw := range items {
		var kind struct {
			Type string `json:"type"`
		}
		var item responsesItem
		if json.Unmarshal(raw, &kind) != nil || kind.Type != "function_call" || json.Unmarshal(raw, &item) != nil {
			continue
		}
		calls = append(calls, ToolCall{ID: item.CallID, Name: item.Name, Arguments: item.Arguments})
	}
	return calls
}

// responsesStatusError reads an error reply, worded as the chat API's errors.
func responsesStatusError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(data, &body)
	return &StatusError{
		Status:  resp.StatusCode,
		Message: fmt.Sprintf("error, status code: %d, status: %s, message: %s", resp.StatusCode, resp.Status, body.Error.Message),
	}
}
