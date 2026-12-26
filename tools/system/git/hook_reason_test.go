package git_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/core/sandbox"
)

func TestAHookQuestionGivesTheReason(t *testing.T) {
	repo := newRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	const patch = `*** Begin Patch\n*** Add File: %s\n+make\n*** End Patch`
	for _, tc := range []struct {
		tool, args string
		hook       bool
	}{
		{"edit", `{"path":".git/hooks/pre-commit","content":"make\n"}`, true},
		{"edit", `{"path":"hooks/pre-commit","content":"make\n"}`, false},
		{"apply_patch", `{"patch":"` + strings.Replace(patch, "%s", ".git/hooks/pre-push", 1) + `"}`, true},
		{"apply_patch", `{"patch":"` + strings.Replace(patch, "%s", "c.txt", 1) + `"}`, false},
		{"shell", `{"command":"echo make > .git/hooks/pre-commit"}`, true},
	} {
		a := &recordingApprover{}
		caller := tools.NewCaller(core.CallerDeps{Approver: a, App: config.AppConfig{Toolbox: config.ToolboxConfig{Dir: t.TempDir()},
			Workspace: config.WorkspaceConfig{Root: repo, AllowHiddenPaths: true}}})
		ctx, done := approval.NewPolicy(approval.Manual, false).Begin(context.Background(), approval.Request{Tool: tc.tool}, a)
		_, err := caller.HandleCall(ctx, &core.ToolCall{Name: tc.tool, Arguments: json.RawMessage(tc.args)})
		done()
		if len(a.asked) != 1 {
			t.Errorf("%s %s: asked %d times, err = %v", tc.tool, tc.args, len(a.asked), err)
			continue
		}
		if got := strings.Contains(a.asked[0].Reason, "git runs it later"); got != tc.hook {
			t.Errorf("%s %s: reason = %q", tc.tool, tc.args, a.asked[0].Reason)
		}
	}
}

func TestABlockedGitConfigSaysWhy(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("namespace sandbox unavailable")
	}
	caller := tools.NewCaller(core.CallerDeps{App: config.AppConfig{Toolbox: config.ToolboxConfig{Dir: t.TempDir()},
		Workspace: config.WorkspaceConfig{Root: newRepo(t)}}})
	ctx, done := approval.NewPolicy(approval.Auto, false).Begin(context.Background(), approval.Request{Tool: "shell"}, &recordingApprover{approve: true})
	defer done()
	out, err := caller.HandleCall(ctx, &core.ToolCall{Name: "shell", Arguments: json.RawMessage(`{"command":"git config user.name x"}`)})
	if err == nil || !strings.Contains(out, "invokr locks the git config") {
		t.Fatalf("out = %q, err = %v", out, err)
	}
}
