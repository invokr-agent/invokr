package apply_patch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/system/workspace"
)

// read shows U+FFFD for bytes that are not UTF-8; written back, it would
// replace the real ones.
func TestPatchRefusesReplacementCharactersInAFileThatIsNotUTF8(t *testing.T) {
	const latin1, broken = "name = caf\xe9\nend\n", "*** Update File: a.txt\n@@\n-end\n+name = caf\uFFFD\n+end\n"
	for name, tc := range map[string]struct {
		file, patch string
		refused     bool
	}{
		"added line":           {latin1, broken, true},
		"delete and add":       {latin1, "*** Delete File: a.txt\n*** Add File: a.txt\n+name = caf\uFFFD\n", true},
		"other lines":          {latin1, "*** Update File: a.txt\n@@\n-end\n+done\n", false},
		"the file is UTF-8":    {"end\n", broken, false},
		"character is its own": {"\xe9\n\uFFFD\nend\n", "*** Update File: a.txt\n@@\n-end\n+done\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "a.txt")
			if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			ops, _, err := parseApplyPatchText("*** Begin Patch\n" + tc.patch + "*** End Patch")
			if err != nil {
				t.Fatal(err)
			}
			_, err = planPatchChanges(ops, workspace.NewWorkspacePolicy(config.WorkspaceConfig{Root: root}))
			if refused := err != nil && strings.Contains(err.Error(), "not UTF-8"); refused != tc.refused || (err != nil) != tc.refused {
				t.Fatalf("err = %v, want refused %v", err, tc.refused)
			}
		})
	}
}
