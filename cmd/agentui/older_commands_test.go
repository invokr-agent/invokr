package agentui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/invokr-agent/invokr/capability/approval"
)

// One command for the mode is listed; the older spelling still works.
func TestModeHasOneListedCommand(t *testing.T) {
	if slices.Contains(commandSuggestions(), "/approvals") || strings.Contains(plainCommandHelp(), "/approvals") {
		t.Fatal("/approvals is still listed beside /mode")
	}
	m := newTestModelWithHiddenLogs()
	m.runCommand("/approvals plan")
	if m.policy.Mode() != approval.Plan {
		t.Fatalf("mode = %s after /approvals plan", m.policy.Mode())
	}
}

// Publishing and network live in Settings; the older commands lead there.
func TestAutoCommandsLeadToSettings(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	for name, allowed := range map[string]func(*approval.Policy) bool{
		"/publishing": (*approval.Policy).Publishing, "/network": (*approval.Policy).AutoNetwork,
	} {
		if slices.Contains(commandSuggestions(), name) {
			t.Fatalf("%s is still listed", name)
		}
		m := newTestModelWithHiddenLogs()
		m.width, m.height = 120, 40
		m.runCommand(name)
		if view := ansi.Strip(m.settingsView("")); !strings.Contains(view, "Publishing") || !strings.Contains(view, "Network") {
			t.Fatalf("%s does not show the settings:\n%s", name, view)
		}
		if allowed(m.policy) {
			t.Fatalf("%s alone changed the setting", name)
		}
		m.runCommand(name + " allow")
		if !allowed(m.policy) {
			t.Fatalf("%s allow no longer counts", name)
		}
	}
}
