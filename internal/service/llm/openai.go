package llm

import (
	"context"
	"fmt"
	"io"
	"strings"

	openai "github.com/sashabaranov/go-openai"
)

type OpenAIClient struct {
	client       *openai.Client
	baseURL      string
	defaultModel string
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
		baseURL:      baseURL,
		defaultModel: defaultModel,
	}
}

func (c *OpenAIClient) Provider() Provider {
	return ProviderOpenAI
}

func (c *OpenAIClient) Chat(ctx context.Context, messages []Message, opts Options) (string, error) {
	model := opts.Model
	if model == "" {
		model = c.defaultModel
		if model == "" {
			model = "gpt-4o-mini"
		}
	}

	req := buildChatRequest(model, messages, opts, false)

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
	model := opts.Model
	if model == "" {
		model = c.defaultModel
		if model == "" {
			model = "gpt-4o-mini"
		}
	}

	req := buildChatRequest(model, messages, opts, true)

	stream, err := c.client.CreateChatCompletionStream(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("openai stream failed: %w", err)
	}

	ch := make(chan StreamChunk, 64)
	go func() {
		defer close(ch)
		defer stream.Close()

		for {
			resp, err := stream.Recv()
			if err == io.EOF {
				ch <- StreamChunk{Done: true}
				return
			}
			if err != nil {
				ch <- StreamChunk{Error: err, Done: true}
				return
			}
			if len(resp.Choices) > 0 {
				delta := resp.Choices[0].Delta.Content
				if delta != "" {
					ch <- StreamChunk{Content: delta}
				}
			}
		}
	}()

	return ch, nil
}

// reasoningModel reports whether OpenAI treats the model as a reasoning model
// (o1/o3/o4 and the GPT-5 family). Those reject max_tokens and any custom
// temperature; the prefixes match go-openai's own validator.
func reasoningModel(model string) bool {
	for _, p := range []string{"o1", "o3", "o4", "gpt-5"} {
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

func buildChatRequest(model string, messages []Message, opts Options, stream bool) openai.ChatCompletionRequest {
	msgs := make([]openai.ChatCompletionMessage, 0, len(messages))
	for _, m := range messages {
		msgs = append(msgs, openai.ChatCompletionMessage{Role: m.Role, Content: m.Content})
	}
	req := openai.ChatCompletionRequest{Model: model, Messages: msgs, Stream: stream}

	if reasoningModel(model) {
		// Temperature is fixed at 1 for these models; leave it unset.
		if opts.MaxTokens > 0 {
			req.MaxCompletionTokens = max(opts.MaxTokens*4, minReasoningBudget)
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
