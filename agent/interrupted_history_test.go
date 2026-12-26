package agent

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	inference "github.com/rivt-ai/go-inference-router"
	"go.uber.org/zap"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
	"github.com/invokr-agent/invokr/tools/core"
)

func roles(messages []inference.Message) []inference.Role {
	out := make([]inference.Role, len(messages))
	for i, m := range messages {
		out[i] = m.Role
	}
	return out
}

// Esc before the first token must not take the question out of the history the
// follow-up is sent with.
func TestInterruptedQuestionStaysInHistory(t *testing.T) {
	runner, seq := budgetRunner(t, config.AgentConfig{MaxTurns: 10}, 0, turn.TokenUsage{})
	gateway := &enteredGateway{blockingGateway: &blockingGateway{sequenceGateway: *seq, blockFirst: true}, entered: make(chan struct{})}
	runner.modelGateway = gateway
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-gateway.entered; cancel() }()
	if _, err := runner.Run(ctx, RunRequest{SessionID: "s1", Message: "explain the parser"}); err == nil {
		t.Fatal("want the interrupted run to fail")
	}
	if _, err := runner.Run(context.Background(), RunRequest{SessionID: "s1", Message: "go on, but shorter"}); err != nil {
		t.Fatal(err)
	}
	history := gateway.beginRequests[0].History
	if want := []inference.Role{inference.RoleSystem, inference.RoleUser, inference.RoleAssistant}; !slices.Equal(roles(history), want) {
		t.Fatalf("history roles = %v, want %v", roles(history), want)
	}
	if history[1].Content != "explain the parser" || history[2].Content != interruptedReply {
		t.Fatalf("history = %+v, want the question and the interrupted mark", history)
	}
}

// Stopped after a completed tool round, the question is already recorded: it
// must not be added twice, and every tool call keeps its result.
func TestInterruptedAfterToolRoundStaysValid(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	runner := testRunner(t, func(context.Context, *core.ToolCall) (string, error) {
		if calls++; calls == 2 {
			cancel()
			return "", context.Canceled
		}
		return "ok", nil
	}, []string{demoCallWithPath, demoCallWithPath})
	if _, err := runner.Run(ctx, RunRequest{SessionID: "s1", Message: "check notes/todo.md"}); err == nil {
		t.Fatal("want the interrupted run to fail")
	}
	if last := runner.messages[len(runner.messages)-1]; last.Role != inference.RoleAssistant || last.Content != interruptedReply {
		t.Fatalf("last message = %+v, want the interrupted mark", last)
	}
	if slices.ContainsFunc(runner.messages, func(m inference.Message) bool { return m.Content == "check notes/todo.md" }) {
		t.Fatal("the recorded request was added again")
	}
	if orphans := orphanedToolCallIDs(runner.messages); len(orphans) != 0 {
		t.Fatalf("orphaned tool calls: %v", orphans)
	}
}

// TestStoppedAnswerIsSentBack: the text shown before a stop goes back to the
// model, so "go on" has something to go on from; a tool call that had only
// begun to arrive does not.
func TestStoppedAnswerIsSentBack(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := newFakeServer(t, llamaProps, func(w http.ResponseWriter, r *http.Request, n int) {
		if n > 1 {
			delta(w, `{"content":"done"}`)
			finish(w, "stop")
			return
		}
		delta(w, `{"content":"Once upon a time"}`)
		delta(w, `{"tool_calls":[{"index":0,"id":"half","function":{"name":"read","arguments":"{\"pa"}}]}`)
		delta(w, `{"content":" a fox <|tool_"}`)
		<-r.Context().Done()
	})
	bus := events.NewOrderedDispatcher(zap.NewNop(), events.HandlerFunc(func(_ context.Context, ev events.Event) error {
		if ev.Type == events.EventAssistantDelta && strings.Contains(ev.Delta.Text, "a fox") {
			cancel()
		}
		return nil
	}))
	session := newFakeServerSession(t, server, bus, config.AgentConfig{NativeToolCalling: true})
	if _, err := session.Send(ctx, "tell a story"); err == nil {
		t.Fatal("want the stopped turn to fail")
	}
	if _, err := session.Send(t.Context(), "go on"); err != nil {
		t.Fatal(err)
	}
	messages := server.request(2)["messages"].([]any)
	stopped := messages[len(messages)-2].(map[string]any)
	if want := turn.StoppedAnswer("Once upon a time a fox"); stopped["role"] != "assistant" || stopped["content"] != want {
		t.Fatalf("sent back %v, want %q", stopped, want)
	}
	if stopped["tool_calls"] != nil {
		t.Fatalf("half a tool call was sent: %v", stopped["tool_calls"])
	}
}
