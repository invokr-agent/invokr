package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
)

const hiddenText = "first\nhidden\n"

// denyCaller is an Auto-mode caller for a workspace with an extra root. That
// root holds secret.txt, which the tools in denied may not touch.
func denyCaller(t *testing.T, denied ...string) (c *Caller, a *modeTestApprover, root, extra string) {
	t.Helper()
	return ruleCaller(t, approval.Auto, true, "EXTRA/secret.txt", denied...)
}

// ruleCaller stores one rule per tool; ROOT and EXTRA in its pattern stand for
// the two workspace roots, each of which holds a secret.txt.
func ruleCaller(t *testing.T, mode approval.Mode, deny bool, pattern string, tools ...string) (c *Caller, a *modeTestApprover, root, extra string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	root, extra = filepath.Join(base, "work"), filepath.Join(base, "extra")
	err = errors.Join(err, os.Mkdir(root, 0o700), os.Mkdir(extra, 0o700),
		os.WriteFile(filepath.Join(root, "secret.txt"), []byte(hiddenText), 0o600),
		os.WriteFile(filepath.Join(extra, "secret.txt"), []byte(hiddenText), 0o600),
		os.Symlink(filepath.Join(extra, "secret.txt"), filepath.Join(root, "file-link")),
		os.Symlink(extra, filepath.Join(root, "dir-link")))
	store := approval.NewStore("")
	for _, tool := range tools {
		_, addErr := store.Add(approval.Grant{Deny: deny, Tool: tool, ArgPattern: strings.NewReplacer("ROOT", root, "EXTRA", extra).Replace(pattern), Scope: approval.ScopeGlobal, ExpiresAt: time.Now().Add(time.Hour)})
		err = errors.Join(err, addErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	p, a := approval.NewPolicy(mode, false), &modeTestApprover{}
	p.SetStore(store, nil)
	c = NewCaller(core.CallerDeps{Policy: p, Approver: a, App: config.AppConfig{Workspace: config.WorkspaceConfig{Root: root, ExtraRoots: []string{extra}}, Memory: config.MemoryConfig{Dir: t.TempDir()}}})
	t.Cleanup(c.Close)
	return c, a, root, extra
}

func TestDenyRuleMayNameAFileByEitherPath(t *testing.T) {
	for _, rule := range []struct {
		pattern      string
		files, other []string
	}{
		{"ROOT/secret.txt", []string{"secret.txt", "./secret.txt", "ROOT/secret.txt", "ROOT//secret.txt"}, []string{"EXTRA/secret.txt"}},
		{"ROOT/*", []string{"secret.txt"}, []string{"EXTRA/secret.txt"}},
		{"EXTRA/secret.txt", []string{"EXTRA/secret.txt", "file-link"}, []string{"secret.txt"}},
		{"secret.txt", []string{"secret.txt", "ROOT/secret.txt", "EXTRA/secret.txt", "file-link"}, nil},
	} {
		for i, path := range slices.Concat(rule.files, rule.other) {
			for _, call := range [][2]string{
				{"read", `{"paths":["%"]}`},
				{"lsp_test", `{"path":"%"}`},
				{"code_interpreter", `{"code":"pass","output_files":["%"]}`},
				{"edit", `{"path":"%","edits":[{"oldText":"hidden","newText":"x"}],"dry_run":true}`},
				{"apply_patch", `{"patch":"*** Begin Patch\n*** Update File: %\n@@\n-hidden\n+x\n*** End Patch","dry_run":true}`},
			} {
				c, a, root, extra := ruleCaller(t, approval.Auto, true, rule.pattern, call[0])
				c.RegisterNative(core.ToolSpec{Name: "lsp_test", Metadata: core.ReadWorkspaceMetadata("lsp", core.ToolCapabilities{ReadsWorkspace: true})}, func(context.Context, *core.ToolCall) (string, error) { return "ok", nil })
				path := strings.NewReplacer("ROOT", root, "EXTRA", extra).Replace(path)
				if call[0] == "code_interpreter" && filepath.IsAbs(path) {
					continue // it maps /tmp, where the test's folders are, to its own folder
				}
				var refusal *approval.DeniedError
				_, err := callWrapped(t, c, call[0], strings.Replace(call[1], "%", path, 1))
				if denied := errors.As(err, &refusal); denied != (i < len(rule.files)) || denied && len(a.requests) != 0 {
					t.Errorf("rule %s: %s %s: err = %v, asked %d times", rule.pattern, call[0], path, err, len(a.requests))
				}
			}
		}
	}
}

// The second name of a file is for denials: an allow rule covers what the
// approval panel shows and nothing more.
func TestAllowRuleIsNotWidenedByTheSecondPath(t *testing.T) {
	for _, tc := range []struct {
		pattern, path string
		asks          int
	}{
		{"secret.txt", "secret.txt", 0}, {"ROOT/secret.txt", "secret.txt", 1}, {"ROOT/*", "secret.txt", 1},
		{"EXTRA/secret.txt", "EXTRA/secret.txt", 0}, {"secret.txt", "EXTRA/secret.txt", 1}, {"secret.txt", "file-link", 1},
	} {
		for tool, args := range map[string]string{
			"edit":        `{"path":"%","content":"x"}`,
			"apply_patch": `{"patch":"*** Begin Patch\n*** Update File: %\n@@\n-hidden\n+x\n*** End Patch"}`,
		} {
			c, a, root, extra := ruleCaller(t, approval.Manual, false, tc.pattern, tool)
			path := strings.NewReplacer("ROOT", root, "EXTRA", extra).Replace(tc.path)
			if _, err := callWrapped(t, c, tool, strings.Replace(args, "%", path, 1)); err != nil || len(a.requests) != tc.asks {
				t.Errorf("rule %s: %s %s: err = %v, asked %d times, want %d", tc.pattern, tool, path, err, len(a.requests), tc.asks)
			}
		}
	}
}

func TestDenyRuleHoldsForEverySpellingOfAPath(t *testing.T) {
	c, a, root, extra := denyCaller(t, "read", "edit", "apply_patch")
	for _, path := range []string{
		extra + "/secret.txt", extra + "/./secret.txt", extra + "//secret.txt", extra + "/../extra/secret.txt",
		"../extra/secret.txt", "file-link", "dir-link/secret.txt", root + "/dir-link/secret.txt",
	} {
		for _, call := range [][2]string{
			{"read", `{"paths":["%"]}`},
			{"edit", `{"path":"%","edits":[{"oldText":"hidden","newText":"x"}]}`},
			{"edit", `{"path":"%","content":"x"}`},
			{"edit", `{"path":"%","delete":true}`},
			{"apply_patch", `{"patch":"*** Begin Patch\n*** Update File: %\n@@\n-hidden\n+x\n*** End Patch"}`},
			{"apply_patch", `{"patch":"*** Begin Patch\n*** Delete File: %\n*** End Patch"}`},
		} {
			args := strings.Replace(call[1], "%", path, 1)
			var refusal *approval.DeniedError
			if out, err := callWrapped(t, c, call[0], args); !errors.As(err, &refusal) || len(a.requests) != 0 {
				t.Errorf("%s %s: %q, err = %v, asked %d times", call[0], args, out, err, len(a.requests))
			}
			if err := os.WriteFile(filepath.Join(extra, "secret.txt"), []byte(hiddenText), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A change that has to match the file's text tells whether a guess at that text
// is right, and a hash does too, so neither may answer for an unreadable file.
func TestDeniedReadCannotBeGuessedThroughAChange(t *testing.T) {
	c, a, _, extra := denyCaller(t, "read")
	path := filepath.Join(extra, "secret.txt")
	for _, dryRun := range []string{"true", "false"} {
		for _, call := range [][2]string{
			{"edit", `{"path":"%","edits":[{"oldText":"#","newText":"x"}],"dry_run":` + dryRun + `}`},
			{"apply_patch", `{"patch":"*** Begin Patch\n*** Update File: %\n@@\n-#\n+x\n*** End Patch","dry_run":` + dryRun + `}`},
			{"apply_patch", `{"patch":"*** Begin Patch\n*** Delete File: %\n*** End Patch","dry_run":` + dryRun + `}`},
		} {
			var answers []string
			for _, guess := range []string{"hidden", "wrong!"} {
				out, err := callWrapped(t, c, call[0], strings.NewReplacer("%", path, "#", guess).Replace(call[1]))
				if err == nil {
					t.Errorf("%s %s answered %s", call[0], call[1], out)
					continue
				}
				answers = append(answers, err.Error())
			}
			if len(answers) == 2 && answers[0] != answers[1] {
				t.Errorf("%s: the answers differ: %q", call[0], answers)
			}
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != hiddenText || len(a.requests) != 0 {
		t.Fatalf("secret = %q, %v, asked %d times", data, err, len(a.requests))
	}
	if _, err := callWrapped(t, c, "edit", `{"path":"`+path+`","content":"new"}`); err != nil {
		t.Fatalf("a whole-file write needs no reading: %v", err)
	}
}

func TestDenyWildcardReachesOddNamesThroughEveryTool(t *testing.T) {
	const patch = `{"patch":"*** Begin Patch\n*** Update File: %\n@@\n-hidden\n+x\n*** End Patch"}`
	for _, call := range [][2]string{{"read", `{"paths":["%"]}`}, {"edit", `{"path":"%","content":"x"}`}, {"apply_patch", patch}} {
		c, a, root, _ := ruleCaller(t, approval.Auto, true, "ROOT/docs/*", call[0])
		if err := os.Mkdir(filepath.Join(root, "docs"), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"é.txt", "a&b.txt", "$x", "a b;c"} {
			if err := os.WriteFile(filepath.Join(root, "docs", name), []byte(hiddenText), 0o600); err != nil {
				t.Fatal(err)
			}
			var refusal *approval.DeniedError
			if out, err := callWrapped(t, c, call[0], strings.Replace(call[1], "%", "docs/"+name, 1)); !errors.As(err, &refusal) || len(a.requests) != 0 {
				t.Errorf("%s %s: %q, err = %v", call[0], name, out, err)
			}
		}
	}
}
