package agentui

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
)

// scriptedPlainSession answers each prompt from its own list, front first.
type scriptedPlainSession struct {
	replies []turn.AgentResponse
}

func (s *scriptedPlainSession) Send(_ context.Context, _ string) (turn.AgentResponse, error) {
	if len(s.replies) == 0 {
		return turn.AgentResponse{}, nil
	}
	resp := s.replies[0]
	s.replies = s.replies[1:]
	return resp, nil
}

// A pipe works on every prompt, so a prompt that stopped at a limit decides
// how the run ends, even when the prompt after it answers cleanly.
func TestPlainRunEndsUnfinishedAfterACleanerPrompt(t *testing.T) {
	session := &scriptedPlainSession{replies: []turn.AgentResponse{
		{Message: "first", StopReason: "step_limit"},
		{Message: "second"},
	}}
	var out, errOut bytes.Buffer
	err := runPlain(context.Background(), session, events.NewOrderedDispatcher(nil), strings.NewReader("a\nb\n"), &out, &errOut)
	var unfinished *turn.RunUnfinished
	if !errors.As(err, &unfinished) || unfinished.Reason != "step_limit" {
		t.Fatalf("error = %v, want run not finished: step_limit", err)
	}
	for _, want := range []string{"first", "second"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("out = %q, want every prompt answered", out.String())
		}
	}
}

// /exit ends the pipe; the unfinished reason from the earlier prompt travels
// with it instead of being swallowed by the clean return.
func TestPlainExitCarriesTheUnfinishedPrompt(t *testing.T) {
	session := &scriptedPlainSession{replies: []turn.AgentResponse{{Message: "first", StopReason: "time_budget"}}}
	var out, errOut bytes.Buffer
	err := runPlain(context.Background(), session, events.NewOrderedDispatcher(nil), strings.NewReader("a\nexit\n"), &out, &errOut)
	var unfinished *turn.RunUnfinished
	if !errors.As(err, &unfinished) || unfinished.Reason != "time_budget" {
		t.Fatalf("error = %v, want run not finished: time_budget", err)
	}
}
