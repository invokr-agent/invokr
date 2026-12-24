package agentui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/help"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/surface/ui"
)

func panelFor(expanded bool, width int, requests ...approval.Request) string {
	var items []approval.QueueItem
	for _, req := range requests {
		items = append(items, approval.QueueItem{Pending: approval.Pending{Request: req}})
	}
	return renderApprovalQueuePanel(items, 0, expanded, 0, approvalDetailHeight, defaultKeyMap(false), help.New(), width)
}

func TestPatchApprovalShowsADeletionInRed(t *testing.T) {
	panel := panelFor(false, 100, approval.Request{Tool: "apply_patch", Subject: "a.txt b.txt", SubjectIsPathList: true, Summary: "update a.txt\ndelete b.txt"})
	if !strings.Contains(panel, ui.Invokr.Danger.Render("delete b.txt")) || !strings.Contains(panel, ui.Invokr.Muted.Render("update a.txt")) {
		t.Fatalf("the panel does not mark the deleted file:\n%s", panel)
	}
}

func TestApprovalPanelFitsASmallWindow(t *testing.T) {
	many := strings.TrimSpace(strings.Repeat("create f.txt\n", 99)) + "\ndelete b.txt"
	for name, req := range map[string]approval.Request{
		"retry.go":        {Tool: "edit", Diff: &approval.FileDiff{Path: "retry.go", After: strings.Repeat("line\n", 40)}},
		"deletes 1 of 9":  {Tool: "apply_patch", Summary: many},
		"mkdir -p out/a1": {Tool: "shell", Subject: "mkdir -p out/a1", Summary: "Make a folder"},
	} {
		for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 24}, {Width: 70, Height: 20}} {
			ctx, cancel := context.WithCancel(context.Background())
			broker := approval.NewBroker()
			m := newTestModelWithQueue(ctx, broker)
			_, _ = m.Update(size)
			go func() { _, _ = broker.RequestApproval(ctx, req) }()
			waitForQueueLen(t, m.approvalQueue, 1)
			view := ansi.Strip(m.View().Content)
			for _, want := range []string{"APPROVAL", "► " + req.Tool, name, "y yes", "n no"} {
				if !strings.Contains(view, want) {
					t.Errorf("%dx%d: %q is off the screen:\n%s", size.Width, size.Height, want, view)
				}
			}
			cancel()
		}
	}
}

func TestLongPatchApprovalCountsTheFilesItLeavesOut(t *testing.T) {
	files := slices.Repeat([]string{"update " + strings.Repeat("dir/", 20) + "a.txt"}, 30)
	files[20] = "delete b.txt"
	for _, width := range []int{40, 100} {
		panel := ansi.Strip(panelFor(false, width, approval.Request{Tool: "apply_patch", Summary: strings.Join(files, "\n")}))
		if rows := strings.Count(panel, "\n"); rows > 20 || !strings.Contains(panel, "deletes 1 of 2") || !strings.Contains(panel, "n no") {
			t.Fatalf("width %d, %d rows:\n%s", width, rows, panel)
		}
	}
}
