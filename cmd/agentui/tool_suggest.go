package agentui

import (
	"slices"
	"strings"

	"github.com/invokr-agent/invokr/platform/events"
	toolcore "github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/system/shell"
)

// noteToolSuggestion adds one line to the transcript, once per session, after a
// shell denial that a toolbox tool would resolve.
func (m *model) noteToolSuggestion(ev events.Event) {
	name := shell.GHToolboxTool
	if ev.Tool == nil || ev.Tool.Name != "shell" || m.toolSuggested[name] ||
		!strings.Contains(ev.Tool.Output+ev.Tool.Error, shell.GHSandboxDenial) {
		return
	}
	m.toolSuggested[name] = true
	if source, ok := m.session.(toolSpecSource); ok && slices.ContainsFunc(source.ToolSpecs(), func(s toolcore.ToolSpec) bool { return s.Name == name }) {
		return
	}
	m.chatLog.Append(message{role: "tool", text: "gh needs the " + name + " tool · /tools to install"})
}
