package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	openai "github.com/sashabaranov/go-openai"
)

type OpenAIClient struct {
	client       *openai.Client
	apiKey       string
	baseURL      string
	defaultModel string
	// officialAPI is OpenAI itself, not a compatible server. Requests with
	// tools go to its Responses API, and replies can follow a JSON schema.
	officialAPI bool
	// sendReasoning gives every earlier assistant message its reasoning when
	// tools are sent, which DeepSeek requires.
	sendReasoning bool
}

func NewOpenAIClient(apiKey, baseURL string) *OpenAIClient {
	return NewOpenAIClientWithModel(apiKey, baseURL, "gpt-4o-mini")
}

func NewOpenAIClientWithModel(apiKey, baseURL, defaultModel string) *OpenAIClient {
	config := openai.DefaultConfig(apiKey)
	if baseURL != "" {
		config.BaseURL = baseURL
	}
	return &OpenAIClient{
		client:       openai.NewClientWithConfig(config),
		apiKey:       apiKey,
		baseURL:      strings.TrimRight(config.BaseURL, "/"),
		defaultModel: defaultModel,
		officialAPI:  isOpenAIServer(config.BaseURL),
	}
}

func isOpenAIServer(baseURL string) bool {
	u, err := url.Parse(baseURL)
	return err == nil && (u.Hostname() == "api.openai.com" || strings.HasSuffix(u.Hostname(), ".api.openai.com"))
}

func (c *OpenAIClient) Provider() Provider {
	return ProviderOpenAI
}

func (c *OpenAIClient) SupportsTools() bool { return true }

func (c *OpenAIClient) modelFor(opts Options) string {
	for _, model := range []string{opts.Model, c.defaultModel} {
		if model != "" {
			return model
		}
	}
	return "gpt-4o-mini"
}

func (c *OpenAIClient) Chat(ctx context.Context, messages []Message, opts Options) (string, error) {
	req := buildChatRequest(c.modelFor(opts), messages, opts, false)
	if opts.JSONSchema != nil && c.officialAPI {
		req.ResponseFormat = &openai.ChatCompletionResponseFormat{
			Type: openai.ChatCompletionResponseFormatTypeJSONSchema,
			JSONSchema: &openai.ChatCompletionResponseFormatJSONSchema{
				Name: opts.JSONSchema.Name, Schema: opts.JSONSchema.Schema, Strict: true,
			},
		}
	}

	resp, err := c.client.CreateChatCompletion(ctx, req)
	if err != nil {
		return "", fmt.Errorf("openai chat failed: %w", err)
	}

	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("openai returned no choices")
	}

	return resp.Choices[0].Message.Content, nil
}

func (c *OpenAIClient) ChatStream(ctx context.Context, messages []Message, opts Options) (<-chan StreamChunk, error) {
	model := c.modelFor(opts)
	if len(opts.Tools) > 0 && c.officialAPI {
		return c.streamResponses(ctx, model, messages, opts)
	}
	req := buildChatRequest(model, messages, opts, true)
	if len(opts.Tools) > 0 {
		addTools(&req, messages, opts, c.sendReasoning)
	}

	stream, err := c.client.CreateChatCompletionStream(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("openai stream failed: %w", err)
	}

	ch := make(chan StreamChunk, 64)
	go func() {
		defer close(ch)
		defer stream.Close()

		var calls []ToolCall
		var reasoning strings.Builder
		for {
			resp, err := stream.Recv()
			if err == io.EOF {
				if len(calls) > 0 {
					data, _ := json.Marshal(reasoning.String())
					ch <- StreamChunk{ToolCalls: calls, ProviderData: data}
				}
				ch <- StreamChunk{Done: true}
				return
			}
			if err != nil {
				ch <- StreamChunk{Error: err, Done: true}
				return
			}
			if len(resp.Choices) > 0 {
				delta := resp.Choices[0].Delta
				calls = addToolCalls(calls, delta.ToolCalls)
				reasoning.WriteString(delta.ReasoningContent)
				if delta.Content != "" {
					ch <- StreamChunk{Content: delta.Content}
				}
			}
		}
	}()

	return ch, nil
}

// addToolCalls adds the parts of a streamed chunk to the calls so far: the
// first part of a call names it, later ones continue its arguments.
func addToolCalls(calls []ToolCall, parts []openai.ToolCall) []ToolCall {
	for _, p := range parts {
		i := len(calls) - 1
		if p.Index != nil {
			i = *p.Index
		} else if p.ID != "" {
			i = len(calls)
		}
		if i < 0 || i >= len(calls) {
			i = len(calls)
			calls = append(calls, ToolCall{})
		}
		if p.ID != "" {
			calls[i].ID = p.ID
		}
		if p.Function.Name != "" {
			calls[i].Name = p.Function.Name
		}
		calls[i].Arguments += p.Function.Arguments
	}
	return calls
}

// addTools puts the tools, and the calls and results so far, in req.
func addTools(req *openai.ChatCompletionRequest, messages []Message, opts Options, sendReasoning bool) {
	for _, t := range opts.Tools {
		req.Tools = append(req.Tools, openai.Tool{
			Type:     openai.ToolTypeFunction,
			Function: &openai.FunctionDefinition{Name: t.Name, Description: t.Description, Parameters: t.Parameters},
		})
	}
	if opts.ToolChoice != ToolChoiceAuto {
		req.ToolChoice = string(opts.ToolChoice)
	}
	for i, m := range messages {
		msg := &req.Messages[i]
		msg.ToolCallID = m.ToolCallID
		for _, c := range m.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, openai.ToolCall{
				ID: c.ID, Type: openai.ToolTypeFunction,
				Function: openai.FunctionCall{Name: c.Name, Arguments: c.Arguments},
			})
		}
		_ = json.Unmarshal(m.ProviderData, &msg.ReasoningContent) // absent: none
		if sendReasoning && m.Role == openai.ChatMessageRoleAssistant {
			// The library leaves out empty fields, and DeepSeek wants both.
			if msg.ReasoningContent == "" {
				msg.ReasoningContent = " "
			}
			if msg.Content == "" {
				msg.Content = " "
			}
		}
	}
}

// reasoningModel reports whether OpenAI treats the model as a reasoning model
// (o1/o3/o4 and GPT-5 or later). Those reject max_tokens and any custom
// temperature.
func reasoningModel(model string) bool {
	for _, p := range []string{"o1", "o3", "o4", "gpt-5", "gpt-6"} {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

// minReasoningBudget is the smallest max_completion_tokens sent to a reasoning
// model. Its hidden reasoning counts toward that limit, so a limit sized for
// the visible answer alone (e.g. 1024) can be spent before any text appears.
const minReasoningBudget = 4096

// reasoningBudget is the limit sent for a visible answer of maxTokens.
func reasoningBudget(maxTokens int) int { return max(maxTokens*4, minReasoningBudget) }

func buildChatRequest(model string, messages []Message, opts Options, stream bool) openai.ChatCompletionRequest {
	msgs := make([]openai.ChatCompletionMessage, 0, len(messages))
	for _, m := range messages {
		msgs = append(msgs, openai.ChatCompletionMessage{Role: m.Role, Content: m.Content})
	}
	req := openai.ChatCompletionRequest{Model: model, Messages: msgs, Stream: stream}

	if reasoningModel(model) {
		// Temperature is fixed at 1 for these models; leave it unset.
		if opts.MaxTokens > 0 {
			req.MaxCompletionTokens = reasoningBudget(opts.MaxTokens)
		}
		return req
	}
	if opts.Temperature > 0 {
		req.Temperature = float32(opts.Temperature)
	}
	if opts.MaxTokens > 0 {
		req.MaxTokens = opts.MaxTokens
	}
	return req
}
