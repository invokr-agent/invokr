package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
)

// secretHome fills an Invokr home at its default place below a new directory,
// which also holds note.txt.
func secretHome(t *testing.T) (parent, home string) {
	t.Helper()
	parent = t.TempDir()
	t.Setenv("HOME", parent)
	t.Setenv("INVOKR_HOME", "")
	home = config.InvokrHomeDir()
	for name, text := range map[string]string{
		"../note.txt": "NOTE", "spill/s/1.txt": "SPILL", "git-identity.key": "SECRET-key", "gh/hosts.yml": "SECRET-gh",
		"config.json": "SECRET-config", "config.json.bak": "SECRET-bak", "toolbox/a/.secrets.json": "SECRET-a", "toolbox/b/.secrets.json": "SECRET-b",
		"backup/config.json": "SECRET-sub", "toolbox/b/.secrets.json.1.tmp": "SECRET-tmp", "../tools/c/.secrets.json": "SECRET-custom",
	} {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	config.ToolboxDirInUse.Store(filepath.Join(parent, "tools"))
	t.Cleanup(func() { config.ToolboxDirInUse.Store("") })
	return parent, home
}

// Every namespace tool builds its command here, whichever paths its plan mounts.
func TestSandboxMasksInvokrSecrets(t *testing.T) {
	if !Available() {
		t.Skip("namespace sandboxing is unavailable")
	}
	parent, home := secretHome(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(parent, link); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(home, "toolbox", "a")
	for name, tc := range map[string]struct {
		plan Plan
		dir  string
		want string
	}{
		"writable root above (shell, tmux)":      {Plan{RW: []string{parent}, RO: []string{filepath.Join(home, "spill")}, Sealed: []string{home}}, parent, "NOTE SPILL"},
		"read-only root above (interpreter)":     {Plan{RO: []string{parent}}, parent, "NOTE SPILL"},
		"root through a symlink":                 {Plan{RW: []string{link}}, link, "NOTE SPILL"},
		"tool below a workspace above (toolbox)": {Plan{RO: []string{tool}, RW: []string{parent}}, parent, "NOTE SECRET-a SPILL"},
		"the home itself":                        {Plan{RW: []string{home}}, home, "SPILL"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.plan.RO = append(tc.plan.RO, "/usr", "/bin", "/lib", "/lib64")
			tc.plan.CommandPath = "/bin/sh"
			cmd, cleanup, err := Command(t.Context(), DedupPlan(tc.plan), tc.dir, []string{"-c", "grep -rhoE 'SECRET-[a-z]+|SPILL|NOTE' . | sort | tr '\\n' ' '"})
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			cmd.Dir, cmd.Env = tc.dir, []string{"PATH=/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if got := strings.TrimSpace(string(out)); err != nil || got != tc.want {
				t.Fatalf("read %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}
