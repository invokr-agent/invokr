package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSecretsBelowAHomeWithGlobCharacters(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, `a[b*?\c`)
	t.Setenv("INVOKR_HOME", home)
	want := []string{"config.json", "gh/hosts.yml", "git-identity.key", "toolbox/x/.secrets.json"}
	for _, name := range want {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := SecretsBelow(home)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
