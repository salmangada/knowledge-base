package llm

import (
	"testing"

	openai "github.com/sashabaranov/go-openai"
)

func TestBuildChatRequest_ReasoningModels(t *testing.T) {
	opts := Options{Temperature: 0.2, MaxTokens: 1024}
	for _, model := range []string{"gpt-5.4-pro-2026-03-05", "gpt-5-mini", "gpt-6-luna", "o3-mini", "o4-mini", "o1"} {
		req := buildChatRequest(model, nil, opts, false)
		if err := openai.NewReasoningValidator().Validate(req); err != nil {
			t.Fatalf("%s: library rejects the request: %v", model, err)
		}
		if req.MaxTokens != 0 || req.Temperature != 0 {
			t.Fatalf("%s: must not send max_tokens or temperature, got %d / %v", model, req.MaxTokens, req.Temperature)
		}
		// Reasoning tokens count toward the limit, so leave room beyond the answer.
		if req.MaxCompletionTokens < 4096 {
			t.Fatalf("%s: max_completion_tokens %d leaves no room for reasoning", model, req.MaxCompletionTokens)
		}
	}
}

func TestBuildChatRequest_ClassicModelsUnchanged(t *testing.T) {
	opts := Options{Temperature: 0.2, MaxTokens: 1024}
	for _, model := range []string{"gpt-4o-mini", "gpt-4.1", "deepseek-chat"} {
		req := buildChatRequest(model, nil, opts, true)
		if req.MaxTokens != 1024 || req.Temperature != float32(0.2) || req.MaxCompletionTokens != 0 || !req.Stream {
			t.Fatalf("%s: got %+v", model, req)
		}
	}
}

func TestBuildChatRequest_NoLimitWhenNoneAsked(t *testing.T) {
	req := buildChatRequest("gpt-5.4-pro", nil, Options{}, false)
	if req.MaxCompletionTokens != 0 || req.MaxTokens != 0 {
		t.Fatalf("no limit asked, none sent: %+v", req)
	}
}
