package llm

// DeepSeekClient is an OpenAI-compatible client pointed at the DeepSeek API.
// DeepSeek exposes the OpenAI chat-completions protocol, so it reuses the
// OpenAIClient implementation with a different base URL and default model.
type DeepSeekClient struct {
	*OpenAIClient
}

func NewDeepSeekClient(apiKey, baseURL, model string) *DeepSeekClient {
	if baseURL == "" {
		baseURL = "https://api.deepseek.com"
	}
	if model == "" {
		model = "deepseek-chat"
	}
	client := NewOpenAIClientWithModel(apiKey, baseURL, model)
	client.sendReasoning = true
	return &DeepSeekClient{OpenAIClient: client}
}

func (c *DeepSeekClient) Provider() Provider {
	return ProviderDeepSeek
}
