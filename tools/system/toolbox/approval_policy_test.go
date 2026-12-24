package toolbox

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/core/sandbox"
)

type countingApprover struct{ calls int }

func (a *countingApprover) RequestApproval(context.Context, approval.Request) (approval.Decision, error) {
	a.calls++
	return approval.Decision{Approved: true}, nil
}

// In Auto, plain "ask" lets a confined call through; ask_once and always_ask must prompt.
func TestAutoModeApprovalPolicies(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("confinement needs a sandbox")
	}
	for policy, wantPrompt := range map[string]bool{"ask": false, "ask_once": true, "always_ask": true} {
		ctx, done := approval.NewPolicy(approval.Auto, false).Begin(context.Background(), approval.Request{})
		approver := &countingApprover{}
		tool := &executableTool{ToolSpec: core.ToolSpec{Name: "t", Metadata: core.ToolMetadata{Policy: core.ToolPolicy{Tiers: []string{"network"}, Approval: policy}}}}
		if err := approveToolboxCall(ctx, approver, tool, &core.ToolCall{Arguments: []byte(`{}`)}); err != nil || (approver.calls == 1) != wantPrompt {
			t.Errorf("%s: err=%v prompts=%d", policy, err, approver.calls)
		}
		done()
	}
}

// A standing grant holds in Manual and Auto, and a granted call gets the declared network only.
func TestStandingGrantCoversToolboxCall(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("confinement needs a sandbox")
	}
	root := t.TempDir()
	writePlugin(t, root, "ifaces", ifacesPlugin, map[string]any{
		"policy": map[string]any{"tiers": []string{"read"}, "approval": "ask"},
	})
	handler := loadPluginHandler(t, root, "ifaces", nil)
	store := approval.NewStore("")
	if _, err := store.Add(approval.Grant{Tool: "ifaces", ArgPattern: `{"n":"1"}`, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []approval.Mode{approval.Manual, approval.Auto} {
		for args, wantPrompts := range map[string]int{`{"n":"1"}`: 0, `{"n":"2"}`: 1} {
			policy := approval.NewPolicy(mode, false)
			policy.SetStore(store, nil)
			approver := &countingApprover{}
			ctx, done := policy.Begin(context.Background(), approval.Request{}, approver)
			out, err := handler(ctx, &core.ToolCall{Name: "ifaces", Arguments: []byte(args)})
			done()
			if err != nil || approver.calls != wantPrompts || out != "lo" {
				t.Errorf("%s %s: out=%q err=%v prompts=%d", mode, args, out, err, approver.calls)
			}
		}
	}
}

const ifacesPlugin = `import json, socket, sys
for _ in sys.stdin:
    print(json.dumps({"result": ",".join(n for _, n in socket.if_nameindex())}), flush=True)`

// Auto runs a call unasked only while every condition of confinedRead holds.
func TestAutoRunsOnlyConfinedReadsUnasked(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("confinement needs a sandbox")
	}
	isolate := false
	for name, tc := range map[string]struct {
		change func(*testing.T, *executableTool)
		asks   bool
	}{
		"confined read":    {change: func(*testing.T, *executableTool) {}},
		"reads workspace":  {change: func(_ *testing.T, p *executableTool) { p.Metadata.Capabilities.ReadsWorkspace = true }},
		"no sandbox":       {func(t *testing.T, _ *executableTool) { sandbox.ForceAvailable(t, false) }, true},
		"network":          {func(_ *testing.T, p *executableTool) { p.Metadata.Capabilities.Network = true }, true},
		"writes workspace": {func(_ *testing.T, p *executableTool) { p.Metadata.Capabilities.WritesWorkspace = true }, true},
		"no policy":        {change: func(_ *testing.T, p *executableTool) { p.Metadata.Policy.Approval = "" }},
		"ask":              {func(_ *testing.T, p *executableTool) { p.Metadata.Policy.Approval = "ask" }, true},
		"ask_once":         {func(_ *testing.T, p *executableTool) { p.Metadata.Policy.Approval = "ask_once" }, true},
		"always_ask":       {func(_ *testing.T, p *executableTool) { p.Metadata.Policy.Approval = "always_ask" }, true},
		"deny":             {func(_ *testing.T, p *executableTool) { p.Metadata.Policy.Approval = "deny" }, true},
		"credentials": {func(_ *testing.T, p *executableTool) {
			p.credentials = map[string]toolboxCredential{"t": {Source: "gh"}}
		}, true},
		"toolbox.env": {func(_ *testing.T, p *executableTool) { p.config.Env = map[string]string{"KEY": "v"} }, true},
		"host env":    {func(_ *testing.T, p *executableTool) { p.config.IsolateEnv = &isolate }, true},
		"daemon":      {func(_ *testing.T, p *executableTool) { p.daemon = true }, true},
		"go":          {func(_ *testing.T, p *executableTool) { p.Runtime = "go" }, true},
		"secrets file": {func(t *testing.T, p *executableTool) {
			if err := os.WriteFile(filepath.Join(p.dir, secretsFile), []byte(`{}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			tool := loadPluginSpec(t, writePlugin(t, t.TempDir(), "ifaces", ifacesPlugin, map[string]any{
				"policy": map[string]any{"tiers": []string{"read"}, "approval": "auto"},
			}), config.ToolboxConfig{})
			tc.change(t, tool)
			if tool.confinedRead() == tc.asks {
				t.Errorf("confinedRead = %v", !tc.asks)
			}
			for _, network := range []bool{false, true} {
				if tc.asks && network && name != "ask_once" && name != "always_ask" {
					continue
				}
				policy := approval.NewPolicy(approval.Auto, false)
				policy.SetAutoNetwork(network)
				asked := false
				out, err := callInMode(policy, tool, `{}`, func() bool { asked = true; return false })
				if asked != tc.asks || !tc.asks && (err != nil || out != "lo") {
					t.Errorf("network=%v: asked=%v out=%q err=%v", network, asked, out, err)
				}
			}
		})
	}
}

type funcApprover func() bool

func (f funcApprover) RequestApproval(context.Context, approval.Request) (approval.Decision, error) {
	return approval.Decision{Approved: f()}, nil
}

func callInMode(policy *approval.Policy, tool *executableTool, args string, approve funcApprover) (string, error) {
	ctx, done := policy.Begin(core.WithSessionID(context.Background(), "s"), approval.Request{})
	defer done()
	return dynamicToolboxTool(tool, approve).Handler(ctx, &core.ToolCall{Name: tool.Name, Arguments: []byte(args)})
}

// /network reaches a tool that asks, and a live daemon does not keep the old setting.
func TestSessionNetworkFollowsTheToggle(t *testing.T) {
	if host, err := net.Interfaces(); !sandbox.Available() || err != nil || len(host) < 2 {
		t.Skip("needs a sandbox and a host network to tell apart")
	}
	t.Cleanup(ShutdownDaemons)
	for _, daemon := range []bool{false, true} {
		tool := loadPluginSpec(t, writePlugin(t, t.TempDir(), "ifaces", ifacesPlugin, map[string]any{
			"daemon": daemon, "policy": map[string]any{"tiers": []string{"read"}, "approval": "ask_once"},
		}), config.ToolboxConfig{Env: map[string]string{"INVOKR_TOOL_STATE_DIR": t.TempDir()}})
		if daemon { // python3 itself refuses the --daemon flag placed before the script
			tool.Runtime, tool.command = "", filepath.Join(tool.dir, "run.sh")
			if err := os.WriteFile(tool.command, []byte("#!/bin/sh\ncd \"$(dirname \"$0\")\" && exec python3 main.py\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		policy := approval.NewPolicy(approval.Auto, false)
		for _, allow := range []bool{false, true, false} {
			policy.SetAutoNetwork(allow)
			out, err := callInMode(policy, tool, `{}`, func() bool { return true })
			if err != nil || (out != "lo") != allow {
				t.Errorf("daemon=%v network=%v: out=%q err=%v", daemon, allow, out, err)
			}
		}
	}
}

func TestNetworkTurnedOffDuringThePromptStaysOff(t *testing.T) {
	if host, err := net.Interfaces(); !sandbox.Available() || err != nil || len(host) < 2 {
		t.Skip("needs a sandbox and a host network to tell apart")
	}
	tool := loadPluginSpec(t, writePlugin(t, t.TempDir(), "ifaces", ifacesPlugin, map[string]any{
		"policy": map[string]any{"tiers": []string{"read"}, "approval": "ask_once"},
	}), config.ToolboxConfig{})
	policy := approval.NewPolicy(approval.Auto, false)
	policy.SetAutoNetwork(true)
	out, err := callInMode(policy, tool, `{}`, func() bool { policy.SetAutoNetwork(false); return true })
	if err != nil || out != "lo" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

// Without a sandbox nothing holds the run to its declared network, so no grant answers for it.
func TestGrantNeedsTheSandboxInAuto(t *testing.T) {
	store := approval.NewStore("")
	if _, err := store.Add(approval.Grant{Tool: "t", ArgPattern: `{"n":"1"}`, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	tool := &executableTool{ToolSpec: core.ToolSpec{Name: "t", Metadata: core.ToolMetadata{Policy: core.ToolPolicy{Tiers: []string{"read"}, Approval: "ask"}, Capabilities: core.ToolCapabilities{Network: true}}}}
	for available, wantPrompts := range map[bool]int{true: 0, false: 1} {
		sandbox.ForceAvailable(t, available)
		policy := approval.NewPolicy(approval.Auto, false)
		policy.SetStore(store, nil)
		approver := &countingApprover{}
		ctx, done := policy.Begin(context.Background(), approval.Request{})
		err := approveToolboxCall(ctx, approver, tool, &core.ToolCall{Arguments: []byte(`{"n":"1"}`)})
		done()
		if err != nil || approver.calls != wantPrompts {
			t.Errorf("sandbox=%v: err=%v prompts=%d", available, err, approver.calls)
		}
	}
}

func TestOfflineToolIsToldHowToDeclareNetwork(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("needs the sandbox to be offline")
	}
	tool := loadPluginSpec(t, writePlugin(t, t.TempDir(), "lookup", `import socket
socket.getaddrinfo("example.test", 80)`, nil), config.ToolboxConfig{})
	_, err := callInMode(approval.NewPolicy(approval.Manual, false), tool, `{}`, func() bool { return true })
	if err == nil || !strings.Contains(err.Error(), "declare capabilities.network") {
		t.Fatalf("err = %v", err)
	}
}
