package service

import (
	"context"
	"strings"

	"github.com/salman/knowledge-base/internal/event"
	"github.com/salman/knowledge-base/internal/service/llm"
)

// FollowupsMarker opens the block of suggested follow-up questions that the
// prompts ask the model to append to its answer. The UI renders the lines after
// it as clickable suggestions; the backend strips the block before reusing an
// answer as conversation history.
const FollowupsMarker = ":::followups"

// StripFollowups removes the trailing follow-up suggestions block, if present.
func StripFollowups(content string) string {
	if idx := strings.Index(content, FollowupsMarker); idx >= 0 {
		return strings.TrimSpace(content[:idx])
	}
	return content
}

// emitThinking reports a pipeline stage to the client so it can show progress
// before the first answer token arrives.
func emitThinking(ctx context.Context, bus *event.EventBus, label string) {
	bus.Emit(ctx, event.Event{
		Type: event.EventThinking,
		Data: event.StreamData{Content: label},
	})
}

// applyPreferences fills in the provider and model a request left empty from
// the user's saved settings. A preferred provider that has no usable client is
// ignored, so a stale default never breaks chat.
func applyPreferences(ctx context.Context, base map[llm.Provider]llm.Client, provider, model string) (string, string) {
	prefs, ok := llm.PreferencesFromContext(ctx)
	if !ok {
		return provider, model
	}
	if provider == "" && prefs.DefaultProvider != "" && prefs.DefaultProvider != "auto" {
		if llm.ResolveContext(ctx, base, prefs.DefaultProvider) != nil {
			provider = prefs.DefaultProvider
			if model == "" {
				model = prefs.DefaultModel
			}
		}
	}
	if provider != "" && model == "" {
		model = prefs.Models[provider]
	}
	return provider, model
}
