package agentui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestApprovalPanelShowsTheHashLabelForCodeOnly(t *testing.T) {
	const subject = "sha256:abcd one two"
	for tool, shown := range map[string]bool{"shell": true, "code_interpreter": false} {
		panel := ansi.Strip(panelFor(false, 100, approval.Request{Tool: tool, Subject: subject, Summary: "summary"}))
		if strings.Contains(panel, subject) != shown || strings.Contains(panel, "this exact code") == shown {
			t.Errorf("%s:\n%s", tool, panel)
		}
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

// Call 3 is on screen when call 1 is queued before it: a key answers call 3.
func TestDecisionKeyAnswersTheShownRequest(t *testing.T) {
	for _, tc := range []struct {
		key      string
		redrawn  bool
		approved bool
		grants   int
	}{{"y", false, true, 0}, {"y", true, true, 0}, {"a", false, true, 1}, {"a", true, true, 1}, {"n", false, false, 0}, {"n", true, false, 0}} {
		ctx, cancel := context.WithCancel(context.Background())
		broker := approval.NewBroker()
		m := newTestModelWithQueue(ctx, broker)
		m.grants = approval.NewStore(filepath.Join(t.TempDir(), "grants.json"))
		m.grants.SetWorkspace("/repo/a")
		batch, third := time.Now(), make(chan error, 1)
		go func() {
			_, err := broker.RequestApproval(approval.WithCall(ctx, "call-3", batch, 2), approval.Request{Tool: "shell", Tier: "code_execution", Subject: "git clean -fd"})
			third <- err
		}()
		waitForQueueLen(t, m.approvalQueue, 1)
		m.View()
		m.updateKey(testTextKey("x")) //nolint:errcheck // a key keeps the panel on call 3
		go func() {
			_, _ = broker.RequestApproval(approval.WithCall(ctx, "call-1", batch, 0), approval.Request{Tool: "shell", Tier: "code_execution", Subject: "make install"})
		}()
		waitForQueueLen(t, m.approvalQueue, 2)
		if tc.redrawn {
			m.View()
		}
		m.approvals.quietUntil = time.Time{} // settled
		m.updateKey(testTextKey(tc.key))     //nolint:errcheck
		left, grants := m.approvalQueue.Snapshot(), m.grants.List()
		if len(left) != 1 || left[0].Pending.CallID != "call-1" || (<-third == nil) != tc.approved {
			t.Fatalf("%+v: the key did not answer the shown request, left: %+v", tc, left)
		}
		if len(grants) != tc.grants || tc.grants == 1 && grants[0].ArgPattern != "git clean *" {
			t.Fatalf("%+v: grants = %+v", tc, grants)
		}
		cancel()
	}
}

func TestDecisionKeyIgnoresARequestThatWasNotDrawn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broker := approval.NewBroker()
	m := newTestModelWithQueue(ctx, broker)
	ask := func() { _, _ = broker.RequestApproval(ctx, approval.Request{Tool: "shell"}) }
	go ask()
	waitForQueueLen(t, m.approvalQueue, 1)
	m.View()
	m.approvalQueue.Decide(m.approvals.selected, approval.Decision{}) // answered elsewhere
	go ask()
	waitForQueueLen(t, m.approvalQueue, 1)
	m.updateKey(testTextKey("y")) //nolint:errcheck
	if m.approvalQueue.Len() != 1 {
		t.Fatal("the key answered a request that was never on screen")
	}
}

// Only a key after some quiet decides: running text and a key meant for what
// stood there before do not.
func TestDecisionKeysNeedQuiet(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broker := approval.NewBroker()
	m := newTestModelWithQueue(ctx, broker)
	m.grants = approval.NewStore(filepath.Join(t.TempDir(), "grants.json"))
	m.grants.SetWorkspace("/repo/a")
	clock := time.Now()
	m.approvals.now = func() time.Time { return clock }
	ask := func(want int) {
		go func() { _, _ = broker.RequestApproval(ctx, approval.Request{Tool: "shell", Subject: "git clean -fd"}) }()
		waitForQueueLen(t, m.approvalQueue, want)
	}
	pace := 120 * time.Millisecond
	press := func(keys string, left int) {
		t.Helper()
		for _, r := range keys {
			clock = clock.Add(pace)
			m.updateKey(testTextKey(string(r))) //nolint:errcheck
			m.View()
		}
		if got := m.approvalQueue.Len(); got != left {
			t.Fatalf("%d requests left after %q, want %d", got, keys, left)
		}
	}
	quiet := func() { clock = clock.Add(textSettle) }

	press("p3 one", 0)
	m.updateKey(testKey(tea.KeyEnter)) //nolint:errcheck
	m.input.SetValue("draft")
	ask(1)
	m.View()
	for _, pace = range []time.Duration{400 * time.Millisecond, 120 * time.Millisecond} {
		for _, text := range []string{"yes please", "any", "banana", "Yes, No"} {
			press(text, 1)
		}
	}
	if m.input.Value() != "draft" || len(m.grants.List()) != 0 {
		t.Fatalf("input = %q, grants = %+v", m.input.Value(), m.grants.List())
	}
	ask(2)
	quiet()
	m.View()
	press("y", 2) // the panel has just changed
	quiet()
	press("yy", 1)
	quiet()
	press("n", 0)
	ask(1)
	ask(2)
	ask(3)
	m.View()
	quiet()
	pace = 400 * time.Millisecond
	press("yyy", 0) // one answer after the other needs no long wait

	ask(1)
	ask(2)
	m.View()
	quiet()
	ask(3)
	press("Y", 1) // the third was not drawn
}

// Calls arrive in any order; the panel starts with the first of the step.
func TestPanelStartsWithTheFirstCallOfAStep(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broker := approval.NewBroker()
	m := newTestModelWithQueue(ctx, broker)
	batch, answered := time.Now(), make(chan string, 3)
	for n, call := range []int{3, 1, 2} {
		go func() {
			id := fmt.Sprint(call)
			_, _ = broker.RequestApproval(approval.WithCall(ctx, id, batch, call), approval.Request{Tool: "shell"})
			answered <- id
		}()
		waitForQueueLen(t, m.approvalQueue, n+1)
		m.View()
	}
	for _, want := range []string{"1", "2", "3"} {
		settlePanel(m)
		m.updateKey(testTextKey("y")) //nolint:errcheck
		if got := <-answered; got != want {
			t.Fatalf("y answered call %s, want %s", got, want)
		}
	}
}

// A panel that moved by itself, or is scrolled out of view, was not read yet.
func TestDecisionKeyWaitsForAPanelTheUserHasSeen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broker := approval.NewBroker()
	m := newTestModelWithQueue(ctx, broker)
	clock := time.Now()
	batch := clock
	m.approvals.now = func() time.Time { return clock }
	ask := func(call, want int) {
		go func() {
			_, _ = broker.RequestApproval(approval.WithCall(ctx, fmt.Sprint(call), batch, call), approval.Request{Tool: "shell"})
		}()
		waitForQueueLen(t, m.approvalQueue, want)
		m.View()
	}
	press := func(after time.Duration, left int) {
		t.Helper()
		clock = clock.Add(after)
		m.updateKey(testTextKey("y")) //nolint:errcheck
		if got := m.approvalQueue.Len(); got != left {
			t.Fatalf("%d requests left, want %d", got, left)
		}
	}
	explained := func(want bool) {
		t.Helper()
		if got := strings.Contains(ansi.Strip(m.View().Content), "did not count"); got != want {
			t.Fatalf("said that the key did not count = %v, want %v", got, want)
		}
	}
	ask(2, 1)
	clock = clock.Add(2 * time.Second)
	ask(1, 2) // takes the place of call 2
	press(400*time.Millisecond, 2)
	explained(true)
	press(textSettle, 1)
	explained(false)
	press(400*time.Millisecond, 0)

	for range 60 {
		m.chatLog.Append(message{role: "tool", text: "line"})
	}
	m.syncChatViewport(true)
	m.updateKey(testKey(tea.KeyPgUp)) //nolint:errcheck
	if !m.userScrolled {
		t.Fatal("the chat did not scroll up")
	}
	ask(3, 1)
	press(1200*time.Millisecond, 1)
	if m.userScrolled {
		t.Fatal("the key did not bring the panel into view")
	}
	press(textSettle, 0)
}

func TestApprovalDetailsNameTheCommandOnce(t *testing.T) {
	req := approval.Request{Tool: "shell", Subject: "touch a", Summary: "Run touch a", Reason: "touch is a write command", Details: "Command: touch a"}
	if got := strings.Join(approvalDetailLines(req, 100), "\n"); strings.Count(got, "touch a") != 1 || !strings.Contains(got, req.Reason) {
		t.Fatalf("details repeat the command or lose the reason:\n%s", got)
	}
}

func TestShellApprovalShowsItsReason(t *testing.T) {
	req := approval.Request{Tool: "shell", Subject: "touch a", Summary: "Create a\nReason: none", Reason: "touch is a write command"}
	if got := strings.Join(approvalWhyLines(drawableRequest(req), req.Subject, 12, 100), "\n"); !strings.Contains(got, "Reason: "+req.Reason) || strings.Count(got, "\n") != 1 {
		t.Fatalf("want the summary on one line and the reason below it, got:\n%s", got)
	}
	req.Reason = strings.Repeat("reason ", 100)
	if lines := approvalWhyLines(drawableRequest(req), req.Subject, 4, 40); len(lines) != 4 || !strings.Contains(lines[3], "… (v for full)") {
		t.Fatalf("a long reason must be cut with a mark, got:\n%s", strings.Join(lines, "\n"))
	}
}

func TestOpenDetailsMakeRoomForALongCommand(t *testing.T) {
	command := strings.Repeat("echo a-line-of-a-long-command\n", 20) + "echo end"
	req := approval.Request{Tool: "shell", Subject: command, Details: "Command: " + command}
	if closed := ansi.Strip(panelFor(false, 100, req)); !strings.Contains(closed, "(v for full)") || !strings.Contains(closed, "v details") {
		t.Errorf("closed:\n%s", closed)
	}
	open := ansi.Strip(panelFor(true, 100, req))
	if strings.Contains(open, "(v for full)") || !strings.Contains(open, "v hide details") {
		t.Errorf("open:\n%s", open)
	}
	if preview, _, _ := strings.Cut(open, "Details:"); strings.Count(preview, "echo") != 2 {
		t.Errorf("want two rows of the command above the details:\n%s", open)
	}
	small := renderApprovalQueuePanel([]approval.QueueItem{{Pending: approval.Pending{Request: req}}}, 0, true, 0, 2, defaultKeyMap(false), help.New(), 100)
	if preview, _, _ := strings.Cut(ansi.Strip(small), "Details:"); strings.Count(preview, "echo") != 2 {
		t.Errorf("want two rows of the command in a small window:\n%s", small)
	}
	// Not in the details, so the panel is the only place that shows it.
	req.Details = "Server: x"
	if open := ansi.Strip(panelFor(true, 100, req)); strings.Count(open, "echo") < 5 {
		t.Errorf("open, command not in the details:\n%s", open)
	}
}
