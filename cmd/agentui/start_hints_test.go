package agentui

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStartHintsShowUntilTheFirstMessage(t *testing.T) {
	m := newModel(context.Background(), nil, nil, nil, nil, false, nil, nil)
	transcript := func() string {
		var b strings.Builder
		for _, item := range m.transcriptItems() {
			b.WriteString(item.Render(200))
		}
		return ansi.Strip(b.String())
	}
	if view := transcript(); !strings.Contains(view, "attach a file") || !strings.Contains(view, "Manual mode: invokr asks before") {
		t.Fatalf("an empty session does not say how to start:\n%s", view)
	}
	m.chatLog.Append(message{role: "user", text: "hello"})
	if view := transcript(); strings.Contains(view, "attach a file") {
		t.Fatalf("the hints stayed after the first message:\n%s", view)
	}
}
