package agentui

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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

func TestThemePreviewKeepAndGoBack(t *testing.T) {
	was := theme
	t.Cleanup(func() { theme = was; ui.Invokr = ui.NewTheme(true); resetMarkdown() })
	theme.config = config.UIConfig{Colors: map[string]string{"background": "#010203"}}
	m := openSettingsModel(t)
	background := func() string { return ui.Hex(m.View().BackgroundColor) }

	m.Update(testKey(tea.KeyUp))
	if theme.shown != ui.DefaultTheme || m.View().BackgroundColor != nil {
		t.Fatal("painted a terminal that never reported its background")
	}
	m.Update(testKey(tea.KeyDown))
	if said := strings.Count(m.chatContent(), "does not report"); said != 1 {
		t.Fatalf("the chat names the problem %d times", said)
	}
	m.Update(tea.BackgroundColorMsg{Color: color.Black})
	if got := background(); got != "#010203" {
		t.Fatalf("config color: %s", got)
	}
	m.Update(testKey(tea.KeyUp)) // invokr -> gruvbox
	if theme.shown != "gruvbox" || background() != "#1d2021" {
		t.Fatalf("preview shows %s %s", theme.shown, background())
	}
	m.Update(tea.BackgroundColorMsg{Color: color.Black})
	if theme.shown != "gruvbox" {
		t.Fatalf("a late answer of the terminal ended the preview: %s", theme.shown)
	}
	if panel := m.settingsView(""); !strings.Contains(panel, "38;2;254;128;25;1mTheme") {
		t.Fatalf("the open form keeps the old colors:\n%s", panel)
	}
	if loadPrefs(m.prefsPath).Theme != "" {
		t.Fatal("a preview was saved")
	}
	m.Update(testKey(tea.KeyEscape))
	if background() != "#010203" {
		t.Fatalf("esc shows %s", theme.shown)
	}

	m.Update(testModifiedKey('o', tea.ModCtrl))
	m.Update(testKey(tea.KeyUp))
	m.settings.forms[0].NextField()
	m.Update(testKey(tea.KeyEnter)) // on Mouse
	if got := loadPrefs(m.prefsPath).Theme; got != "" {
		t.Fatalf("enter on another field saved %q", got)
	}
	m.Update(testKey(tea.KeyEscape))

	m.Update(testModifiedKey('o', tea.ModCtrl))
	m.Update(testKey(tea.KeyUp))
	m.Update(testKey(tea.KeyEnter))
	m.Update(testKey(tea.KeyEscape))
	if got := loadPrefs(m.prefsPath).Theme; got != "gruvbox" || background() != "#1d2021" {
		t.Fatalf("enter saved %q", got)
	}
}

func TestSettingsScrollOnAShortTerminal(t *testing.T) {
	m := openSettingsModel(t)
	m.height = 24
	m.buildSettingsTab(0)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24}) // huh asks for the size when a form starts
	for range 5 {
		m.settings.forms[0].NextField()
	}
	if panel := ansi.Strip(m.settingsView("")); !strings.Contains(panel, "Syntax theme") {
		t.Fatalf("the focused field is off the screen:\n%s", panel)
	}
}
