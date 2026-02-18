package llm

import (
	"context"
)

// Provider identifies which LLM backend to use.
type Provider string

const (
	ProviderOpenAI Provider = "openai"
	ProviderClaude Provider = "claude"
	ProviderOllama Provider = "ollama"
)

// Message represents a single message in a conversation.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Options configures a chat completion request.
type Options struct {
	Model       string  `json:"model,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
}

// StreamChunk represents a single chunk from a streaming response.
type StreamChunk struct {
	Content string
	Done    bool
	Error   error
}

// Client is the interface all LLM providers implement.
type Client interface {
	Chat(ctx context.Context, messages []Message, opts Options) (string, error)
	ChatStream(ctx context.Context, messages []Message, opts Options) (<-chan StreamChunk, error)
	Provider() Provider
}

// DefaultFallbackOrder is the order in which providers are tried when no specific provider is requested.
var DefaultFallbackOrder = []Provider{ProviderOpenAI, ProviderClaude, ProviderOllama}

// Resolve picks a client from the map. If provider is specified and found, it's returned.
// Otherwise, falls back through DefaultFallbackOrder.
func Resolve(clients map[Provider]Client, provider string) Client {
	if provider != "" {
		if client, ok := clients[Provider(provider)]; ok {
			return client
		}
	}
	for _, p := range DefaultFallbackOrder {
		if client, ok := clients[p]; ok {
			return client
		}
	}
	return nil
}
