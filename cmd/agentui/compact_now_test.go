package agentui

import (
	"context"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
)

type compactNowSession struct {
	liveCommandSession
	compactedNow int
}

func (s *compactNowSession) CompactNow(context.Context) { s.compactedNow++ }

// /compact used to only set a flag that the next model turn read, so nothing
// happened until the user sent another message.
func TestCompactRunsImmediatelyBetweenTurns(t *testing.T) {
	session := &compactNowSession{liveCommandSession: liveCommandSession{
		usage: turn.TokenUsage{Available: true, ContextWindowTokens: 1000, LatestPromptTokens: 200, LatestCompletionTokens: 50},
	}}
	m := newModel(context.Background(), session, nil, nil, nil, false, nil, nil)

	cmd, handled := m.runCommand("/compact")
	if !handled || cmd == nil {
		t.Fatalf("handled=%v cmd=%v, want a command that compacts", handled, cmd)
	}
	cmd()
	if session.compactedNow != 1 {
		t.Fatalf("CompactNow calls = %d, want 1", session.compactedNow)
	}
}

func TestCompactMidTurnStaysDeferred(t *testing.T) {
	session := &compactNowSession{liveCommandSession: liveCommandSession{
		usage: turn.TokenUsage{Available: true, ContextWindowTokens: 1000, LatestPromptTokens: 200, LatestCompletionTokens: 50},
	}}
	m := newModel(context.Background(), session, nil, nil, nil, false, nil, nil)
	m.sending = true

	if cmd, _ := m.runCommand("/compact"); cmd != nil {
		t.Fatal("mid-turn /compact must not start a compaction beside the running turn")
	}
	if session.compactedNow != 0 || session.compacts != 1 {
		t.Fatalf("CompactNow=%d requests=%d, want 0 and 1", session.compactedNow, session.compacts)
	}
}

// Chat relays reach /compact through RunHeadless; it must compact before
// replying, not wait for the next chat message.
func TestHeadlessCompactRunsImmediately(t *testing.T) {
	session := &compactNowSession{liveCommandSession: liveCommandSession{
		usage: turn.TokenUsage{Available: true, ContextWindowTokens: 1000, LatestPromptTokens: 200, LatestCompletionTokens: 50},
	}}
	reply, prompt, handled := RunHeadless(context.Background(), nil, session, "/compact")
	if !handled || prompt != "" || !strings.Contains(reply, "context before compaction") {
		t.Fatalf("handled=%v prompt=%q reply=%q", handled, prompt, reply)
	}
	if session.compactedNow != 1 {
		t.Fatalf("CompactNow calls = %d, want 1", session.compactedNow)
	}
}

func TestFailedCompactionIsNotCalledNothingToDo(t *testing.T) {
	session := &compactNowSession{liveCommandSession: liveCommandSession{
		usage: turn.TokenUsage{Available: true, ContextWindowTokens: 1000, LatestPromptTokens: 700, LatestCompletionTokens: 50},
	}}
	m := newModel(context.Background(), session, newToolEventQueue(), nil, nil, false, nil, nil)
	m.usage, m.hasUsage = session.usage, true
	session.usage.LatestPromptTokens, session.usage.LatestCompletionTokens = 750, 0 // the runner's estimate, the same total
	m.toolEvents.Push(events.Event{Type: events.EventNotice, Notice: &events.NoticePayload{Text: summaryFailedNotice + " context could not be reduced"}})
	m.Update(compactionMsg{})
	if got := m.chatContent(); !strings.Contains(got, summaryFailedNotice) || strings.Contains(got, "nothing old enough") || strings.Contains(got, "after compaction") {
		t.Fatalf("chat: %q", got)
	}
}

func TestCompactShowsTheNewContextSize(t *testing.T) {
	session := &compactNowSession{liveCommandSession: liveCommandSession{
		usage: turn.TokenUsage{Available: true, ContextWindowTokens: 1000, LatestPromptTokens: 700, LatestCompletionTokens: 50},
	}}
	m := newModel(context.Background(), session, nil, nil, nil, false, nil, nil)
	m.usage, m.hasUsage = session.usage, true
	m.Update(compactionMsg{})
	if got := m.chatContent(); !strings.Contains(got, "nothing old enough to compact") {
		t.Fatalf("unchanged context: %q", got)
	}
	session.usage.LatestPromptTokens, session.usage.LatestCompletionTokens = 200, 0
	m.Update(compactionMsg{})
	if got := m.chatContent(); m.usage.LatestPromptTokens != 200 || !strings.Contains(got, "200 / 1,000 tokens (20%)") {
		t.Fatalf("prompt tokens = %d, chat: %q", m.usage.LatestPromptTokens, got)
	}
}
