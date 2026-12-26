package agentui

import (
	"context"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/invokr-agent/invokr/capability/approval"
)

// typeKeys sends the keys faster than answerHold, then what their commands return.
func typeKeys(m *model, keys ...tea.KeyPressMsg) {
	var cmds []tea.Cmd
	for _, k := range keys {
		_, cmd := m.Update(k)
		cmds = append(cmds, cmd)
	}
	for _, cmd := range cmds {
		if cmd == nil {
			continue
		}
		if msg, ok := cmd().(*heldKey); ok {
			m.Update(msg)
		}
	}
}

func textKeys(text string) (keys []tea.KeyPressMsg) {
	for _, r := range text {
		keys = append(keys, testTextKey(string(r)))
	}
	return keys
}

func TestTextTypedAtAnApprovalIsNoAnswer(t *testing.T) {
	enter, down := testKey(tea.KeyEnter), testKey(tea.KeyDown)
	for name, tc := range map[string]struct {
		keys         []tea.KeyPressMsg
		left, grants int
		input        string
	}{
		"n text":         {textKeys("no wait, what is that"), 2, 0, "no wait, what is that"},
		"y text":         {textKeys("yes but not in this folder"), 2, 0, "yes but not in this folder"},
		"a text":         {textKeys("and why?"), 2, 0, "and why?"},
		"Y text":         {textKeys("You first"), 2, 0, "You first"},
		"N text":         {textKeys("Never"), 2, 0, "Never"},
		"text, enter":    {append(textKeys("no"), enter), 2, 0, "no"},
		"corrected":      {append(textKeys("nov"), testKey(tea.KeyBackspace)), 2, 0, "no"},
		"another key":    {append(textKeys("y"), down), 2, 0, ""},
		"y":              {textKeys("y"), 1, 0, ""},
		"a":              {textKeys("a"), 1, 1, ""},
		"n":              {textKeys("n"), 1, 0, ""},
		"Y":              {textKeys("Y"), 0, 0, ""},
		"pressed twice":  {textKeys("yy"), 1, 0, ""},
		"y, enter":       {append(textKeys("y"), enter), 1, 0, ""},
		"second request": {append([]tea.KeyPressMsg{down}, textKeys("no wait")...), 2, 0, "no wait"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			broker := approval.NewBroker()
			m := newTestModelWithQueue(ctx, broker)
			m.grants = approval.NewStore(filepath.Join(t.TempDir(), "grants.json"))
			m.grants.SetWorkspace("/repo/a")
			for n := range 2 {
				go broker.RequestApproval(ctx, approval.Request{Tool: "shell", Tier: "code_execution", Subject: "git clean -fd"}) //nolint:errcheck
				waitForQueueLen(t, m.approvalQueue, n+1)
			}
			settlePanel(m)
			if name == "second request" {
				typeKeys(m, tc.keys[0])
				settlePanel(m)
				tc.keys = tc.keys[1:]
			}
			typeKeys(m, tc.keys...)
			if left, grants := m.approvalQueue.Len(), len(m.grants.List()); left != tc.left || grants != tc.grants || m.input.Value() != tc.input {
				t.Fatalf("%d requests and %d grants, want %d and %d; input = %q, want %q", left, grants, tc.left, tc.grants, m.input.Value(), tc.input)
			}
			if tc.input != "" { // the request is still open for an answer
				settlePanel(m)
				typeKeys(m, textKeys("n")...)
				if m.approvalQueue.Len() != 1 || m.input.Value() != tc.input {
					t.Fatalf("n after the text: %d requests, input = %q", m.approvalQueue.Len(), m.input.Value())
				}
			}
		})
	}
}

// A held letter must not answer for a request that came up after it.
func TestHeldKeyIsDroppedWhenThePanelChanges(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broker := approval.NewBroker()
	m := newTestModelWithQueue(ctx, broker)
	ask := func(want int) {
		go broker.RequestApproval(ctx, approval.Request{Tool: "shell"}) //nolint:errcheck
		waitForQueueLen(t, m.approvalQueue, want)
	}
	ask(1)
	settlePanel(m)
	_, cmd := m.Update(testTextKey("Y"))
	ask(2)
	m.syncChatViewport(true)
	m.Update(cmd())
	if m.approvalQueue.Len() != 2 || !m.approvals.tooEarly {
		t.Fatalf("%d requests left, want 2; said so = %v", m.approvalQueue.Len(), m.approvals.tooEarly)
	}
}
