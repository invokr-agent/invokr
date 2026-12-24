package agentui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/help"
	"github.com/charmbracelet/x/ansi"

	"github.com/invokr-agent/invokr/capability/approval"
)

// Every field the model writes is drawn with its control characters as marks,
// in the approval panel and in tool rows, and the request itself keeps them.
func TestModelTextCannotDriveTheTerminal(t *testing.T) {
	const evil = "x\x1b[2K\ry yes\x07\x7f\u009b1A\u202e"
	assertInert := func(name, drawn string) {
		t.Helper()
		if text := ansi.Strip(drawn); strings.ContainsAny(text, "\r\x07\x7f\u009b\u202e") || strings.Contains(drawn, "\x1b[2K") {
			t.Errorf("%s draws a control character: %q", name, drawn)
		}
		if !strings.Contains(drawn, "␛") {
			t.Errorf("%s hides the control characters instead of showing them: %q", name, drawn)
		}
	}
	requests := map[string]approval.Request{
		"command": {Tool: "shell", Subject: evil}, "intent": {Tool: "shell", Summary: evil},
		"details": {Tool: "shell", Details: evil}, "path": {Tool: "edit", Diff: &approval.FileDiff{Path: evil, After: "a\n"}},
		"diff": {Tool: "edit", Diff: &approval.FileDiff{Path: "a.txt", After: evil + "\n"}},
	}
	for name, req := range requests {
		items := []approval.QueueItem{{Pending: approval.Pending{Request: req}}}
		panel := renderApprovalQueuePanel(items, 0, name == "details", 0, approvalDetailHeight, defaultKeyMap(false), help.New(), 100)
		assertInert(name, panel)
		if req.Subject != items[0].Pending.Subject {
			t.Fatal("rendering changed the request")
		}
	}
	if got := drawableRequest(approval.Request{Tool: "shell", Summary: "Read only.\n\ny yes"}); got.Summary != "Read only. ␊  ␊ y yes" {
		t.Errorf("the intent is not on one line: %q", got.Summary)
	}
	access := approval.Request{Tool: "request_access", Subject: "/a\nb", Paths: []string{"/a\nb"}, Reason: "c\nd", Details: "Path: /a\nb\nReason: c\nd"}
	if got := drawableRequest(access); got.Subject != "/a ␊ b" || got.Details != "Path: /a ␊ b\nReason: c ␊ d" {
		t.Errorf("a value takes more than one line: %+v", got)
	}
	if got := drawableRequest(approval.Request{Tool: "shell", Subject: "a\nb"}); got.Subject != "a\nb" {
		t.Errorf("a command lost its lines: %q", got.Subject)
	}
	if got := ansi.Strip(renderPatchSection(patchSection{path: "a\nb", deleted: true}, 100, 0)); got != "    a ␊ b (deleted)" {
		t.Errorf("a file header is not on one line: %q", got)
	}
	args := `{"command":"x\u001b[2K\ry yes\u0007\u007f\u009b1A\u202e"}`
	assertInert("tool row", renderToolBlock(message{toolName: "shell", toolArgs: args, toolStatus: toolDone}, "", 100))
	assertInert("tool error", renderToolDetail(evil, 100))
	assertInert("raw patch", renderDiffBlock(evil, 100, 0))
}
