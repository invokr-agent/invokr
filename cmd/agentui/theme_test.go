package agentui

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/surface/ui"
)

func TestConfiguredThemePaintsTheScreen(t *testing.T) {
	was := theme
	t.Cleanup(func() { theme = was; ui.Invokr = ui.NewTheme(true); resetMarkdown() })
	theme.config = config.UIConfig{Theme: "gruvbox", Colors: map[string]string{"background": "#010203"}}
	m := newTestModelWithHiddenLogs()
	m.width, m.height = 120, 40
	m.Update(tea.BackgroundColorMsg{Color: color.Black})
	if got := ui.Hex(m.View().BackgroundColor); got != "#010203" {
		t.Fatalf("background: %s", got)
	}
	m.Update(tea.BackgroundColorMsg{Color: color.White}) // our own paint, reported back
	if !*theme.dark {
		t.Fatal("took the painted background for the terminal's")
	}
	theme.config.Theme = "bro\x1bken"
	m.showTheme(savedTheme())
	if view := m.View(); strings.Contains(view.Content, "bro\x1bken") || !strings.Contains(view.Content, "using the default look") {
		t.Fatal("a broken theme must be named without its control characters")
	}
	theme.config.Theme, theme.few = "gruvbox", true
	m.showTheme(savedTheme())
	if m.View().BackgroundColor != nil {
		t.Fatal("painted a terminal with 16 colors")
	}
}
