package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/runtime"
	"github.com/invokr-agent/invokr/tools/core"
	"go.uber.org/zap"
)

// flagSpyRuntime answers exec from a fake session and hands the check the
// tool specs a real bootstrap would have registered.
type flagSpyRuntime struct {
	session *execFakeSession
	specs   []core.ToolSpec
}

func (r *flagSpyRuntime) Services() runtime.Services {
	return runtime.Services{
		App:       config.AppConfig{}.WithDefaults(),
		Events:    events.NewOrderedDispatcher(nil),
		Approvals: approval.NewBroker(),
		Session:   r.session,
		Logger:    zap.NewNop(),
		ToolSpecs: r.specs,
	}
}

func (r *flagSpyRuntime) Cleanup() error { return nil }

// execFlagNames runs `invokr exec <args> hi` through the real command tree and
// reports what the fake session saw.
func execFlagNames(t *testing.T, args ...string) (string, error) {
	t.Helper()
	session := &execFakeSession{id: "s1", message: "done"}
	root, _ := newRootCmd(config.AppConfig{}, func(config.AppConfig, runtime.Options) (commandRuntime, error) {
		return &flagSpyRuntime{session: session, specs: []core.ToolSpec{{Name: "shell"}, {Name: "read"}}}, nil
	})
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"exec"}, args...))
	return session.seen, root.Execute()
}

func TestExecToolsFlagQueriesTheModel(t *testing.T) {
	seen, err := execFlagNames(t, "--tools", "shell,read", "hi")
	if err != nil {
		t.Fatalf("--tools shell,read: %v", err)
	}
	if seen != "hi" {
		t.Fatalf("session saw %q, want the prompt", seen)
	}
}

func TestExecToolsFlagTypoNamesTheToolAndSendsNothing(t *testing.T) {
	seen, err := execFlagNames(t, "--tools", "raed", "hi")
	if err == nil {
		t.Fatal("--tools raed: want an error")
	}
	if !strings.Contains(err.Error(), "raed") {
		t.Fatalf("error = %q, want it to name raed", err)
	}
	if seen != "" {
		t.Fatalf("session saw %q, want no chat request", seen)
	}
}

func TestExecToolsFlagAcceptsPresets(t *testing.T) {
	for _, preset := range []string{"minimal", "none"} {
		seen, err := execFlagNames(t, "--tools", preset, "hi")
		if err != nil {
			t.Fatalf("--tools %s: %v", preset, err)
		}
		if seen != "hi" {
			t.Fatalf("--tools %s: session saw %q, want the prompt", preset, seen)
		}
	}
}

func TestExecAllowFlagQueriesTheModel(t *testing.T) {
	seen, err := execFlagNames(t, "--allow", "write,network", "hi")
	if err != nil {
		t.Fatalf("--allow write,network: %v", err)
	}
	if seen != "hi" {
		t.Fatalf("session saw %q, want the prompt", seen)
	}
}

func TestExecAllowFlagTypoNamesTheTierAndSendsNothing(t *testing.T) {
	seen, err := execFlagNames(t, "--allow", "raed-only", "hi")
	if err == nil {
		t.Fatal("--allow raed-only: want an error")
	}
	if !strings.Contains(err.Error(), "raed-only") {
		t.Fatalf("error = %q, want it to name raed-only", err)
	}
	if seen != "" {
		t.Fatalf("session saw %q, want no chat request", seen)
	}
}
