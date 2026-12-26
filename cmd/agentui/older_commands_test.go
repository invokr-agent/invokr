package agentui

import (
	"slices"
	"strings"
	"testing"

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
