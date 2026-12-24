package agentui

import (
	"context"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
)

// The dropped second answer has already streamed; the kept one must be what
// the user reads last.
func TestKeptFirstAnswerIsShownLast(t *testing.T) {
	stream := []events.Event{
		{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "First."}},
		{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "Second."}},
		{Type: events.EventNotice, Notice: &events.NoticePayload{Text: events.FirstAnswerKeptNotice}},
	}
	out := &countingWriter{}
	renderer := plainResponseRenderer{out: out, errOut: &countingWriter{}}
	m := newModel(context.Background(), &fakeSession{}, nil, nil, nil, false, nil, nil)
	for _, ev := range stream {
		renderer.handleEvent(ev)
		m.chatLog.ApplyEvent(ev)
	}
	renderer.finish(turn.AgentResponse{Message: "First."})
	m.updateResponse(responseMsg{text: "First."}) //nolint:errcheck

	if text := out.text(); strings.LastIndex(text, "First.") < strings.Index(text, "Second.") {
		t.Fatalf("plain output = %q, want the kept answer last", text)
	}
	if last := m.chatLog.Last(); last.text != "First." || m.chatLog.Len() != 2 {
		t.Fatalf("transcript = %+v, want the notice and the kept answer", m.chatLog.messages)
	}
}
