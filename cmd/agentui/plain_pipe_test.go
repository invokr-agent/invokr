package agentui

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
)

type cutShortSession struct {
	fakeSession
	sent int
}

func (s *cutShortSession) Send(context.Context, string) (turn.AgentResponse, error) {
	s.sent++
	if s.sent == 1 {
		return turn.AgentResponse{Message: "\x1b[31mpart\x1b[0m", StopReason: "step_limit"}, nil
	}
	return turn.AgentResponse{Message: "whole"}, nil
}

func TestPipedPromptsArePlainTextAndReportAnUnfinishedRun(t *testing.T) {
	var out, errOut bytes.Buffer
	session := &cutShortSession{}
	err := runPlainWithApprovals(context.Background(), session, approval.NewBroker(), events.NewOrderedDispatcher(nil), strings.NewReader("one\ntwo\n"), &out, &errOut)
	if !errors.Is(err, turn.ErrUnfinished) || session.sent != 2 {
		t.Fatalf("err = %v after %d prompts, want an unfinished run after both", err, session.sent)
	}
	if text := out.String() + errOut.String(); strings.Contains(text, "\x1b") || !strings.Contains(text, "part") {
		t.Fatalf("piped output = %q, want the text without control codes", text)
	}
}

func TestPipedRunShowsWhatWasSkipped(t *testing.T) {
	var out, errOut bytes.Buffer
	skips := &events.Skips{}
	skips.Report(`skill "a"`, errors.New("no description"))
	if err := runPlainWithCommands(context.Background(), &fakeSession{}, nil, approval.NewBroker(), nil, events.NewOrderedDispatcher(nil), strings.NewReader(""), &out, &errOut, skips); err != nil {
		t.Fatal(err)
	}
	if text := out.String() + errOut.String(); strings.Count(text, `skipped skill "a": no description`) != 1 {
		t.Fatalf("output = %q", text)
	}
}
