package llm

import (
	"context"
	"encoding/json"
)

type clientsContextKey struct{}

// WithClients attaches a set of provider clients to the context so downstream
// services can use the user's own API keys. The server-level clients hold only
// the server's Ollama; no paid key comes from the environment.
func WithClients(ctx context.Context, clients map[Provider]Client) context.Context {
	if len(clients) == 0 {
		return ctx
	}
	return context.WithValue(ctx, clientsContextKey{}, clients)
}

type preferencesContextKey struct{}

// Preferences are a user's saved model choices, applied when a request does
// not name a provider or model itself.
type Preferences struct {
	DefaultProvider string            // "" or "auto" means use the fallback order
	DefaultModel    string            // model for DefaultProvider
	Models          map[string]string // per-provider model overrides
}

// WithPreferences attaches the user's model preferences to the context.
func WithPreferences(ctx context.Context, p Preferences) context.Context {
	return context.WithValue(ctx, preferencesContextKey{}, p)
}

// PreferencesFromContext returns the preferences attached via WithPreferences.
func PreferencesFromContext(ctx context.Context) (Preferences, bool) {
	p, ok := ctx.Value(preferencesContextKey{}).(Preferences)
	return p, ok
}

// ClientsFromContext returns the per-request clients attached via WithClients.
func ClientsFromContext(ctx context.Context) map[Provider]Client {
	if clients, ok := ctx.Value(clientsContextKey{}).(map[Provider]Client); ok {
		return clients
	}
	return nil
}

// Provider identifies which LLM backend to use.
type Provider string

const (
	ProviderOpenAI   Provider = "openai"
	ProviderClaude   Provider = "claude"
	ProviderOllama   Provider = "ollama"
	ProviderDeepSeek Provider = "deepseek"
	ProviderGemini   Provider = "gemini"
)

// Message represents a single message in a conversation.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`   // calls an assistant message made
	ToolCallID string     `json:"tool_call_id,omitempty"` // the call a "tool" message answers
	// ProviderData is what came with ToolCalls and the provider needs back,
	// such as its reasoning. Send it unchanged to the same provider.
	ProviderData json.RawMessage `json:"-"`
}

// Options configures a chat completion request.
type Options struct {
	Model       string  `json:"model,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
	NumCtx      int     `json:"num_ctx,omitempty"` // context window; honoured by Ollama only

	// JSONSchema asks for a reply of this shape. Chat only, sent by OpenAI,
	// Gemini and Ollama; the prompt must still describe the shape for the others.
	JSONSchema *JSONSchema `json:"-"`

	Tools      []Tool     `json:"-"` // ChatStream only, for clients that SupportsTools
	ToolChoice ToolChoice `json:"-"`
}

// JSONSchema is the shape of a JSON reply. Every property must be required and
// no others allowed, which OpenAI's strict mode needs.
type JSONSchema struct {
	Name   string
	Schema json.RawMessage
}

// StreamChunk represents a single chunk from a streaming response.
type StreamChunk struct {
	Content string
	// ToolCalls holds all calls of the reply, complete, in one chunk at its
	// end; ProviderData goes back with them (Message.ProviderData).
	ToolCalls    []ToolCall
	ProviderData json.RawMessage
	Done         bool
	Error        error
}

// Client is the interface all LLM providers implement.
type Client interface {
	Chat(ctx context.Context, messages []Message, opts Options) (string, error)
	ChatStream(ctx context.Context, messages []Message, opts Options) (<-chan StreamChunk, error)
	Provider() Provider
}

// DefaultFallbackOrder is the order in which providers are tried when no specific provider is requested.
var DefaultFallbackOrder = []Provider{ProviderOpenAI, ProviderClaude, ProviderGemini, ProviderDeepSeek, ProviderOllama}

// Resolve picks a client from the map. If provider is specified and found, it's returned.
// Otherwise, falls back through DefaultFallbackOrder.
func Resolve(clients map[Provider]Client, provider string) Client {
	if provider != "" {
		if client, ok := clients[Provider(provider)]; ok {
			return Traced(client)
		}
	}
	for _, p := range DefaultFallbackOrder {
		if client, ok := clients[p]; ok {
			return Traced(client)
		}
	}
	return nil
}

// ResolveContext resolves a client using per-request overrides first, then the
// supplied base clients, and finally the default fallback order.
func ResolveContext(ctx context.Context, base map[Provider]Client, provider string) Client {
	overrides := ClientsFromContext(ctx)

	if provider != "" {
		if overrides != nil {
			if client, ok := overrides[Provider(provider)]; ok {
				return Traced(client)
			}
		}
		if client, ok := base[Provider(provider)]; ok {
			return Traced(client)
		}
		return nil
	}

	for _, p := range DefaultFallbackOrder {
		if overrides != nil {
			if client, ok := overrides[p]; ok {
				return Traced(client)
			}
		}
		if client, ok := base[p]; ok {
			return Traced(client)
		}
	}
	return nil
}

// ResolvePersonal picks a client using only the user's own clients from the
// context; server-level clients are never considered. Only providers listed in
// personal are eligible. A named provider that is not personal yields nil
// rather than being swapped for another. With no provider (or "auto") the
// preferences' default provider is tried, then DefaultFallbackOrder.
func ResolvePersonal(ctx context.Context, personal []string, provider string) (Client, Provider) {
	clients := ClientsFromContext(ctx)
	isPersonal := func(name string) bool {
		for _, p := range personal {
			if p == name {
				return true
			}
		}
		return false
	}
	pick := func(name string) (Client, Provider) {
		if !isPersonal(name) {
			return nil, ""
		}
		if c, ok := clients[Provider(name)]; ok {
			return Traced(c), Provider(name)
		}
		return nil, ""
	}

	if provider != "" && provider != "auto" {
		return pick(provider)
	}
	if prefs, ok := PreferencesFromContext(ctx); ok && prefs.DefaultProvider != "" && prefs.DefaultProvider != "auto" {
		if c, p := pick(prefs.DefaultProvider); c != nil {
			return c, p
		}
	}
	for _, p := range DefaultFallbackOrder {
		if c, got := pick(string(p)); c != nil {
			return c, got
		}
	}
	return nil, ""
}
