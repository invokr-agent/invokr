package agent

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"go.uber.org/zap"
)

// A <think> block in the answer text is streamed and reported as thinking, and
// goes back to the server as reasoning, not as answer text.
func TestThinkTagsInTheAnswerAreThinking(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	server := newFakeServer(t, llamaProps, func(w http.ResponseWriter, _ *http.Request, _ int) {
		for _, part := range []string{"\n<th", "ink>let me ", "look</th", "ink>\n", "\nThe tag is ", "<think>."} {
			delta(w, fmt.Sprintf(`{"content":%q}`, part))
		}
		finish(w, "stop")
	})
	var thinking, answer, block strings.Builder
	bus := events.NewOrderedDispatcher(zap.NewNop(), events.HandlerFunc(func(_ context.Context, ev events.Event) error {
		switch ev.Type {
		case events.EventModelActivity:
			thinking.WriteString(ev.Delta.Text)
		case events.EventAssistantDelta:
			answer.WriteString(ev.Delta.Text)
		case events.EventReasoning:
			block.WriteString(ev.Reasoning.Text)
		}
		return nil
	}))
	session := newFakeServerSession(t, server, bus, config.AgentConfig{})
	resp, err := session.Send(t.Context(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	const want = "The tag is <think>."
	if resp.Message != want || answer.String() != want || thinking.String() != "let me look" || block.String() != "let me look" {
		t.Fatalf("reply %q, streamed %q, thinking %q, block %q", resp.Message, answer.String(), thinking.String(), block.String())
	}
	if _, err := session.Send(t.Context(), "again"); err != nil {
		t.Fatal(err)
	}
	for _, m := range server.request(2)["messages"].([]any) {
		if msg := m.(map[string]any); msg["role"] == "assistant" && msg["content"] != want {
			t.Fatalf("sent back = %v", msg)
		}
	}
}

func TestSplitThinking(t *testing.T) {
	for in, want := range map[string][2]string{
		"plain":                         {"plain", ""},
		"use <think> here":              {"use <think> here", ""},
		"<think>a</think>b":             {"b", "a"},
		"<think>never closed":           {"", "never closed"},
		"<think>a</think><think>b":      {"<think>b", "a"},
		"<think>\n\n</think>\n\nanswer": {"answer", ""},
	} {
		got := splitThinking(completionOutput{content: in})
		if got.content != want[0] || got.reasoning != want[1] {
			t.Errorf("%q = %q, %q", in, got.content, got.reasoning)
		}
	}
}
