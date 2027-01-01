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
	"time"
)

// Gemini (Google AI Studio / Gemini Developer API) over its native REST API:
// POST {base}/models/{model}:generateContent and :streamGenerateContent?alt=sse,
// with the key in the x-goog-api-key header (never in the URL).

const (
	// DefaultGeminiBaseURL is the Gemini Developer API.
	DefaultGeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta"
	// DefaultGeminiChatModel is Google's fastest, lowest-cost general model.
	DefaultGeminiChatModel = "gemini-3.5-flash-lite"

	// geminiMinOutputTokens is the smallest output budget sent. Gemini's
	// thinking tokens count against maxOutputTokens, so a small cap (the
	// planner asks for 256) could be spent on thinking before any answer.
	geminiMinOutputTokens = 2048
)

type GeminiClient struct {
	apiKey       string
	baseURL      string
	defaultModel string
	http         *http.Client
}

func NewGeminiClient(apiKey, baseURL, model string) *GeminiClient {
	if baseURL == "" {
		baseURL = DefaultGeminiBaseURL
	}
	if model == "" {
		model = DefaultGeminiChatModel
	}
	return &GeminiClient{
		apiKey:       apiKey,
		baseURL:      strings.TrimRight(baseURL, "/"),
		defaultModel: model,
		// No overall timeout: answers stream; callers bound them with ctx.
		http: &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 2 * time.Minute}},
	}
}

func (c *GeminiClient) Provider() Provider { return ProviderGemini }

type geminiPart struct {
	Text    string `json:"text,omitempty"`
	Thought bool   `json:"thought,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenerationConfig struct {
	Temperature     *float64 `json:"temperature,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
	// Both are set to get a reply of a given JSON shape.
	ResponseMIMEType   string          `json:"responseMimeType,omitempty"`
	ResponseJSONSchema json.RawMessage `json:"responseJsonSchema,omitempty"`
}

type geminiRequest struct {
	Contents          []geminiContent         `json:"contents"`
	SystemInstruction *geminiContent          `json:"systemInstruction,omitempty"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
}

type geminiResponse struct {
	Candidates []struct {
		Content      geminiContent `json:"content"`
		FinishReason string        `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
}

// buildGeminiRequest maps chat messages to Gemini: system messages become
// systemInstruction, "assistant" becomes "model", and consecutive messages
// of one role are joined so turns alternate.
func buildGeminiRequest(messages []Message, opts Options) geminiRequest {
	var system []string
	var contents []geminiContent
	for _, m := range messages {
		if m.Role == "system" {
			if strings.TrimSpace(m.Content) != "" {
				system = append(system, m.Content)
			}
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		if n := len(contents); n > 0 && contents[n-1].Role == role {
			contents[n-1].Parts[0].Text += "\n\n" + m.Content
			continue
		}
		contents = append(contents, geminiContent{Role: role, Parts: []geminiPart{{Text: m.Content}}})
	}

	req := geminiRequest{Contents: contents}
	if len(system) > 0 {
		req.SystemInstruction = &geminiContent{Parts: []geminiPart{{Text: strings.Join(system, "\n\n")}}}
	}
	gc := &geminiGenerationConfig{}
	if opts.Temperature > 0 {
		t := opts.Temperature // newer Gemini models ignore it; older ones honour it
		gc.Temperature = &t
	}
	if opts.MaxTokens > 0 {
		gc.MaxOutputTokens = max(opts.MaxTokens, geminiMinOutputTokens)
	}
	if opts.JSONSchema != nil {
		gc.ResponseMIMEType = "application/json"
		gc.ResponseJSONSchema = opts.JSONSchema.Schema
	}
	if gc.Temperature != nil || gc.MaxOutputTokens > 0 || gc.ResponseMIMEType != "" {
		req.GenerationConfig = gc
	}
	return req
}

// answerText joins the text parts of the first candidate, skipping thoughts.
func (r *geminiResponse) answerText() (text, finish string) {
	if len(r.Candidates) == 0 {
		return "", ""
	}
	var b strings.Builder
	for _, p := range r.Candidates[0].Content.Parts {
		if !p.Thought {
			b.WriteString(p.Text)
		}
	}
	return b.String(), r.Candidates[0].FinishReason
}

func (c *GeminiClient) modelFor(opts Options) string {
	if opts.Model != "" {
		return opts.Model
	}
	return c.defaultModel
}

func (c *GeminiClient) post(ctx context.Context, url string, body any) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("gemini: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("gemini: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gemini request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, GeminiErrorFrom(resp)
	}
	return resp, nil
}

func (c *GeminiClient) Chat(ctx context.Context, messages []Message, opts Options) (string, error) {
	model := c.modelFor(opts)
	resp, err := c.post(ctx, c.baseURL+"/models/"+model+":generateContent", buildGeminiRequest(messages, opts))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out geminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("gemini: decode response: %w", err)
	}
	text, finish := out.answerText()
	if text == "" {
		return "", emptyGeminiAnswer(&out, finish)
	}
	return text, nil
}

func (c *GeminiClient) ChatStream(ctx context.Context, messages []Message, opts Options) (<-chan StreamChunk, error) {
	model := c.modelFor(opts)
	resp, err := c.post(ctx, c.baseURL+"/models/"+model+":streamGenerateContent?alt=sse", buildGeminiRequest(messages, opts))
	if err != nil {
		return nil, err
	}

	ch := make(chan StreamChunk, 64)
	go func() {
		defer close(ch)
		defer resp.Body.Close()

		sent := false
		var last geminiResponse
		var finish string
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" || payload == "[DONE]" {
				continue
			}
			var chunk geminiResponse
			if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
				continue
			}
			last = chunk
			text, f := chunk.answerText()
			if f != "" {
				finish = f
			}
			if text != "" {
				sent = true
				select {
				case ch <- StreamChunk{Content: text}:
				case <-ctx.Done():
					return
				}
			}
		}
		if err := scanner.Err(); err != nil {
			ch <- StreamChunk{Error: fmt.Errorf("gemini stream: %w", err), Done: true}
			return
		}
		if !sent {
			ch <- StreamChunk{Error: emptyGeminiAnswer(&last, finish), Done: true}
			return
		}
		ch <- StreamChunk{Done: true}
	}()
	return ch, nil
}

// emptyGeminiAnswer explains a response without answer text.
func emptyGeminiAnswer(r *geminiResponse, finish string) error {
	if r.PromptFeedback != nil && r.PromptFeedback.BlockReason != "" {
		return fmt.Errorf("gemini blocked the prompt (%s)", r.PromptFeedback.BlockReason)
	}
	switch finish {
	case "MAX_TOKENS":
		return errors.New("gemini used its whole output budget before answering")
	case "", "STOP":
		return errors.New("gemini returned no answer")
	}
	return fmt.Errorf("gemini returned no answer (finish reason %s)", finish)
}

// GeminiError is a non-200 answer from the Gemini API. It carries Google's
// status and a clipped message, never the key.
type GeminiError struct {
	HTTPStatus int
	Status     string // e.g. "INVALID_ARGUMENT", "PERMISSION_DENIED"
	Message    string
	// KeyRejected: the key is invalid, expired or not allowed to use the API.
	// Google answers an invalid key with 400 API_KEY_INVALID, not 401.
	KeyRejected bool
}

func (e *GeminiError) Error() string {
	if e.KeyRejected {
		return "gemini rejected the API key"
	}
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.HTTPStatus)
	}
	return fmt.Sprintf("gemini error %d %s: %s", e.HTTPStatus, e.Status, msg)
}

// GeminiErrorFrom reads Google's error body ({"error":{code,message,status,
// details[{reason}]}}) from a non-200 response.
func GeminiErrorFrom(resp *http.Response) *GeminiError {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	e := &GeminiError{HTTPStatus: resp.StatusCode, Status: parsed.Error.Status, Message: parsed.Error.Message}
	if len(e.Message) > 300 {
		e.Message = e.Message[:300] + "…"
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		e.KeyRejected = true
	}
	for _, d := range parsed.Error.Details {
		if d.Reason == "API_KEY_INVALID" || d.Reason == "API_KEY_EXPIRED" {
			e.KeyRejected = true
		}
	}
	if strings.Contains(parsed.Error.Message, "API key not valid") || strings.Contains(parsed.Error.Message, "API key expired") {
		e.KeyRejected = true
	}
	return e
}
