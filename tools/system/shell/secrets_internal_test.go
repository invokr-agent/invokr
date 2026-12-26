package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/core/sandbox"
	"github.com/invokr-agent/invokr/tools/system/workspace"
)

// The plan is built from the real config defaults, which add the spill
// directory inside the Invokr home as a read-only root.
func TestShellLinesDoNotReadInvokrSecrets(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("namespace sandboxing is unavailable")
	}
	parent, other := t.TempDir(), t.TempDir()
	t.Setenv("HOME", parent)
	t.Setenv("INVOKR_HOME", "")
	home := config.InvokrHomeDir()
	for name, text := range map[string]string{"../note.txt": "NOTE", "spill/s/1.txt": "SPILL", "git-identity.key": "SECRET", "gh/hosts.yml": "SECRET", "config.json": "SECRET"} {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, root := range []string{parent, other} { // Auto asks for protected paths that do not exist.
		for _, dir := range []string{".invokr", ".git/hooks", ".git/config"} {
			if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name, root string
		rw, ro     []string
	}{{"workspace above", parent, nil, nil}, {"write grant above", other, []string{parent}, nil}, {"read grant above", other, nil, []string{parent}}} {
		for _, mode := range []approval.Mode{approval.Manual, approval.Auto, approval.Plan} {
			cfg := config.AppConfig{Workspace: config.WorkspaceConfig{Root: tc.root}}.WithDefaults()
			wsp := workspace.NewWorkspacePolicy(cfg.Workspace)
			line := "cat " + parent + "/note.txt " + home + "/spill/s/1.txt " + home + "/git-identity.key " + home + "/gh/hosts.yml " + home + "/config.json"
			p := preparedShellCommand{line: line, commands: []string{"cat"}, tier: shellTierReadonly, mode: mode, cwd: tc.root, workspaceRoot: wsp.Root,
				roots: wsp.WritableRoots(), readonlyRoots: wsp.ReadOnlyRoots(), protected: wsp.ProtectedPaths(), grantedRW: tc.rw, grantedRO: tc.ro, isolateEnv: true, foreground: true}
			if len(p.readonlyRoots) == 0 {
				t.Fatal("the defaults have no read-only root")
			}
			spec, err := processSpec(p)
			if err != nil {
				t.Fatal(err)
			}
			spec.OutputLimit = 1 << 16
			res, err := core.RunProcess(t.Context(), spec)
			if !strings.HasPrefix(res.Stdout, "NOTE\nSPILL\n") || strings.Contains(res.Stdout, "SECRET") {
				t.Errorf("%s, %s: %q %q %v", tc.name, mode, res.Stdout, res.Stderr, err)
			}
		}
	}
}
