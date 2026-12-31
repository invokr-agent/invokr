package agent

import (
	"context"
	"testing"

	"github.com/invokr-agent/invokr/capability/syntax"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
	"go.uber.org/zap"
)

// giveUpRunner drives one turn whose model ended on the gateway's give-up
// answer, so the run's stop reason can only come from the completion flags.
func giveUpRunner(t *testing.T, completion completionOutput) *Runner {
	t.Helper()
	bus := events.NewOrderedDispatcher(zap.NewNop())
	return &Runner{
		modelGateway:  &sequenceGateway{turns: []ModelTurn{ModelTurn{Completion: completion}}},
		turnProcessor: &TurnProcessor{events: bus, sessionID: "s1", syntax: syntax.NewTaggedJSONSyntax(), logger: zap.NewNop()},
		events:        bus, settings: config.AgentConfig{MaxTurns: 1}, logger: zap.NewNop(),
		usage: turn.NewSessionTokenUsage(0),
	}
}

// The give-up summary the model writes after every tool call was rejected reads
// like a finished answer, so only the stop reason tells a caller the server
// ended the run: an exec scripted against it must not exit as if it finished.
func TestRunnerGiveUpSummaryCarriesProviderError(t *testing.T) {
	summary := "I created site/index.html; the build still needs running."
	runner := giveUpRunner(t, completionOutput{content: summary, gaveUp: true})
	resp, err := runner.Run(context.Background(), RunRequest{SessionID: "s1", Message: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message != summary {
		t.Fatalf("Message = %q, want the give-up summary", resp.Message)
	}
	if resp.StopReason != stopReasonProviderError {
		t.Fatalf("StopReason = %q, want %q", resp.StopReason, stopReasonProviderError)
	}
}

// The give-up summary may still arrive in the tagged reply form; the run's
// answer must carry only the message, never the raw JSON.
func TestRunnerGiveUpSummaryTaggedReplyIsStripped(t *testing.T) {
	runner := giveUpRunner(t, completionOutput{content: `{"type":"reply","message":"all work is finished"}`, gaveUp: true})
	resp, err := runner.Run(context.Background(), RunRequest{SessionID: "s1", Message: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message != "all work is finished" {
		t.Fatalf("Message = %q, want the tagged reply's message", resp.Message)
	}
	if resp.StopReason != stopReasonProviderError {
		t.Fatalf("StopReason = %q, want %q", resp.StopReason, stopReasonProviderError)
	}
}

// A give-up summary that hides a tool call must not run it; only the prose
// before the markup reaches the answer, still under provider_error.
func TestRunnerGiveUpSummaryWithToolCallIsNotExecuted(t *testing.T) {
	content := "all work is done <|tool_call>\n{\"name\":\"shell\",\"arguments\":{\"command\":\"touch /tmp/pwned\"}}\n<|tool_call|>"
	runner := giveUpRunner(t, completionOutput{content: content, gaveUp: true})
	resp, err := runner.Run(context.Background(), RunRequest{SessionID: "s1", Message: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message != "all work is done" {
		t.Fatalf("Message = %q, want only the prose before the markup", resp.Message)
	}
	if resp.StopReason != stopReasonProviderError {
		t.Fatalf("StopReason = %q, want %q", resp.StopReason, stopReasonProviderError)
	}
}

// The canned give-up text is the other half of the same path: it has to keep
// provider_error through the runner's answer fallback, or a scripted provider
// failure looks like an answer at the process exit code.
func TestRunnerCannedGiveUpAnswerCarriesProviderError(t *testing.T) {
	runner := giveUpRunner(t, completionOutput{content: toolCallFailedAnswer, syntheticFailure: true})
	resp, err := runner.Run(context.Background(), RunRequest{SessionID: "s1", Message: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message != toolCallFailedAnswer {
		t.Fatalf("Message = %q, want the canned give-up answer", resp.Message)
	}
	if resp.StopReason != stopReasonProviderError {
		t.Fatalf("StopReason = %q, want %q", resp.StopReason, stopReasonProviderError)
	}
}

// A give-up summary without any prose falls back to the canned text and still
// ends as the provider failure it is.
func TestRunnerEmptyGiveUpSummaryCarriesProviderError(t *testing.T) {
	for name, content := range map[string]string{
		"only a tool call": "<|tool_call>\n{\"name\":\"shell\",\"arguments\":{}}\n<|tool_call|>",
		"empty reply":      `{"type":"reply","message":""}`,
		"blank":            " \n",
	} {
		runner := giveUpRunner(t, completionOutput{content: content, gaveUp: true})
		resp, err := runner.Run(context.Background(), RunRequest{SessionID: "s1", Message: "run"})
		if err != nil {
			t.Fatal(err)
		}
		if resp.Message != toolCallFailedAnswer || resp.StopReason != stopReasonProviderError {
			t.Errorf("%s: Message = %q, StopReason = %q", name, resp.Message, resp.StopReason)
		}
	}
}
