package agentui

import (
	"context"
	"testing"

	"github.com/invokr-agent/invokr/platform/events"
)

// TestStreamRetryDropsPartialReply: a reply cut short and re-issued must not
// leave its partial text in the transcript once per attempt.
func TestStreamRetryDropsPartialReply(t *testing.T) {
	var c chatLog
	delta := func(text string) events.Event {
		return events.Event{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: text}}
	}
	retry := events.Event{Type: events.EventNotice, Notice: &events.NoticePayload{Text: events.StreamRetryNotice}}
	for range 3 {
		c.ApplyEvent(delta("Hello from the"))
		c.ApplyEvent(retry)
	}
	c.ApplyEvent(delta("Hello from the fake server."))
	if c.Len() != 2 {
		t.Fatalf("got %d messages, want the retry line and one reply: %+v", c.Len(), c.messages)
	}
	if got := c.messages[0].text; got != streamRetryLine+" (3)" {
		t.Fatalf("retry line = %q", got)
	}
	if got := c.messages[1].text; got != "Hello from the fake server." {
		t.Fatalf("reply = %q", got)
	}
}

func TestLengthRetryKeepsOneLineAndOneReply(t *testing.T) {
	var c chatLog
	for _, text := range []string{", retry 1 of 3", ", retry 2 of 3"} {
		c.ApplyEvent(events.Event{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "This answer stops"}})
		c.ApplyEvent(events.Event{Type: events.EventNotice, Notice: &events.NoticePayload{Text: events.LengthLimitNotice + text}})
	}
	if c.Len() != 1 || c.messages[0].text != "output limit reached, retry 2 of 3" {
		t.Fatalf("transcript = %+v, want only the latest retry line", c.messages)
	}
	m := newModel(context.Background(), &fakeSession{}, nil, nil, nil, false, nil, nil)
	m.chatLog.ApplyEvent(events.Event{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "This answer stops"}})
	m.chatLog.ApplyEvent(events.Event{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "Not finished."}})
	m.updateResponse(responseMsg{text: "Not finished."}) //nolint:errcheck
	if m.chatLog.Len() != 2 || m.chatLog.messages[0].text != "This answer stops" || m.chatLog.Last().text != "Not finished." {
		t.Fatalf("the cut reply is not kept once: %+v", m.chatLog.messages)
	}
}
