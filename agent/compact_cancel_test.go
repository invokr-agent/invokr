package agent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	inference "github.com/rivt-ai/go-inference-router"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/turn"
	"github.com/invokr-agent/invokr/tools/core"
)

// hookSummaryGateway runs hook in place of the summarizer call.
type hookSummaryGateway struct {
	*sequenceGateway
	hook func(context.Context) (string, error)
}

func (g *hookSummaryGateway) SummarizeConversation(ctx context.Context, _ []inference.Message) (string, error) {
	return g.hook(ctx)
}

// Esc during a compaction must leave the transcript as it was: the fallback for
// a failed summary elides old tool output, which would lose history.
func TestCancelledCompactionKeepsHistory(t *testing.T) {
	runner, seq := budgetRunner(t, config.AgentConfig{MaxTurns: 10}, 0, turn.TokenUsage{})
	ctx, cancel := context.WithCancel(context.Background())
	gateway := &hookSummaryGateway{seq, func(ctx context.Context) (string, error) { cancel(); return "", ctx.Err() }}
	runner.budget = &contextBudget{windowSize: 100000, compactPercent: 1, gateway: gateway, logger: runner.logger, events: runner.events}
	runner.messages = []inference.Message{inference.SystemMessage("system"), inference.UserMessage("task")}
	for range 20 {
		runner.messages = append(runner.messages,
			inference.Message{Role: inference.RoleAssistant, ToolCalls: []inference.ToolCall{{ID: "c", Name: "demo", Arguments: "{}"}}},
			inference.Message{Role: inference.RoleTool, ToolCallID: "c", Content: strings.Repeat("output ", 500)})
	}
	before := append([]inference.Message(nil), runner.messages...)
	runner.compactNow(ctx, "s1")
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("the summarizer never ran")
	}
	if !reflect.DeepEqual(runner.messages, before) {
		t.Fatal("a cancelled compaction changed the history")
	}
}

// The size of the last request counts messages a compaction removed.
func TestCompactNowReplacesThePromptSize(t *testing.T) {
	runner, seq := budgetRunner(t, config.AgentConfig{MaxTurns: 10}, 0, turn.TokenUsage{})
	gateway := &hookSummaryGateway{seq, func(context.Context) (string, error) { return "summary", nil }}
	runner.budget = &contextBudget{windowSize: 100000, compactPercent: 1, gateway: gateway, logger: runner.logger, events: runner.events}
	runner.messages = []inference.Message{inference.SystemMessage("system"), inference.UserMessage("task")}
	for range 20 {
		runner.messages = append(runner.messages, inference.AssistantMessage(strings.Repeat("output ", 500)))
	}
	runner.usage.LatestPromptTokens, runner.usage.LatestCompletionTokens = 50000, 100
	runner.contextState.providerPromptTokens = 50000
	removed := estimatedMessageTokens(runner.messages)
	runner.compactNow(context.Background(), "s1")
	removed -= estimatedMessageTokens(runner.messages)
	if u := runner.usage; removed <= 0 || u.LatestPromptTokens != 50100-removed || u.LatestCompletionTokens != 0 {
		t.Fatalf("removed %d of 50100 tokens, usage says %d + %d", removed, u.LatestPromptTokens, u.LatestCompletionTokens)
	}
}

// Over the window, a cancel while the prefetched summary is awaited must not fall
// through to elision, which can finish without ever reaching the summarizer.
func TestCancelledWaitForPrefetchKeepsHistory(t *testing.T) {
	runner, _ := budgetRunner(t, config.AgentConfig{MaxTurns: 10}, 0, turn.TokenUsage{})
	messages := []inference.Message{
		inference.SystemMessage("system"), inference.UserMessage("task"),
		{Role: inference.RoleAssistant, ToolCalls: []inference.ToolCall{{ID: "c", Name: "demo", Arguments: "{}"}}},
		{Role: inference.RoleTool, ToolCallID: "c", Content: strings.Repeat("output ", 20000)},
	}
	for range minRetainedMessages {
		messages = append(messages, inference.AssistantMessage("working"))
	}
	budget := &contextBudget{windowSize: 10000, gateway: runner.modelGateway, logger: runner.logger, events: runner.events}
	budget.summaryFuture = &summaryFuture{key: summaryKey(messages[2:4]), end: 4, done: make(chan struct{})}
	runner.budget, runner.messages = budget, messages
	before := append([]inference.Message(nil), messages...)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runner.compactNow(ctx, "s1")
	if !reflect.DeepEqual(runner.messages, before) {
		t.Fatal("a cancelled compaction changed the history")
	}
}

// A message sent while the chat is compacted reaches the model call that follows.
func TestSteeredDuringCompactionJoinsNextCall(t *testing.T) {
	var runner *Runner
	runner = testRunner(t, func(context.Context, *core.ToolCall) (string, error) {
		runner.budget.RequestCompaction()
		return "ok", nil
	}, []string{demoCallWithPath, `{"type":"reply","message":"done"}`})
	seq := runner.modelGateway.(*sequenceGateway)
	for range 10 {
		seq.turns[0].Messages = append(seq.turns[0].Messages, inference.UserMessage("continue"), inference.AssistantMessage("working"))
	}
	gateway := &hookSummaryGateway{seq, func(context.Context) (string, error) {
		(&Session{runner: runner}).Steer("also check the README")
		return "Earlier work completed.", nil
	}}
	runner.modelGateway = gateway
	runner.budget = &contextBudget{windowSize: 100000, gateway: gateway, logger: runner.logger, events: runner.events}
	if _, err := runner.Run(context.Background(), RunRequest{SessionID: "s1", Message: "check notes/todo.md"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range seq.continueRequests[0].Messages {
		if m.Content == "also check the README" {
			return
		}
	}
	t.Fatalf("the call after the compaction lacks the message: %+v", seq.continueRequests[0].Messages)
}

// A large queued message counts toward the threshold: it must trigger the
// compaction before the request, not push the request over the window.
func TestSteeredMessageCountsTowardCompaction(t *testing.T) {
	const window = 10000
	for _, tc := range []struct {
		steer string
		want  int
	}{{"", 0}, {strings.Repeat("word ", 2000), 1}} {
		var runner *Runner
		runner = testRunner(t, func(context.Context, *core.ToolCall) (string, error) {
			if tc.steer != "" {
				(&Session{runner: runner}).Steer(tc.steer)
			}
			return "ok", nil
		}, []string{demoCallWithPath, `{"type":"reply","message":"done"}`})
		seq := runner.modelGateway.(*sequenceGateway)
		history := []inference.Message{inference.SystemMessage("system")}
		for estimatedMessageTokens(history) < window*85/100 {
			history = append(history, inference.UserMessage("continue"), inference.AssistantMessage(strings.Repeat("work ", 100)))
		}
		seq.turns[0].Messages = history
		compactions := 0
		gateway := &hookSummaryGateway{seq, func(context.Context) (string, error) {
			if len(seq.continueRequests) == 0 {
				compactions++
			}
			return "Earlier work completed.", nil
		}}
		runner.modelGateway = gateway
		// The warning sits above the threshold so that no summary is prefetched.
		runner.budget = &contextBudget{windowSize: window, warningPercent: 99, compactPercent: 95, gateway: gateway, logger: runner.logger, events: runner.events}
		if _, err := runner.Run(context.Background(), RunRequest{SessionID: "s1", Message: "check notes/todo.md"}); err != nil {
			t.Fatal(err)
		}
		if compactions != tc.want {
			t.Errorf("steered %d chars: %d compactions before the request, want %d", len(tc.steer), compactions, tc.want)
		}
	}
}
