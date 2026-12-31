package tools

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/system/read_file"
	"github.com/invokr-agent/invokr/tools/system/workspace"
)

func operation(spec core.ToolSpec, call *core.ToolCall) approval.Request {
	caps := spec.Metadata.Capabilities
	readOnly := spec.Metadata.Source == "native" && !caps.WritesWorkspace && !caps.ExecutesCode
	if spec.Metadata.Namespace == "lsp" {
		readOnly = false
	} // An LSP server executes workspace-selected code on the host.
	var args map[string]json.RawMessage
	_ = json.Unmarshal(call.Arguments, &args)
	subject := strings.TrimSpace(string(call.Arguments))
	// A read carries every file its arguments name, so a deny grant has to see
	// them all; matching only the first would let a batched call slip past it
	// (#577). read is decoded by read's own decoder, so no call shape hides a
	// file from approval.
	var paths []string
	if spec.Name == "read" {
		var decodeErr error
		paths, decodeErr = read_file.ReadPaths(call)
		if decodeErr != nil {
			paths = nil // a call read refuses opens nothing; the subject stays the raw arguments
		}
	} else if json.Unmarshal(args["paths"], &paths) != nil {
		paths = nil
	}
	if len(paths) > 0 {
		subject = paths[0]
	}
	for _, key := range []string{"command", "path", "url"} {
		var value string
		if json.Unmarshal(args[key], &value) == nil && value != "" {
			subject = value
			break
		}
	}
	var action string
	_ = json.Unmarshal(args["op"], &action) // a missing argument leaves action as it is
	_ = json.Unmarshal(args["action"], &action)
	return approval.Request{Tool: spec.Name, Tier: spec.Metadata.Policy.Approval, Subject: subject, Paths: paths,
		Summary: strings.TrimSpace("Run " + spec.Name + " " + action), Details: string(call.Arguments), ReadOnly: readOnly,
		Writes: caps.WritesWorkspace, Network: caps.Network}
}

func planEligible(spec core.ToolSpec) bool {
	if operation(spec, &core.ToolCall{}).ReadOnly {
		return true
	}
	// These native owners validate prepared operations and build read-only execution plans.
	return spec.Metadata.Source == "native" && slices.Contains([]string{"shell", "git_read", "code_interpreter", "delegate_task", "tmux", "process", "edit", "apply_patch"}, spec.Name)
}

func (c *Caller) beginCall(ctx context.Context, entry nativeEntry, call *core.ToolCall) (context.Context, func(), error) {
	if c.app.Policy == nil {
		return ctx, func() {}, nil
	}
	req := operation(entry.spec, call)
	lsp := entry.spec.Metadata.Namespace == "lsp" // not read-only, for its server, but it takes the path of a file
	if (req.ReadOnly || lsp) && entry.spec.Metadata.Capabilities.ReadsWorkspace {
		// Resolve every path a batched read carries: replacing the list with
		// the subject alone left a deny grant blind to path[1:] (#577).
		if len(req.Paths) == 0 {
			req.Paths = []string{req.Subject}
		}
		req.Paths = ruleNames(workspace.NewWorkspacePolicy(c.app.App.Workspace), req.Paths)
	}
	ctx, done := c.app.Policy.Begin(ctx, req, c.app.Approver)
	if approval.ModeFromContext(ctx) == approval.Plan && !planEligible(entry.spec) {
		return ctx, done, &approval.DeniedError{Tool: call.Name, Reason: "tool has no read-only Plan execution path"}
	}
	if !entry.spec.Metadata.ManagedApproval {
		_, err := approval.Authorize(ctx, c.app.Approver, approval.CallRequest(ctx), false)
		return ctx, done, err
	}
	return ctx, done, nil
}

// ruleNames lists the names a denial may use for the files at paths. read opens
// them with two policies: the restricted one maps an absolute path that does not
// exist onto the workspace root. A path neither resolves stays as written.
func ruleNames(wsp workspace.Policy, paths []string) []string {
	var names []string
	for _, p := range paths {
		found := false
		for _, policy := range []workspace.Policy{wsp, wsp.Unrestricted()} {
			if abs, err := policy.Resolve(p); err == nil {
				names, found = append(names, policy.RuleNames(p, abs)...), true
			}
		}
		if !found {
			names = append(names, p)
		}
	}
	return core.DedupPreserveOrder(names)
}
