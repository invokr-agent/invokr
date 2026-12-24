package agentui

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/invokr-agent/invokr/platform/turn"
)

func TestResumedSessionNamesFilesAndHidesTheUnknownContextSize(t *testing.T) {
	m := newModel(context.Background(), nil, nil, nil, nil, false, nil, nil)
	m.resumed, m.hasUsage, m.usage.ContextWindowTokens = true, true, 32_000
	m.chatLog.appendTranscript(turn.TranscriptMessage{Role: "assistant", Text: "ok", ExecutionEvidence: []turn.ExecutionEvidence{{Tool: "read", Outcome: "completed", Arguments: `{"path":"docs/deploy.md"}`}}})
	if row := ansi.Strip(m.chatLog.renderMessage(0, 100, "")); !strings.Contains(row, "docs/deploy.md") {
		t.Fatalf("a resumed row lost its argument: %q", row)
	}
	if status := ansi.Strip(m.contextStatus(80)); !strings.HasPrefix(status, "ctx ? / ") {
		t.Fatalf("context status = %q, want an unknown size", status)
	}
}
