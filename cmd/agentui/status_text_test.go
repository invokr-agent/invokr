package agentui

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStatusNamesARunningToolAndASmallWindow(t *testing.T) {
	m := newModel(context.Background(), nil, nil, nil, nil, false, nil, nil)
	m.usage.ContextWindowTokens = 32_768
	if !strings.Contains(m.startHints(), "below the recommended") {
		t.Fatalf("start hints do not mention the small context window: %q", m.startHints())
	}
	m.sending = true
	m.chatLog.Append(message{role: "tool", toolName: "shell", toolStatus: toolRunning})
	if tail := ansi.Strip(m.chatTail()); !strings.Contains(tail, "running a tool") || strings.Contains(tail, "thinking") {
		t.Fatalf("status while a tool runs = %q", tail)
	}
}

func TestInputSaysThatAWindowTakesTheKeys(t *testing.T) {
	m := newModel(context.Background(), nil, nil, nil, nil, false, nil, nil)
	m.width = 80
	m.overlay.Open("usage", "text")
	if input := ansi.Strip(m.inputArea()); !strings.Contains(input, "esc closes the window above") {
		t.Fatalf("input under an open window = %q", input)
	}
}
