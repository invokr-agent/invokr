package runtime

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/invokr-agent/invokr/clients"
	"github.com/invokr-agent/invokr/config"
)

// TestReasoningLevelSurvivesNewSessions: /clear, resume and a restart each open
// a new session, and each has to start on the level chosen for the model.
func TestReasoningLevelSurvivesNewSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("INVOKR_HOME", home)
	server := httptest.NewServer(http.HandlerFunc(http.NotFound))
	defer server.Close()
	if err := config.SetSetupFields(config.DefaultConfigPath(), server.URL, "m", false); err != nil {
		t.Fatal(err)
	}
	start := func() Services {
		app, err := config.LoadDefaultFileWithProfile("")
		if err != nil {
			t.Fatal(err)
		}
		app.Workspace.Root = t.TempDir()
		rt, err := Bootstrap(app, Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rt.Cleanup() })
		return rt.Services()
	}
	type leveled interface {
		SetReasoningEffort(string) error
		ReasoningEffort() clients.ReasoningState
	}
	first := start()
	if err := first.Session.(leveled).SetReasoningEffort("high"); err != nil {
		t.Fatal(err)
	}
	cleared, err := first.NewAgentSession()
	if err != nil {
		t.Fatal(err)
	}
	resumed, _, err := first.NewChatSession("resumed")
	if err != nil {
		t.Fatal(err)
	}
	for name, session := range map[string]any{"/clear": cleared.Session, "resume": resumed, "restart": start().Session} {
		if got := session.(leveled).ReasoningEffort().Level; got != "high" {
			t.Errorf("after %s: level = %q, want high", name, got)
		}
	}
	t.Setenv("INVOKR_REASONING_EFFORT", "low")
	if got := start().Session.(leveled).ReasoningEffort().Level; got != "low" {
		t.Errorf("with INVOKR_REASONING_EFFORT=low: level = %q", got)
	}
}
