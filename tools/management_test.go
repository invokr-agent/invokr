package tools

import (
	"context"
	"encoding/json"
	"github.com/invokr-agent/invokr/capability/approval"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/sessionstore"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/constants"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/system/shell"
	"github.com/invokr-agent/invokr/tools/system/tool_search"
	"go.uber.org/zap"
)

func managementCaller(t *testing.T, dir string) *Caller {
	t.Helper()
	c := &Caller{native: map[string]nativeEntry{}, logger: zap.NewNop(), app: core.CallerDeps{App: config.AppConfig{Memory: config.MemoryConfig{Dir: dir}}}}
	tool_search.RegisterManager(c, nil, c.manageTools, c.runsUnasked, nil)
	for _, name := range []string{"read", "edit", "apply_patch", "optional"} {
		c.RegisterNative(core.ToolSpec{Name: name, Description: name + " description", Parameters: map[string]any{"type": "object"}}, func(context.Context, *core.ToolCall) (string, error) { return "executed", nil })
	}
	return c
}
func managerCall(t *testing.T, c *Caller, id, args string) (string, error) {
	t.Helper()
	return c.HandleCall(approved(core.WithSessionID(context.Background(), id)), &core.ToolCall{Name: "tools", Arguments: json.RawMessage(args)})
}
func TestManagerSessionStateAndAtomicChanges(t *testing.T) {
	dir := t.TempDir()
	c := managementCaller(t, dir)
	if err := c.StartToolSession("one"); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{`{"action":"list"}`, `{"action":"search","query":"optional"}`} {
		out, err := managerCall(t, c, "one", args)
		if err != nil || !strings.Contains(out, `"enabled":false`) {
			t.Fatalf("discovery: %s %v", out, err)
		}
	}
	if _, err := managerCall(t, c, "one", `{"action":"enable","names":["optional","read"]}`); err == nil {
		t.Fatal("protected core accepted")
	}
	if len(c.managed["one"].Enabled) != 0 {
		t.Fatal("partially applied invalid enable batch")
	}
	out, err := managerCall(t, c, "one", `{"action":"enable","names":["optional"]}`)
	if err != nil || !strings.Contains(out, `"parameters":{"type":"object"}`) {
		t.Fatalf("enable: %s %v", out, err)
	}
	restored := managementCaller(t, dir)
	if err := restored.StartToolSession("one"); err != nil {
		t.Fatal(err)
	}
	if len(restored.managed["one"].Enabled) != 1 {
		t.Fatal("resume lost enabled state")
	}
	if err := restored.StartToolSession("two"); err != nil {
		t.Fatal(err)
	}
	if len(restored.managed["two"].Enabled) != 0 {
		t.Fatal("state leaked across sessions")
	}
	if _, err := managerCall(t, restored, "one", `{"action":"disable","names":["tools"]}`); err == nil {
		t.Fatal("manager disabled")
	}
}

// A direct call of an optional tool switches it on; one the user or the
// operator took away stays away, however it is called.
func TestDirectCallSwitchesAnOptionalToolOn(t *testing.T) {
	ctx := approved(core.WithSessionID(context.Background(), "one"))
	for _, managed := range []bool{false, true} {
		call := &core.ToolCall{Name: "optional", Arguments: json.RawMessage(`{}`), Managed: managed}
		c := managementCaller(t, t.TempDir())
		if err := c.StartToolSession("one"); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if out, err := c.HandleCall(ctx, call); err != nil || out != "executed" {
				t.Fatalf("direct call: %q %v", out, err)
			}
		}
		if !slices.Contains(c.managed["one"].Enabled, "optional") {
			t.Fatal("tool not recorded as enabled")
		}

		if err := c.SetToolEnabled(ctx, "one", "optional", false); err != nil {
			t.Fatal(err)
		}
		if _, err := c.HandleCall(ctx, call); err == nil || !strings.Contains(err.Error(), "the user switched") {
			t.Fatalf("tool the user switched off: %v", err)
		}
		if _, err := managerCall(t, c, "one", `{"action":"enable","names":["optional"]}`); err == nil {
			t.Fatal("the model switched it back on")
		}
		resumed := managementCaller(t, c.app.App.Memory.Dir)
		if err := resumed.StartToolSession("one"); err != nil {
			t.Fatal(err)
		}
		if _, err := resumed.HandleCall(ctx, call); err == nil {
			t.Fatal("resume forgot the user's switch")
		}
		if err := c.SetToolEnabled(ctx, "one", "optional", true); err != nil {
			t.Fatal(err)
		}
		if _, err := c.HandleCall(ctx, call); err != nil {
			t.Fatalf("after the user switched it on: %v", err)
		}

		restricted := managementCaller(t, t.TempDir())
		restricted.app.App.Tools.Allowlist = []string{"read"}
		if err := restricted.StartToolSession("one"); err != nil {
			t.Fatal(err)
		}
		if _, err := restricted.HandleCall(ctx, call); err == nil {
			t.Fatal("tool outside the allowlist ran")
		}
		scoped := context.WithValue(ctx, core.ToolScopeKey{}, map[string]struct{}{"tools": {}})
		if _, err := managementCallerStarted(t).HandleCall(scoped, call); err == nil {
			t.Fatal("tool outside the subagent's scope ran")
		}
	}
}

func managementCallerStarted(t *testing.T) *Caller {
	t.Helper()
	c := managementCaller(t, t.TempDir())
	if err := c.StartToolSession("one"); err != nil {
		t.Fatal(err)
	}
	return c
}

// The direct call meets the same questions as enable + run.
func TestDirectCallAsksWhatEnableAndRunAsk(t *testing.T) {
	asked := func(calls ...*core.ToolCall) []string {
		broker := approval.NewBroker()
		broker.Policy = approval.NewPolicy(approval.Manual, false)
		var seen []string
		defer approval.Drain(broker, func(req approval.Request) approval.Decision {
			seen = append(seen, req.Tool+" "+req.Subject)
			return approval.Decision{Approved: true}
		})()
		c := NewCaller(core.CallerDeps{App: config.AppConfig{Memory: config.MemoryConfig{Dir: t.TempDir()}, Toolbox: config.ToolboxConfig{Dir: t.TempDir()}}, Policy: broker.Policy, Approver: broker})
		defer c.Close()
		core.Register(c, core.Tool[map[string]any]{
			Spec:     core.ToolSpec{Name: "probe"},
			Approver: broker,
			Approve: func(context.Context, map[string]any) core.ApprovalDecision {
				return core.Ask(approval.Request{Tool: "probe", Subject: "its own question"})
			},
			Execute: func(context.Context, map[string]any) (string, error) { return "ok", nil },
		})
		if err := c.StartToolSession("one"); err != nil {
			t.Fatal(err)
		}
		for _, call := range calls {
			if _, err := c.HandleCall(core.WithSessionID(context.Background(), "one"), call); err != nil {
				t.Fatal(err)
			}
		}
		return seen
	}
	direct := asked(&core.ToolCall{Name: "probe", Arguments: json.RawMessage(`{}`)})
	steps := asked(&core.ToolCall{Name: "tools", Arguments: json.RawMessage(`{"action":"enable","names":["probe"]}`)}, &core.ToolCall{Name: "probe", Arguments: json.RawMessage(`{}`), Managed: true})
	if !slices.Equal(direct, steps) || !slices.Contains(direct, "probe its own question") {
		t.Fatalf("direct asked %q, enable + run asked %q", direct, steps)
	}
}

func TestManagerHonorsOperatorRestrictions(t *testing.T) {
	c := managementCaller(t, t.TempDir())
	c.app.App.Tools.Allowlist = []string{"read"}
	if err := c.StartToolSession("one"); err != nil {
		t.Fatal(err)
	}
	out, err := managerCall(t, c, "one", `{"action":"list"}`)
	if err != nil || strings.Contains(out, `"optional"`) || !strings.Contains(out, `"tools"`) {
		t.Fatalf("restricted list: %s %v", out, err)
	}
	if _, err := managerCall(t, c, "one", `{"action":"enable","names":["optional"]}`); err == nil {
		t.Fatal("enabled forbidden tool")
	}
}

func TestManagerCreationScopeAndSchema(t *testing.T) {
	c := managementCaller(t, t.TempDir())
	ctx := context.WithValue(context.Background(), core.ToolScopeKey{}, map[string]struct{}{"tools": {}, "create_tool": {}})
	_, err := c.ResolveToolCall(ctx, &core.ToolCall{Name: "tools", Arguments: json.RawMessage(`{"action":"create","definition":{"name":"new_tool"}}`)})
	if err == nil {
		t.Fatal("out-of-scope creation must fail before writing")
	}
	for _, args := range []string{`{"action":"run","name":"tools","arguments":{}}`, `{"action":"run","name":"create_tool","arguments":{}}`, `{"action":"run","name":"optional","arguments":[]}`} {
		if _, err := c.ResolveToolCall(context.Background(), &core.ToolCall{Name: "tools", Arguments: json.RawMessage(args)}); err == nil {
			t.Fatalf("accepted invalid call: %s", args)
		}
	}
	var call core.ToolCall
	if err := json.Unmarshal([]byte(`{"name":"optional","arguments":{},"Managed":true}`), &call); err != nil {
		t.Fatal(err)
	}
	if call.Managed {
		t.Fatal("model forged trusted management flag")
	}
}

func TestManagerFreezesPromptCatalogAcrossChangesAndResume(t *testing.T) {
	dir := t.TempDir()
	c := managementCaller(t, dir)
	if err := c.StartToolSession("s"); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(c.PromptSpecs("s"))
	for _, args := range []string{`{"action":"enable","names":["optional"]}`, `{"action":"disable","names":["optional"]}`} {
		if _, err := managerCall(t, c, "s", args); err != nil {
			t.Fatal(err)
		}
	}
	c.RegisterNative(core.ToolSpec{Name: "late", Description: "Late plugin."}, func(context.Context, *core.ToolCall) (string, error) { return "", nil })
	after, _ := json.Marshal(c.PromptSpecs("s"))
	if string(before) != string(after) {
		t.Fatal("availability/registration rewrote prompt catalog")
	}
	listed, err := managerCall(t, c, "s", `{"action":"list"}`)
	if err != nil || !strings.Contains(listed, `"name":"late"`) {
		t.Fatal("late tool missing from live discovery")
	}
	restored := managementCaller(t, dir)
	if err := restored.StartToolSession("s"); err != nil {
		t.Fatal(err)
	}
	after, _ = json.Marshal(restored.PromptSpecs("s"))
	if string(before) != string(after) {
		t.Fatal("resume changed frozen catalog")
	}
	props := c.native["tools"].spec.Parameters["properties"].(map[string]any)
	if props["arguments"].(map[string]any)["type"] != "object" {
		t.Fatal("run arguments are not an object schema")
	}
}

func TestPatchIsProtectedCore(t *testing.T) {
	c := managementCaller(t, t.TempDir())
	if err := c.StartToolSession("s"); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{`{"action":"enable","names":["apply_patch"]}`, `{"action":"disable","names":["apply_patch"]}`} {
		if _, err := managerCall(t, c, "s", args); err == nil {
			t.Fatal("manager changed protected patch availability")
		}
	}
	ctx := core.WithSessionID(context.Background(), "s")
	if out, err := c.HandleCall(ctx, &core.ToolCall{Name: "apply_patch", Arguments: json.RawMessage(`{}`)}); err != nil || out != "executed" {
		t.Fatalf("direct core call: %s %v", out, err)
	}
	c.app.App.Tools.Allowlist = []string{"read"}
	if _, err := c.HandleCall(ctx, &core.ToolCall{Name: "apply_patch", Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("core bypassed operator restriction")
	}
}

func TestResumePromotedCoreOmitsOptionalCatalog(t *testing.T) {
	c := managementCaller(t, t.TempDir())
	state := sessionstore.ToolState{Enabled: []string{"apply_patch"}, Catalog: []sessionstore.ToolListing{{Name: "apply_patch", Description: "Old optional patch"}, {Name: "optional", Description: "Optional tool"}}}
	if err := c.toolStore().SaveToolState("old", state); err != nil {
		t.Fatal(err)
	}
	if err := c.StartToolSession("old"); err != nil {
		t.Fatal(err)
	}
	patchCount := 0
	for _, spec := range c.PromptSpecs("old") {
		if spec.Name == "apply_patch" {
			patchCount++
			if spec.Parameters == nil {
				t.Fatal("core patch remains optional")
			}
		}
	}
	if patchCount != 1 || len(c.managed["old"].Enabled) != 0 {
		t.Fatalf("resume patch count=%d enabled=%v", patchCount, c.managed["old"].Enabled)
	}
}
func TestManagerMisusedRunShowsRunShape(t *testing.T) {
	c := managementCaller(t, t.TempDir())
	if _, err := managerCall(t, c, "one", `{"action":"enable","names":["optional"]}`); err != nil {
		t.Fatal(err)
	}
	// Shapes a model sent in the M2 r177 baseline run after enabling tmux.
	for _, args := range []string{`{"action":"run","names":["optional"]}`, `{"action":"run","name":"optional"}`, `{"action":"read","name":"optional","arguments":{}}`} {
		if _, err := managerCall(t, c, "one", args); err == nil || !strings.Contains(err.Error(), tool_search.RunShape) {
			t.Fatalf("%s: error %v lacks the run shape", args, err)
		}
	}
}

func TestCoreToolPolicyIsCallerScoped(t *testing.T) {
	custom := managementCaller(t, t.TempDir())
	custom.app.App.Tools.Core = []string{"optional"}
	normal := managementCaller(t, t.TempDir())
	for _, tc := range []struct {
		name   string
		caller *Caller
		core   bool
	}{{"custom", custom, true}, {"default", normal, false}} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.caller
			specs := c.StableSpecs()
			if slices.ContainsFunc(specs, func(s core.ToolSpec) bool { return s.Name == "optional" }) != tc.core {
				t.Error("wrong stable schemas")
			}
			ctx := core.WithSessionID(context.Background(), "s")
			listed, err := c.ToolListings(ctx, "s")
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range listed {
				if item.Name == "optional" && item.Protected != tc.core {
					t.Error("wrong listing policy")
				}
			}
			_, err = c.HandleCall(ctx, &core.ToolCall{Name: "optional", Arguments: json.RawMessage(`{}`)})
			if tc.core && err != nil {
				t.Errorf("direct execution: %v", err)
			}
			_, err = c.ResolveToolCall(ctx, &core.ToolCall{Name: "tools", Arguments: json.RawMessage(`{"action":"run","name":"optional","arguments":{}}`)})
			if (err != nil) != tc.core {
				t.Errorf("manager routing: %v", err)
			}
			if err := c.SetToolEnabled(ctx, "s", "optional", false); (err != nil) != tc.core {
				t.Errorf("disable policy: %v", err)
			}
		})
	}
}

// TestInlinePythonRedirectMatchesCodeInterpreterShape: a core code_interpreter
// is called directly, so the redirect must not advise enabling it — tools.enable
// refuses protected tools and the model loops on the nested shape.
func TestInlinePythonRedirectMatchesCodeInterpreterShape(t *testing.T) {
	inlineCall := &core.ToolCall{Name: "shell", Arguments: json.RawMessage(`{"command":"python3 -c 'print(1)'"}`)}
	if !shell.InlinePython(inlineCall) {
		t.Fatal("test call is not inline Python")
	}
	t.Run("core tool gets the direct call shape", func(t *testing.T) {
		c := managementCaller(t, t.TempDir())
		c.app.App.Tools.Core = []string{constants.CodeInterpreterToolName}
		_, err := c.ResolveToolCall(context.Background(), inlineCall)
		if err == nil || err.Error() != "call the `code_interpreter` tool with {\"code\": \"...\"}" {
			t.Fatalf("direct redirect: %v", err)
		}
	})
	t.Run("optional tool keeps the enable advice", func(t *testing.T) {
		c := managementCaller(t, t.TempDir())
		_, err := c.ResolveToolCall(context.Background(), inlineCall)
		if err == nil || !strings.Contains(err.Error(), `enable it with {"action":"enable","names":["code_interpreter"]}`) {
			t.Fatalf("optional redirect: %v", err)
		}
	})
}

// approved runs a call as a YOLO session would, so "tools enable" is approved.
func approved(ctx context.Context) context.Context {
	ctx, _ = approval.NewPolicy(approval.YOLO, false).Begin(ctx, approval.Request{})
	return ctx
}

// Switching a tool on grants nothing by itself: a tool that asks still asks for
// its own calls, and one that would not is asked about before it is on.
func TestManagerEnableAsksOnlyForToolsThatRunUnasked(t *testing.T) {
	for name, tc := range map[string]struct {
		metadata             core.ToolMetadata
		enableAsks, callAsks bool
	}{
		"writer":                    {core.WriteWorkspaceAskMetadata("x", core.ToolCapabilities{WritesWorkspace: true}), false, true},
		"reader":                    {core.ReadWorkspaceMetadata("x", core.ToolCapabilities{ReadsWorkspace: true}), false, false},
		"quiet_writer":              {core.ReadWorkspaceMetadata("x", core.ToolCapabilities{WritesWorkspace: true}), true, false},
		"quiet_network":             {core.ReadWorkspaceMetadata("x", core.ToolCapabilities{Network: true}), true, false},
		"lsp_x":                     {core.ReadWorkspaceMetadata("lsp", core.ToolCapabilities{ReadsWorkspace: true}), true, false},
		"plugin":                    {core.ToolMetadata{Source: "toolbox"}, true, false},
		constants.WebSearchToolName: {core.NetworkAskMetadata("network", "web", core.ToolCapabilities{Network: true}), true, false},
	} {
		c := managementCaller(t, t.TempDir())
		core.Register(c, core.Tool[map[string]any]{Spec: core.ToolSpec{Name: name, Metadata: tc.metadata},
			Approve: func(context.Context, map[string]any) core.ApprovalDecision {
				if tc.callAsks {
					return core.Ask(approval.Request{Tool: name})
				}
				return core.Auto()
			},
			Execute: func(context.Context, map[string]any) (string, error) { return "ran", nil }})
		if err := c.StartToolSession("one"); err != nil {
			t.Fatal(err)
		}
		// No approver: a question is an error.
		manual := func(call *core.ToolCall) error {
			ctx, done := approval.NewPolicy(approval.Manual, false).Begin(core.WithSessionID(context.Background(), "one"), approval.Request{})
			defer done()
			_, err := c.HandleCall(ctx, call)
			return err
		}
		err := manual(&core.ToolCall{Name: "tools", Arguments: json.RawMessage(`{"action":"enable","names":["` + name + `"]}`)})
		if (err != nil) != tc.enableAsks {
			t.Errorf("%s: enable err = %v, want a question: %v", name, err, tc.enableAsks)
		}
		if tc.enableAsks {
			continue
		}
		if err := manual(&core.ToolCall{Name: name, Managed: true, Arguments: json.RawMessage(`{}`)}); (err != nil) != tc.callAsks {
			t.Errorf("%s: call err = %v, want a question: %v", name, err, tc.callAsks)
		}
	}
}

func TestManagerEnableAnswersInOneLine(t *testing.T) {
	out, err := managerCall(t, managementCaller(t, t.TempDir()), "one", `{"action":"enable","names":["optional"]}`)
	if err != nil || strings.Contains(strings.TrimSpace(out), "\n") || strings.Contains(out, "description") || !strings.Contains(out, `"parameters"`) {
		t.Fatalf("out = %q, err = %v", out, err)
	}
}

// A standing denial still stops a switch that is not asked about.
func TestStandingDenialStopsEnable(t *testing.T) {
	store := approval.NewStore("")
	if _, err := store.Add(approval.Grant{Tool: "tools", ArgPattern: "enable optional", Deny: true, Scope: approval.ScopeGlobal, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	policy := approval.NewPolicy(approval.Manual, false)
	policy.SetStore(store, nil)
	ctx, done := policy.Begin(core.WithSessionID(context.Background(), "one"), approval.Request{})
	defer done()
	if _, err := managementCaller(t, t.TempDir()).HandleCall(ctx, &core.ToolCall{Name: "tools", Arguments: json.RawMessage(`{"action":"enable","names":["optional"]}`)}); err == nil {
		t.Fatal("a denied tool was switched on")
	}
}
