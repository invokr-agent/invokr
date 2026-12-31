package code_interpreter

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
)

func TestContainerMasksInvokrSecrets(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".invokr")
	t.Setenv("INVOKR_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "gh"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", "gh/hosts.yml"} {
		if err := os.WriteFile(filepath.Join(home, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	argv, err := BuildContainerArgv(prepared{roots: []string{root}, cfg: config.CodeInterpreterConfig{ContainerImage: "python"}})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(argv, "--tmpfs") { // podman fills one with the directory it covers
		t.Errorf("tmpfs in %v", argv)
	}
	for _, want := range []string{"-v /dev/null:" + home + "/gh/hosts.yml:ro ", "-v /dev/null:" + home + "/config.json:ro "} {
		if !strings.Contains(strings.Join(argv, " "), want) {
			t.Errorf("no %q in %v", want, argv)
		}
	}
}
