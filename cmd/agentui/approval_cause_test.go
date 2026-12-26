package agentui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/invokr-agent/invokr/capability/approval"
)

// shownIn draws req in a window of the given size and returns the screen.
func shownIn(t *testing.T, size tea.WindowSizeMsg, req approval.Request) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broker := approval.NewBroker()
	m := newTestModelWithQueue(ctx, broker)
	_, _ = m.Update(size)
	go func() { _, _ = broker.RequestApproval(ctx, req) }()
	waitForQueueLen(t, m.approvalQueue, 1)
	return ansi.Strip(m.View().Content)
}

func longCommand(parts int, last string) approval.Request {
	return approval.Request{Tool: "shell", Subject: strings.Repeat("echo part; ", parts) + last, Causes: []string{last}, Reason: last + " is a write command"}
}

func TestApprovalUsesTheFreeRowsForTheCommand(t *testing.T) {
	view := shownIn(t, tea.WindowSizeMsg{Width: 120, Height: 40}, longCommand(12, "touch r4.txt"))
	if strings.Count(view, "echo part;") != 12 || strings.Contains(view, "v for full") {
		t.Fatalf("the command is cut although it fits:\n%s", view)
	}
}

func TestACutCommandShowsWhatItAsksAbout(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 24}, {Width: 70, Height: 20}, {Width: 120, Height: 40}} {
		view := shownIn(t, size, longCommand(60, "touch r4.txt"))
		for _, want := range []string{"v for full", "asks about: touch r4.txt", "echo part;", "y yes", "n no"} {
			if !strings.Contains(view, want) {
				t.Errorf("%dx%d: %q is missing:\n%s", size.Width, size.Height, want, view)
			}
		}
	}
	req := longCommand(60, "echo end")
	req.Causes = []string{"echo part"}
	if view := shownIn(t, tea.WindowSizeMsg{Width: 80, Height: 24}, req); strings.Contains(view, "asks about") {
		t.Errorf("the start of the command already shows the part:\n%s", view)
	}
}

func TestApprovalShowsTheTargetAndCommitsOfAPush(t *testing.T) {
	req := approval.Request{Tool: "git_write", Tier: "publish", Subject: "push origin feat", Summary: "Run git push origin HEAD:refs/heads/feat",
		Preview: "To: git@example.com:a/b.git\nCommits:\n1234567 first\n89abcde second"}
	view := shownIn(t, tea.WindowSizeMsg{Width: 100, Height: 40}, req)
	for _, want := range []string{"To: git@example.com:a/b.git", "1234567 first", "89abcde second"} {
		if !strings.Contains(view, want) {
			t.Errorf("%q is missing:\n%s", want, view)
		}
	}
	if strings.Contains(view, "v for full") {
		t.Errorf("nothing is hidden, but the panel says so:\n%s", view)
	}
	req.Preview += strings.Repeat("\nfedcba9 more", 60)
	if view := shownIn(t, tea.WindowSizeMsg{Width: 80, Height: 24}, req); !strings.Contains(view, "To: git@example.com") || !strings.Contains(view, "v for full") {
		t.Errorf("small window:\n%s", view)
	}
}

func TestADiffShowsItsReasonToo(t *testing.T) {
	req := approval.Request{Tool: "edit", Subject: ".git/hooks/pre-commit", Preview: "Reason: a hook runs later", Diff: &approval.FileDiff{Path: ".git/hooks/pre-commit", After: "make\n"}}
	if view := shownIn(t, tea.WindowSizeMsg{Width: 100, Height: 40}, req); !strings.Contains(view, "Reason: a hook runs later") || !strings.Contains(view, "make") {
		t.Errorf("want the reason and the change:\n%s", view)
	}
}
