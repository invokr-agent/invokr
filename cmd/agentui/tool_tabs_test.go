package agentui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestShellRowKeepsIndentation(t *testing.T) {
	row := ansi.Strip(renderToolBlock(message{toolName: "shell", toolStatus: toolDone, toolArgs: `{"command":"cat -n a.go"}`, toolOutput: "    13\tfor {\n    14\t\treturn"}, "", 80))
	if !strings.Contains(row, "    13  for {") || !strings.Contains(row, "    14      return") {
		t.Fatalf("tabs were lost:\n%s", row)
	}
}
