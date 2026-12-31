package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
)

func TestDenyRuleMayNameALink(t *testing.T) {
	calls := [][2]string{
		{"read", `{"paths":["%"]}`},
		{"edit", `{"path":"%","content":"x"}`},
		{"apply_patch", `{"patch":"*** Begin Patch\n*** Update File: %\n@@\n-hidden\n+x\n*** End Patch"}`},
	}
	for _, pattern := range []string{"lnk/*", "ROOT/lnk/*", "./lnk/s.txt"} {
		for _, path := range []string{"lnk/s.txt", "./lnk/s.txt", "lnk//s.txt", "lnk/../lnk/s.txt", "ROOT/lnk/s.txt", "ROOT/./lnk/s.txt", "/lnk/s.txt"} {
			for _, call := range calls {
				c, a, root, _ := ruleCaller(t, approval.Auto, true, pattern, call[0])
				file := filepath.Join(root, "real", "s.txt")
				if err := errors.Join(os.Mkdir(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(hiddenText), 0o600), os.Symlink("real", filepath.Join(root, "lnk"))); err != nil {
					t.Fatal(err)
				}
				var refusal *approval.DeniedError
				args := strings.Replace(call[1], "%", strings.Replace(path, "ROOT", root, 1), 1)
				if out, err := callWrapped(t, c, call[0], args); !errors.As(err, &refusal) || len(a.requests) != 0 {
					t.Errorf("rule %s: %s %s: %q, err = %v", pattern, call[0], path, out, err)
				}
				if data, err := os.ReadFile(file); err != nil || string(data) != hiddenText {
					t.Errorf("rule %s: %s %s wrote %q, %v", pattern, call[0], path, data, err)
				}
			}
		}
	}
}

// The name as written is for denials: a grant covers the file the prompt shows.
func TestAllowRuleForALinkCoversNothing(t *testing.T) {
	c, a, _, _ := ruleCaller(t, approval.Manual, false, "file-link", "edit")
	if _, err := callWrapped(t, c, "edit", `{"path":"file-link","content":"x"}`); err != nil || len(a.requests) != 1 {
		t.Fatalf("err = %v, asked %d times", err, len(a.requests))
	}
}

func TestAddFileNeedsNoReading(t *testing.T) {
	c, _, root, _ := ruleCaller(t, approval.Auto, true, "new.txt", "read")
	if _, err := callWrapped(t, c, "apply_patch", `{"patch":"*** Begin Patch\n*** Add File: new.txt\n+text\n*** End Patch"}`); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "new.txt")); err != nil || string(data) != "text" {
		t.Fatalf("new.txt = %q, %v", data, err)
	}
}
