package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/tools/core/sandbox"
)

// A path the sandbox does not mount reads as missing or read-only; the result
// says that it is outside the project.
func TestOutsidePathNamesTheReason(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("namespace sandbox unavailable")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	base := t.TempDir()
	root, granted := filepath.Join(base, "project"), filepath.Join(base, "granted")
	for _, dir := range []string{root, granted} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	up := strings.TrimSuffix(strings.Repeat("../", 20), "/")
	for line, outside := range map[string]string{
		"cat " + home + "/some-notes.txt":  home + "/some-notes.txt",
		"touch " + home + "/some-notes":    home + "/some-notes",
		"echo a > " + home + "/some-notes": home + "/some-notes",
		"ls " + up + "/elsewhere":          "/elsewhere",
		"touch /usr/some-notes":            "/usr/some-notes",
		"cat missing.txt":                  "",
		"cat " + root + "/missing.txt":     "",
		"cat /tmp/missing.txt":             "",
		"cat /usr/missing.txt":             "",
		"touch " + granted + "/a":          "",
		"mkdir d; cd d && cat ../missing":  "",
		"cat " + root + "/../granted/none": "",
	} {
		plan := preparedShellCommand{workspaceRoot: root, cwd: root, roots: []string{root}, grantedRO: []string{granted}, commands: []string{"cat"}, command: "cat", line: line, isolateEnv: true, timeoutMS: 10000, maxOutputBytes: 20000}
		out, err := runPreparedShellCommand(nil, context.Background(), plan)
		if err == nil {
			t.Fatalf("%s: succeeded", line)
		}
		want := outside + " is outside the project (" + root + ")"
		if got := strings.Contains(out, "is outside the project"); got != (outside != "") || got && (!strings.Contains(out, want) || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s:\n%s\nerr %v, want outside = %q", line, out, err, outside)
		}
	}
}
