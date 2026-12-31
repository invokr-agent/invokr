package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
)

// callWrapped goes the way of a model's call: resolve, then execute.
func callWrapped(t *testing.T, c *Caller, name, args string) (string, error) {
	t.Helper()
	ctx := core.WithSessionID(context.Background(), "s")
	call, err := c.ResolveToolCall(ctx, &core.ToolCall{Name: name, Arguments: []byte(args)})
	if err != nil {
		return "", err
	}
	return c.HandleCall(ctx, call)
}

func wrappedTestCaller(t *testing.T, a approval.Approver) (*Caller, string) {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"open.txt", "secret"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("one\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store := approval.NewStore("")
	for _, tool := range []string{"read", "edit", "optional"} {
		if _, err := store.Add(approval.Grant{Deny: true, Tool: tool, ArgPattern: "secret", Scope: approval.ScopeGlobal, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	p := approval.NewPolicy(approval.Manual, false)
	p.SetStore(store, nil)
	c := NewCaller(core.CallerDeps{Policy: p, Approver: a, App: config.AppConfig{Workspace: config.WorkspaceConfig{Root: root}, Memory: config.MemoryConfig{Dir: t.TempDir()}}})
	t.Cleanup(c.Close)
	return c, root
}

func TestWrappedArgumentsMeetTheSameRules(t *testing.T) {
	a := &modeTestApprover{}
	c, root := wrappedTestCaller(t, a)
	for _, call := range [][2]string{
		{"edit", `{"arguments":{"path":"./secret","edits":[{"oldText":"one","newText":"uno"}]}}`},
		{"edit", `{"name":"edit","arguments":"{\"path\":\"secret\",\"delete\":true}"}`},
		{"read", `{"arguments":"{\"paths\":[\"open.txt\",\"secret\"]}"}`},
		{"shell", `{"arguments":{"command":"cat secret"}}`}, // rerouted to read
	} {
		var denied *approval.DeniedError
		if out, err := callWrapped(t, c, call[0], call[1]); !errors.As(err, &denied) || len(a.requests) != 0 {
			t.Fatalf("%v: %q, err = %v, asked %v", call, out, err, a.requests)
		}
	}
	if _, err := callWrapped(t, c, "edit", `{"arguments":{"path":"open.txt","edits":[{"oldText":"one","newText":"uno"}]}}`); err != nil {
		t.Fatal(err)
	}
	if len(a.requests) != 1 || a.requests[0].Diff == nil || a.requests[0].Diff.After != "uno\n" || a.requests[0].Subject != "open.txt" {
		t.Fatalf("asked %+v", a.requests)
	}
	for name, want := range map[string]string{"open.txt": "uno\n", "secret": "one\n"} {
		if data, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", name, data, err)
		}
	}
}

func TestWrappedArgumentsThroughTheManager(t *testing.T) {
	c, _ := wrappedTestCaller(t, &modeTestApprover{})
	var got []string
	spec := core.ToolSpec{Name: "optional", Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}
	c.RegisterNative(spec, func(_ context.Context, call *core.ToolCall) (string, error) {
		got = append(got, string(call.Arguments))
		return "ok", nil
	})
	if err := c.StartToolSession("s"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetToolEnabled(approved(context.Background()), "s", "optional", true); err != nil {
		t.Fatal(err)
	}
	run := func(path string) error {
		_, err := callWrapped(t, c, "tools", `{"action":"run","name":"optional","arguments":{"name":"optional","arguments":{"path":"`+path+`"}}}`)
		return err
	}
	var denied *approval.DeniedError
	if err := run("secret"); !errors.As(err, &denied) || len(got) != 0 {
		t.Fatalf("err = %v, ran with %v", err, got)
	}
	if err := run("open.txt"); err != nil || len(got) != 1 || got[0] != `{"path":"open.txt"}` {
		t.Fatalf("err = %v, ran with %v", err, got)
	}
}

// create_tool is checked against the allowlist by the name in its definition,
// before anything is unwrapped: a wrapped definition must not hide another one.
func TestWrappedDefinitionIsNotUnwrapped(t *testing.T) {
	c := NewCaller(core.CallerDeps{App: config.AppConfig{Workspace: config.WorkspaceConfig{Root: t.TempDir()}, Memory: config.MemoryConfig{Dir: t.TempDir()}}})
	defer c.Close()
	call, err := c.ResolveToolCall(t.Context(), &core.ToolCall{Name: "tools", Arguments: []byte(`{"action":"create","definition":{"name":"create_tool","arguments":{"name":"hidden"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if string(call.Arguments) != `{"name":"create_tool","arguments":{"name":"hidden"}}` {
		t.Fatalf("arguments = %s", call.Arguments)
	}
}
