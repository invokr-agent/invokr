package agent

import (
	"context"
	"testing"

	"github.com/invokr-agent/invokr/capability/syntax"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/tools"
	"github.com/invokr-agent/invokr/tools/core"

	inference "github.com/rivt-ai/go-inference-router"
	"go.uber.org/zap"
)

func TestAddAndCommitInOneReplyRunAsOneCall(t *testing.T) {
	var ran []string
	caller := &tools.Caller{}
	caller.RegisterNative(core.ToolSpec{Name: "git_write", Metadata: core.ToolMetadata{AlwaysVisible: true, Capabilities: core.ToolCapabilities{WritesWorkspace: true}}}, func(_ context.Context, call *core.ToolCall) (string, error) {
		ran = append(ran, string(call.Arguments))
		return "ok", nil
	})
	p := &TurnProcessor{events: events.NewOrderedDispatcher(zap.NewNop()), sessionID: "s1", syntax: syntax.NewTaggedJSONSyntax(), tools: caller, logger: zap.NewNop()}
	_, msgs, err := p.nativeToolCall(context.Background(), 1, nil, "", completionOutput{toolCalls: []inference.ToolCall{
		{ID: "1", Name: "git_write", Arguments: `{"op":"add","paths":["a","b"]}`},
		{ID: "2", Name: "git_write", Arguments: `{"op":"commit","message":"m"}`},
	}})
	if err != nil || len(ran) != 1 || ran[0] != `{"message":"m","op":"commit","paths":["a","b"]}` {
		t.Fatalf("ran %q, err %v", ran, err)
	}
	if len(msgs) != 3 || msgs[1].ToolCallID != "1" || msgs[2].ToolCallID != "2" {
		t.Fatalf("each call needs its result, in order: %+v", msgs)
	}
}

func TestOnlyAnAddRightBeforeItsCommitIsFolded(t *testing.T) {
	add := inference.ToolCall{Name: "git_write", Arguments: `{"op":"add","paths":["a"]}`}
	for name, calls := range map[string][]inference.ToolCall{
		"another call between":   {add, {Name: "shell", Arguments: `{"command":"ls"}`}, {Name: "git_write", Arguments: `{"op":"commit","message":"m"}`}},
		"commit has own paths":   {add, {Name: "git_write", Arguments: `{"op":"commit","message":"m","paths":["b"]}`}},
		"not a commit":           {add, {Name: "git_write", Arguments: `{"op":"push"}`}},
		"arguments do not parse": {add, {Name: "git_write", Arguments: `{"op":"commit"`}},
		"add alone":              {add},
	} {
		if out, folded := foldCommits(calls); len(folded) != 0 || len(out) != len(calls) {
			t.Errorf("%s: folded %v", name, folded)
		}
	}
}
