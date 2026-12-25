package sandbox

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestCommandRunsInNestedUserNamespace(t *testing.T) {
	if !Available() {
		t.Skip("namespace sandboxing is unavailable")
	}
	if os.Getuid() == 0 {
		t.Skip("root maps to 0 at every level")
	}
	ws := t.TempDir()
	plan := Plan{RO: []string{"/usr", "/bin", "/lib", "/lib64"}, RW: []string{ws}, CommandPath: "/bin/sh"}
	cmd, cleanup, err := Command(t.Context(), DedupPlan(plan), ws, []string{"-c", "cat /proc/self/uid_map"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	cmd.Dir, cmd.Env = ws, []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	out, err := cmd.CombinedOutput()
	// Uid 0 of the namespace around it, not the caller's uid.
	if got := strings.Fields(string(out)); err != nil || !slices.Equal(got, []string{"0", "0", "1"}) {
		t.Fatalf("uid_map = %q, err %v", out, err)
	}
}
