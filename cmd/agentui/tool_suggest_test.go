package agentui

import (
	"context"
	"testing"

	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/tools/system/shell"
)

func TestGHSandboxDenialSuggestsToolboxToolOnce(t *testing.T) {
	m := newModel(context.Background(), nil, newToolEventQueue(), nil, nil, false, nil, nil)
	for range 2 {
		m.toolEvents.Push(events.Event{Type: events.EventToolCompleted, Tool: &events.ToolPayload{Name: "shell", Code: "denied", Output: shell.GHSandboxDenial}})
		m.updateToolEvents()
	}
	lines := 0
	for _, msg := range m.chatLog.messages {
		if msg.text == "gh needs the github_pr tool · /tools to install" {
			lines++
		}
	}
	if lines != 1 || m.overlay.IsOpen() {
		t.Fatalf("suggestion lines = %d, window open = %v; want one line and no window", lines, m.overlay.IsOpen())
	}
}
