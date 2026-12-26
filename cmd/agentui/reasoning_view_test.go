package agentui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/invokr-agent/invokr/platform/events"
)

func reasoningEvent(text string) events.Event {
	return events.Event{Type: events.EventReasoning, Reasoning: &events.ReasoningPayload{Text: text}}
}

// TestReasoningShowsBetweenToolCalls: a step's reasoning lands in the log in
// full, ahead of the tool block it led to.
func TestReasoningShowsBetweenToolCalls(t *testing.T) {
	var c chatLog
	long := strings.Repeat("check the branch before pushing ", 20)
	c.ApplyEvent(reasoningEvent("  " + long + "\n"))
	c.ApplyEvent(events.Event{Type: events.EventToolStarted, Tool: &events.ToolPayload{ID: "1", Name: "git_read"}})
	if c.Len() != 2 || c.messages[0].role != "reasoning" || c.messages[1].toolName != "git_read" {
		t.Fatalf("messages = %+v, want reasoning then the tool", c.messages)
	}
	var b strings.Builder
	expanded := c.messages[0]
	expanded.expanded = true
	writeMessage(&b, expanded, 60, "")
	rendered := ansi.Strip(b.String())
	if got := strings.Join(strings.Fields(strings.ReplaceAll(rendered, "│", "")), " "); !strings.Contains(got, strings.TrimSpace(long)) {
		t.Fatalf("reasoning was cut: %q", got)
	}
	// It reads as thinking, not as the answer: a label, and a gutter on every line.
	lines := strings.Split(rendered, "\n")
	if strings.TrimSpace(lines[0]) != "thinking" {
		t.Fatalf("first line = %q, want the thinking label", lines[0])
	}
	for _, line := range lines[1:] {
		if !strings.HasPrefix(strings.TrimLeft(line, " "), "│ ") {
			t.Fatalf("line without the thinking gutter: %q", line)
		}
	}
}

// TestReasoningGoesAboveStreamedAnswer: on a final turn the answer streams
// first and the reasoning arrives after, but it still reads above the answer.
func TestReasoningGoesAboveStreamedAnswer(t *testing.T) {
	var c chatLog
	c.ApplyEvent(events.Event{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "Done."}})
	c.ApplyEvent(reasoningEvent("wrap up"))
	if c.Len() != 2 || c.messages[0].role != "reasoning" || c.messages[1].text != "Done." || !c.messages[1].streaming {
		t.Fatalf("messages = %+v, want reasoning above the streaming answer", c.messages)
	}
}

func TestBlankReasoningIsNotAToolEvent(t *testing.T) {
	if isToolEvent(reasoningEvent(" \n")) || !isToolEvent(reasoningEvent("x")) {
		t.Fatal("blank reasoning must be dropped, non-blank kept")
	}
}

// TestNoticesHaveTheirOwnLook: invokr's own lines (mode changes, approval
// decisions) carry a marker, not the thinking gutter.
func TestNoticesHaveTheirOwnLook(t *testing.T) {
	var b strings.Builder
	writeMessage(&b, message{role: "tool", text: "mode: auto (future calls; running work keeps its permissions)"}, 80, "")
	if got := ansi.Strip(b.String()); !strings.HasPrefix(got, "• mode: auto") || strings.Contains(got, "│") {
		t.Fatalf("notice = %q", got)
	}
}

// TestLongThinkingFolds: past a few lines thinking folds to a preview and a
// count, and backticks are laid out rather than printed.
func TestLongThinkingFolds(t *testing.T) {
	text := "Check `go test` first.\n\n" + strings.Repeat("Another line of reasoning here.\n\n", 8)
	var b strings.Builder
	writeMessage(&b, message{role: "reasoning", text: text}, 80, "")
	got := ansi.Strip(b.String())
	if !strings.Contains(got, "more lines") || strings.Contains(got, "`go test`") {
		t.Fatalf("folded thinking = %q", got)
	}
	if !(message{role: "reasoning"}).foldable() {
		t.Fatal("thinking is not foldable")
	}
}

// TestApprovalNoticeGoesAboveItsTool: the decision reads before the tool's
// output, not after it.
func TestApprovalNoticeGoesAboveItsTool(t *testing.T) {
	var c chatLog
	c.ApplyEvent(events.Event{Type: events.EventToolStarted, Tool: &events.ToolPayload{ID: "1", Name: "shell"}})
	c.insertAboveRunning("shell", message{role: "tool", text: "approval granted: shell"}, nil)
	if c.Len() != 2 || c.messages[0].text != "approval granted: shell" || c.messages[1].toolName != "shell" {
		t.Fatalf("messages = %+v, want the notice above the shell block", c.messages)
	}
	c.insertAboveRunning("edit", message{role: "tool", text: "approval granted: edit"}, nil)
	if c.messages[2].text != "approval granted: edit" {
		t.Fatal("with no running block the notice is appended")
	}
}

// TestThinkingCountsTokensWhileItRuns: arriving thinking keeps the status line
// off "no output" and is counted; the answer ends the count.
func TestThinkingCountsTokensWhileItRuns(t *testing.T) {
	m := newModel(context.Background(), &fakeSession{}, nil, nil, nil, false, nil, nil)
	m.width, m.sending = 100, true
	m.sentAt = time.Now().Add(-110 * time.Second)
	m.heardAt = m.sentAt
	m.toolEvents = newToolEventQueue()
	if got := ansi.Strip(m.chatTail()); !strings.Contains(got, "no output for 1m50s") {
		t.Fatalf("silent server: %q", got)
	}
	activity := events.Event{Type: events.EventModelActivity, Delta: &events.AssistantDeltaPayload{Text: strings.Repeat("abcd", 1200)}}
	if !isToolEvent(activity) {
		t.Fatal("activity never reaches the model")
	}
	m.toolEvents.Push(activity)
	m.drainToolEvents()
	if got := ansi.Strip(m.chatTail()); !strings.Contains(got, "thinking ~1.2k tokens") || strings.Contains(got, "no output") {
		t.Fatalf("thinking: %q", got)
	}
	m.toolEvents.Push(events.Event{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "Hi"}})
	m.drainToolEvents()
	if got := ansi.Strip(m.chatTail()); strings.Contains(got, "tokens") {
		t.Fatalf("answering: %q", got)
	}
}
