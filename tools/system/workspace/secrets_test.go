package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/invokr-agent/invokr/config"
)

func TestResolveRefusesInvokrSecrets(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "state") // no hidden component
	t.Setenv("INVOKR_HOME", home)
	for _, name := range []string{"git-identity.key", "gh/hosts.yml", "config.json", "spill/1.txt"} {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		p := NewWorkspacePolicy(config.WorkspaceConfig{Root: root})
		if _, err := p.Resolve("state/" + name); (err == nil) != (name == "spill/1.txt") {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := p.Resolve("/state/" + name); (err == nil) != (name == "spill/1.txt") {
			t.Errorf("rebased %s: %v", name, err)
		}
	}
}
