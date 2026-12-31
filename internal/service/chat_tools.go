package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/models"
	"github.com/salman/knowledge-base/internal/service/llm"
	"github.com/salman/knowledge-base/internal/trace"
)

// maxToolCalls caps the tool calls of one answer.
const maxToolCalls = 2

// chatTool is something the model can do while it answers. To add one, write
// its builder (see searchTool) and offer it in toolsFor.
type chatTool struct {
	llm.Tool
	rule string // when to use it; follows the question
	// refuse returns what the model reads instead of a result when the
	// question gives no reason for the call, "" to allow it. nil allows all.
	refuse func(args string) string
	// run does one call and returns what the model reads, also when it fails.
	run func(ctx context.Context, args string) string
}

// toolsFor returns the tools on offer for this question.
func (s *ChatService) toolsFor(pCtx *chatPipelineContext) []chatTool {
	var tools []chatTool
	if s.offerSecondSearch(pCtx) {
		tools = append(tools, s.searchTool(pCtx))
	}
	return tools
}

// answerWithTools streams the answer and runs the tools the model calls on
// the way. After maxToolCalls the model has to answer.
func (s *ChatService) answerWithTools(ctx context.Context, pCtx *chatPipelineContext, client llm.Client, messages []llm.Message, opts llm.Options, tools []chatTool) error {
	var rules []string
	for _, t := range tools {
		opts.Tools = append(opts.Tools, t.Tool)
		rules = append(rules, t.rule)
	}
	messages = pCtx.endQuestion(messages, rules...)

	made := map[string]bool{}
	for left := maxToolCalls; ; {
		if left == 0 {
			opts.ToolChoice = llm.ToolChoiceNone
		}
		reply, err := s.streamReply(ctx, pCtx, client, messages, opts)
		if err != nil || len(reply.ToolCalls) == 0 {
			return err
		}
		if left == 0 {
			if reply.Content == "" {
				return errors.New("The model did not write an answer. Please ask again.")
			}
			return nil
		}

		pCtx.takeBack(ctx)
		messages = append(messages, reply)
		for _, call := range reply.ToolCalls {
			result := "No more calls are allowed. Answer with what you have."
			if key := callKey(call); made[key] {
				left = 0
				result = "You already made this call. Answer with what you have."
			} else if left > 0 {
				left--
				made[key] = true
				result = useTool(ctx, tools, call)
			}
			messages = append(messages, llm.Message{Role: "tool", ToolCallID: call.ID, Content: result})
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if reply.Content != "" {
			messages[len(messages)-1].Content += "\n\nWhat you wrote before this is not shown to the user, so write the whole answer."
		}
		emitThinking(ctx, pCtx.eventBus, "Writing the answer")
	}
}

// callKey is the same for calls that differ only in case, spaces or
// punctuation.
func callKey(call llm.ToolCall) string {
	return call.Name + " " + strings.Join(strings.FieldsFunc(strings.ToLower(call.Arguments), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// usedTool records a tool call for the saved answer and shows it to the user.
func (p *chatPipelineContext) usedTool(ctx context.Context, tool, input string) {
	call := models.ToolCall{Tool: tool, Input: input}
	p.toolCalls = append(p.toolCalls, call)
	p.eventBus.Emit(ctx, event.Event{Type: event.EventToolCall, Data: call})
}

func useTool(ctx context.Context, tools []chatTool, call llm.ToolCall) string {
	trace.Logf(ctx, "Tool call: %s(%s)", call.Name, truncate(call.Arguments, 500))
	for _, t := range tools {
		if t.Name != call.Name {
			continue
		}
		if t.refuse != nil {
			if why := t.refuse(call.Arguments); why != "" {
				trace.Logf(ctx, "Tool call refused: %s", why)
				return why
			}
		}
		return t.run(ctx, call.Arguments)
	}
	return fmt.Sprintf("There is no tool named %q.", call.Name)
}
