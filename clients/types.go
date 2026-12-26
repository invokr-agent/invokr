package clients

import (
	"context"
	"fmt"
	"slices"
	"strings"

	inference "github.com/rivt-ai/go-inference-router"
)

type LLMProvider interface {
	Completion(ctx context.Context, req inference.Request) (*inference.Response, error)
	Metadata(ctx context.Context, model string) (ProviderMetadata, error)
}

type ProviderMetadata struct {
	ContextWindowTokens int64
	Source              string
	// Reasoning is the provider's effort scale, empty when none is known;
	// ReasoningEffort reports a llama.cpp chat template reads the field, and
	// EnableThinking that it keys on the chat_template_kwargs switch instead.
	Reasoning                       ReasoningKind
	ReasoningEffort, EnableThinking bool
	// NoVision reports the server said the model takes no image input
	// (llama.cpp /props modalities); false when unknown.
	NoVision bool
}

type SummaryInput struct {
	Prompt string
	JSON   bool
	Model  string
	// MaxTokens caps the completion's output tokens when > 0 (used by the
	// recall gate's cheap probe). Zero leaves the provider default.
	MaxTokens int
	// NoThink turns thinking off: enable_thinking=false plus the assistant
	// prefill that closes a Qwen-style think block.
	NoThink bool
}

type EmbeddingInput struct {
	Texts []string
}

// UnlistedModel says that the server's list lacks model; "" when it is there or
// the server gave no list. Only a notice: some servers take names they do not
// list, so the server has the last word.
func UnlistedModel(model string, served []string) string {
	if len(served) == 0 || slices.Contains(served, model) || slices.Contains(served, model+":latest") { // Ollama's default tag
		return ""
	}
	shown, more := served, ""
	if len(served) > 8 {
		shown, more = served[:8], fmt.Sprintf(" and %d more", len(served)-8)
	}
	return fmt.Sprintf("The model server does not list %q. It offers %s%s.", model, strings.Join(shown, ", "), more)
}
