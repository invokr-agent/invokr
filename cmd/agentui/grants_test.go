package agentui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/help"
	"github.com/charmbracelet/x/ansi"

	"github.com/invokr-agent/invokr/capability/approval"
)

func TestAddGrantRejectsNonFiniteHours(t *testing.T) {
	m := &model{grants: approval.NewStore("")}
	for _, hours := range []string{"NaN", "+Inf", "0", "-1", "721"} {
		out := m.addRule([]string{"shell", hours, "git status*"}, false)
		if !strings.Contains(out, "rule duration must be") {
			t.Fatalf("hours=%s: expected rejection, got %q", hours, out)
		}
	}
	if got := m.grants.List(); len(got) != 0 {
		t.Fatalf("expected no grants stored, got %d", len(got))
	}
}

func TestAddGrantStripsSurroundingQuotes(t *testing.T) {
	m := &model{grants: approval.NewStore("")}
	for _, arg := range []string{"'git status*'", `"git status*"`} {
		out := m.addRule([]string{"shell", "2", arg}, false)
		if !strings.Contains(out, `allowed shell "git status*"`) {
			t.Fatalf("arg=%s: got %q", arg, out)
		}
	}
	for _, g := range m.grants.List() {
		if g.ArgPattern != "git status*" {
			t.Fatalf("stored pattern = %q", g.ArgPattern)
		}
	}
}

func TestAddGrantAllowsShellAndRefusesCodeInterpreter(t *testing.T) {
	m := &model{grants: approval.NewStore("")}
	if out := m.addRule([]string{"shell", "2", "git status*"}, false); !strings.HasPrefix(out, "allowed shell") {
		t.Fatalf("shell must be grantable, got %q", out)
	}
	for _, tool := range []string{"code_interpreter", "create_tool", "delegate_task"} {
		if out := m.addRule([]string{tool, "2", "print-hello*"}, false); !strings.Contains(out, "cannot be covered by a standing grant") {
			t.Fatalf("%s: expected refusal, got %q", tool, out)
		}
	}
}

// "always" on an installed tool stores what the key line showed, and that covers the same call only.
func TestAlwaysAllowCoversTheSameToolCall(t *testing.T) {
	store := approval.NewStore("")
	store.SetWorkspace("/project")
	m := newModel(t.Context(), &fakeSession{}, nil, approval.NewApprovalQueue(t.Context(), approval.NewBroker()), nil, false, nil, nil)
	m.grants = store
	req := approval.Request{Tool: "calculate", Tier: "read", Subject: `{"expression":"2+2"}`, PolicyChecked: true}
	shown, err := grantPattern(req)
	if err != nil {
		t.Fatal(err)
	}
	m.alwaysAllow(req)
	if got := store.List(); len(got) != 1 || got[0].ArgPattern != shown {
		t.Fatalf("stored %+v, shown %q", got, shown)
	}
	if text := m.chatLog.messages[0].text; !strings.Contains(text, "exactly these arguments") || strings.Contains(text, "2+2") {
		t.Errorf("chat line = %q", text)
	}
	if _, ok := store.Match(req); !ok {
		t.Error("the same call asks again")
	}
	always := req
	always.AlwaysAsk = true
	if _, err := grantPattern(always); err == nil {
		t.Error("an always_ask tool is offered always")
	}
	if _, ok := store.Match(always); ok {
		t.Error("a grant answers for an always_ask tool")
	}
	req.Subject = `{"expression":"3+3"}`
	if _, ok := store.Match(req); ok {
		t.Error("the grant covers other arguments")
	}
}

func TestAlwaysAllowNamesWhyArgumentsAreRefused(t *testing.T) {
	for _, args := range []string{`{"q":"a\\nb"}`, `{"q":"a&b"}`, `{"q":"$x"}`, `{"path":"../x"}`, `{"q":"é"}`, `{"q":"2*3"}`} {
		if _, err := grantPattern(approval.Request{Tool: "t", Subject: args}); err == nil || !strings.Contains(err.Error(), "these arguments") {
			t.Errorf("%s: %v", args, err)
		}
	}
}

func TestApprovalPanelKeepsLongArgumentsShort(t *testing.T) {
	req := approval.Request{Tool: "t", Subject: `{"q":"` + strings.Repeat("word ", 1200) + `"}`}
	panel := renderApprovalQueuePanel([]approval.QueueItem{{Pending: approval.Pending{Request: req}}}, 0, false, 0, approvalDetailHeight, defaultKeyMap(false), help.New(), 100)
	if rows := strings.Count(panel, "\n"); rows > 20 || !strings.Contains(ansi.Strip(panel), "exactly these arguments") {
		t.Fatalf("%d rows:\n%s", rows, panel)
	}
}
