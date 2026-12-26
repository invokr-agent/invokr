package shell

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
)

// A new user's first go command finds its build cache: a missing folder is
// dropped from the mounts, so it is created, and nothing else is opened.
func TestSandboxPlanCreatesTheGoBuildCache(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	cache := filepath.Join(home, ".cache", "go-build")
	t.Setenv("GOCACHE", cache)
	plan := preparedShellCommand{workspaceRoot: root, cwd: root, roots: []string{root}, commands: []string{"ls"}}
	sandboxPlan("/bin/bash", plan)
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("a line without go touched the cache: %v", err)
	}
	plan.commands = []string{"go"}
	sb := sandboxPlan("/bin/bash", plan)
	if !slices.Contains(sb.RW, cache) || slices.Contains(sb.RW, home) || slices.Contains(sb.RW, filepath.Dir(cache)) {
		t.Fatalf("writable mounts = %v, want the build cache %s and nothing above it", sb.RW, cache)
	}
}

func TestPlanModeCreatesNoGoCacheInSources(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "cache")
	t.Setenv("GOCACHE", cache)
	sandboxPlan("/bin/bash", preparedShellCommand{mode: approval.Plan, workspaceRoot: root, cwd: root, roots: []string{root}, commands: []string{"go"}})
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("Plan mode wrote into the sources: %v", err)
	}
}
