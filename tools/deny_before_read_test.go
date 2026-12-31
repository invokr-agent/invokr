package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
)

// A failed plan quotes the file to the model. None of a denied path's text may
// come out that way, so the denial has to be checked before the file is read.
func TestDeniedPathIsNotQuotedByAFailedPlan(t *testing.T) {
	const patch = `{"patch":"*** Begin Patch\n*** Update File: open.txt\n@@\n-open\n+x\n*** Update File: ./link\n@@\n first\n-b\n+c\n*** End Patch"}`
	for _, call := range [][2]string{
		{"edit", `{"path":"secret","edits":[{"oldText":"zzz","newText":"q"}]}`},
		{"edit", `{"path":"./secret","edits":[{"oldText":"hidden texd","newText":"q"}],"dry_run":true}`},
		{"edit", `{"path":"link","edits":{"oldText":"zzz","newText":"q"}}`},
		{"edit", `{"arguments":{"path":"secret","edits":[{"oldText":"zzz","newText":"q"}]}}`},
		{"edit", `{"name":"edit","arguments":"{\"path\":\"secret\",\"edits\":[{\"oldText\":\"zzz\",\"newText\":\"q\"}]}"}`},
		{"edit", `{"path":"secret","content":"x"}`},
		{"edit", `{"path":"secret","delete":true}`},
		{"tools", `{"action":"run","name":"edit","arguments":{"path":"secret","edits":[{"oldText":"zzz","newText":"q"}]}}`},
		{"apply_patch", patch},
		{"apply_patch", `{"arguments":` + patch + `}`},
	} {
		for _, denied := range []string{"edit apply_patch", "read"} {
			root := t.TempDir()
			for name, text := range map[string]string{"secret": "first\nhidden text\n", "open.txt": "open\n"} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink("secret", filepath.Join(root, "link")); err != nil {
				t.Fatal(err)
			}
			store := approval.NewStore("")
			for tool := range strings.FieldsSeq(denied) {
				if _, err := store.Add(approval.Grant{Deny: true, Tool: tool, ArgPattern: "secret", Scope: approval.ScopeGlobal, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
					t.Fatal(err)
				}
			}
			p, a := approval.NewPolicy(approval.Manual, false), &modeTestApprover{}
			p.SetStore(store, nil)
			c := NewCaller(core.CallerDeps{Policy: p, Approver: a, App: config.AppConfig{Workspace: config.WorkspaceConfig{Root: root}, Memory: config.MemoryConfig{Dir: t.TempDir()}}})
			defer c.Close()

			_, err := callWrapped(t, c, call[0], call[1])
			writes := strings.Contains(call[1], `"content"`) || strings.Contains(call[1], `"delete"`)
			if denied == "read" && writes { // writing without reading quotes nothing
				if err != nil || len(a.requests) != 1 {
					t.Errorf("read denied, %s: err = %v, asked %d times", call[1], err, len(a.requests))
				}
				continue
			}
			var refusal *approval.DeniedError
			if err == nil || strings.Contains(err.Error(), "hidden") || len(a.requests) != 0 {
				t.Errorf("%s denied, %s: err = %v, asked %d times", denied, call[1], err, len(a.requests))
			} else if denied != "read" && call[0] != "tools" && !errors.As(err, &refusal) {
				t.Errorf("%s denied, %s: err = %v", denied, call[1], err)
			}
			if data, err := os.ReadFile(filepath.Join(root, "secret")); err != nil || string(data) != "first\nhidden text\n" {
				t.Errorf("secret = %q, %v", data, err)
			}
		}
	}
}

// Whatever shape the arguments have, approval has to see the files read opens.
func TestDeniedReadInEveryArgumentShape(t *testing.T) {
	for _, args := range []string{
		`{"paths":["secret"]}`,
		`{"paths":["open.txt","./secret"]}`,
		`{"paths":"secret"}`,
		`{"paths":"[\"secret\"]"}`,
		`{"path":"secret"}`,
		`{"path":["secret"]}`,
		`{"PATHS":["secret"]}`,
		`{"Path":"secret"}`,
		`{"path":"open.txt","paths":["secret"]}`,
		`{"path":"secret","paths":[]}`,
		`{"paths":["open.txt"],"Paths":["secret"]}`,
		`"{\"paths\":[\"secret\"]}"`,
		`{"arguments":{"paths":["secret"]}}`,
		`{"arguments":{"path":"secret"}}`,
		`{"arguments":"{\"paths\":\"[\\\"secret\\\"]\"}"}`,
		`{"name":"read","arguments":"{\"paths\":[\"secret\"]}"}`,
	} {
		c, root := wrappedTestCaller(t, &modeTestApprover{})
		if err := os.WriteFile(filepath.Join(root, "secret"), []byte("hidden text\n"), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := callWrapped(t, c, "read", args)
		if err == nil || strings.Contains(out+err.Error(), "hidden") {
			t.Errorf("%s: %q, err = %v", args, out, err)
		}
	}
}

func TestSimilarNamesLeaveOutDeniedFiles(t *testing.T) {
	c, root := wrappedTestCaller(t, &modeTestApprover{})
	if err := os.WriteFile(filepath.Join(root, "secrets.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("secret", filepath.Join(root, "secret_link")); err != nil {
		t.Fatal(err)
	}
	_, err := callWrapped(t, c, "read", `{"path":"secret.txt"}`)
	if err == nil || !strings.HasSuffix(err.Error(), `; similar names: "secrets.md"`) {
		t.Fatalf("err = %v", err)
	}
}
