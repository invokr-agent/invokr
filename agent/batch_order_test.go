package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/invokr-agent/invokr/capability/syntax"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/tools"
	"github.com/invokr-agent/invokr/tools/core"
	inference "github.com/rivt-ai/go-inference-router"
	"go.uber.org/zap"
)

// A batch that writes or runs code executes in the model's order and stops at
// the first hard failure: the test after a rejected edit must not run against
// the unedited file and report a fix that never landed.
func TestNativeBatchWithWritesRunsInOrderAndSkipsAfterFailure(t *testing.T) {
	var order []string
	caller := &tools.Caller{}
	caller.RegisterNative(core.ToolSpec{Name: "edit", Metadata: core.ToolMetadata{AlwaysVisible: true, Capabilities: core.ToolCapabilities{WritesWorkspace: true}}}, func(context.Context, *core.ToolCall) (string, error) {
		order = append(order, "edit")
		return "", errors.New("old not found in file")
	})
	caller.RegisterNative(core.ToolSpec{Name: "shell", Metadata: core.ToolMetadata{AlwaysVisible: true, Capabilities: core.ToolCapabilities{ExecutesCode: true}}}, func(context.Context, *core.ToolCall) (string, error) {
		order = append(order, "shell")
		return "ok", nil
	})
	p := &TurnProcessor{events: events.NewOrderedDispatcher(zap.NewNop()), sessionID: "s1", syntax: syntax.NewTaggedJSONSyntax(), tools: caller, logger: zap.NewNop()}
	calls := []inference.ToolCall{
		{ID: "1", Name: "edit", Arguments: `{"path":"a.py"}`},
		{ID: "2", Name: "shell", Arguments: `{"command":"pytest"}`},
	}
	if !p.batchNeedsOrder(calls) {
		t.Fatal("a batch with a plain edit must run in order")
	}
	res, msgs, err := p.nativeToolCall(context.Background(), 1, nil, "", completionOutput{toolCalls: calls})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "edit" {
		t.Fatalf("executed %v, want only edit", order)
	}
	if res.toolCallCount != 1 || len(res.outcomes) != 1 {
		t.Fatalf("result = %+v, want one counted call and one outcome", res)
	}
	last := msgs[len(msgs)-1].Content
	if !strings.Contains(last, "skipped: an earlier tool call in this batch failed (edit: old not found in file)") || !strings.Contains(last, "call shell again") {
		t.Fatalf("skipped stub = %q", last)
	}
}

// A reply's tool calls run exactly once: the batch decision only picks the
// schedule, so an ordered reply must not also run the parallel pass. Only a
// turn entered through the public entry point can see both passes.
func TestNativeBatchRunsEachCallOnceInReplyOrder(t *testing.T) {
	caller := readsCaller(t)
	ran := &callLog{}
	caller.RegisterNative(core.ToolSpec{Name: "shell", Metadata: core.ToolMetadata{AlwaysVisible: true, Capabilities: core.ToolCapabilities{ExecutesCode: true}}},
		func(_ context.Context, call *core.ToolCall) (string, error) {
			ran.record(string(call.Arguments))
			return "ran", nil
		})
	p := &TurnProcessor{sessionID: "s1", syntax: syntax.NewTaggedJSONSyntax(), codec: OpenAINativeToolCodec{}, tools: caller, logger: zap.NewNop()}
	calls := []inference.ToolCall{
		{ID: "one", Name: "shell", Arguments: `{"command":"mkdir -p out"}`},
		{ID: "two", Name: "shell", Arguments: `{"command":"mkdir -p out/nested"}`},
	}
	result, messages, err := p.Process(context.Background(), 0, ModelTurn{Completion: completionOutput{toolCalls: calls}})
	caller.Close()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`{"command":"mkdir -p out"}`, `{"command":"mkdir -p out/nested"}`}
	if got := ran.lines(); !slices.Equal(got, want) {
		t.Fatalf("shell ran %d times [%s], want each call exactly once in reply order",
			len(got), strings.Join(got, " | "))
	}
	if result.toolCallCount != 2 || len(messages) != len(calls)+1 {
		t.Fatalf("turn reported %d calls and %d messages, want 2 and %d",
			result.toolCallCount, len(messages), len(calls)+1)
	}
}

type callLog struct {
	mu       sync.Mutex
	recorded []string
}

func (l *callLog) record(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recorded = append(l.recorded, line)
}

func (l *callLog) lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.recorded)
}

func readsCaller(t *testing.T) *tools.Caller {
	return tools.NewCaller(core.CallerDeps{
		App: config.AppConfig{
			Shell:  config.ShellConfig{AllowedCommands: []string{"ls", "cat", "head", "mkdir", "go"}},
			Memory: config.MemoryConfig{Dir: t.TempDir()},
		},
	})
}

// A helper agent may write, but a reply of nothing but delegations still runs
// side by side; mixed with any other call only the emitted order is safe.
func TestBatchOrderDelegationMixedWithOtherCalls(t *testing.T) {
	caller := readsCaller(t)
	p := &TurnProcessor{tools: caller}
	delegating := []inference.ToolCall{{Name: "delegate_task", Arguments: `{"tasks":["a"]}`}, {Name: "delegate_task", Arguments: `{"tasks":["b"]}`}}
	if p.batchNeedsOrder(delegating) {
		t.Fatal("a reply of nothing but delegations must stay parallel")
	}
	for _, other := range []inference.ToolCall{
		{Name: "read", Arguments: `{"path":"a.go"}`},
		{Name: "shell", Arguments: `{"command":"ls -la"}`},
		{Name: "web_fetch", Arguments: `{"url":"https://example.com"}`},
	} {
		delegate := inference.ToolCall{Name: "delegate_task", Arguments: `{"tasks":["a"]}`}
		for _, calls := range [][]inference.ToolCall{{delegate, other}, {other, delegate}} {
			if !p.batchNeedsOrder(calls) {
				t.Fatalf("delegate_task next to %q must run in order: the helper may write", other.Name)
			}
		}
	}
	caller.Close()
}

// A helper started through the tools manager is still a helper: next to any
// other call the reply keeps the emitted order; two of them stay side by side.
func TestBatchOrderDelegationThroughToolsManager(t *testing.T) {
	caller := readsCaller(t)
	p := &TurnProcessor{tools: caller}
	running := func(tasks string) inference.ToolCall {
		return inference.ToolCall{Name: "tools", Arguments: `{"action":"run","name":"delegate_task","arguments":{"tasks":[` + tasks + `]}}`}
	}
	calls := []inference.ToolCall{running("\"a\""), {Name: "read", Arguments: `{"path":"a.go"}`}}
	if !p.batchNeedsOrder(calls) {
		t.Fatal("a delegate_task started through tools next to another call must run in order")
	}
	if p.batchNeedsOrder([]inference.ToolCall{running("\"a\""), running("\"b\"")}) {
		t.Fatal("a reply of nothing but delegations must stay parallel, even through tools")
	}
	caller.Close()
}

// A tool that only runs code (an MCP or code-interpreter style tool) may still
// change something, so its reply is a sequence even beside plain reads.
func TestBatchOrderExecutesCodeOnlyToolRunsInOrder(t *testing.T) {
	caller := readsCaller(t)
	caller.RegisterNative(core.ToolSpec{Name: "mcp_run", Metadata: core.ToolMetadata{AlwaysVisible: true, Capabilities: core.ToolCapabilities{ExecutesCode: true}}}, func(context.Context, *core.ToolCall) (string, error) {
		return "ok", nil
	})
	p := &TurnProcessor{tools: caller}
	calls := []inference.ToolCall{{Name: "mcp_run", Arguments: `{"code":"print(1)"}`}, {Name: "read", Arguments: `{"path":"a.go"}`}}
	if !p.batchNeedsOrder(calls) {
		t.Fatal("a tool whose capabilities say only ExecutesCode may change something")
	}
	if p.batchHaltsOnFailure(calls) {
		t.Fatal("running code is not a file edit, so its failure must not skip the reply")
	}
	caller.Close()
}

func TestBatchOrderOfReadsStaysParallel(t *testing.T) {
	caller := readsCaller(t)
	p := &TurnProcessor{tools: caller}
	batches := [][]inference.ToolCall{
		[]inference.ToolCall{{Name: "read", Arguments: `{"path":"a.go"}`}, {Name: "read", Arguments: `{"path":"b.go"}`}},
		[]inference.ToolCall{{Name: "shell", Arguments: `{"command":"ls -la"}`}, {Name: "shell", Arguments: `{"command":"cat a.go | head -5"}`}},
		[]inference.ToolCall{{Name: "unknown_tool", Arguments: `{"path":"a.go"}`}, {Name: "read", Arguments: `{"path":"b.go"}`}},
		[]inference.ToolCall{{Name: "delegate_task", Arguments: `{"tasks":["a"]}`}, {Name: "delegate_task", Arguments: `{"tasks":["b"]}`}},
		[]inference.ToolCall{{Name: "tools", Arguments: `{"action":"run","name":"read","arguments":{"path":"a.go"}}`}, {Name: "read", Arguments: `{"path":"b.go"}`}},
	}
	for _, calls := range batches {
		if p.batchNeedsOrder(calls) || p.batchHaltsOnFailure(calls) {
			t.Fatalf("a reply of only reads must stay parallel, first call %q", calls[0].Name)
		}
	}
	caller.Close()
}

// The batch decision asks the shell tool's own rules, so it never grows a
// second allowlist: only a line that cannot be proven read-only may change
// something.
func TestBatchOrderShellLineClassification(t *testing.T) {
	caller := readsCaller(t)
	p := &TurnProcessor{tools: caller}
	for _, tc := range []struct {
		args    string
		ordered bool
	}{
		{`{"command":"ls -la"}`, false},
		{`{"command":"cat a.go | head -5"}`, false},
		{`{"command":"mkdir -p out"}`, true},
		{`{"command":"ls > out.txt"}`, true},
		{`{"command":"go run ."}`, true},
		{`{"command":"ls |"}`, true},
		{`{"command":"ls {a,b}"}`, true},
		{`{"command":"touch a.txt"}`, true},
		{`{}`, true},
	} {
		calls := []inference.ToolCall{{Name: "shell", Arguments: tc.args}, {Name: "shell", Arguments: `{"command":"ls -la"}`}}
		if p.batchNeedsOrder(calls) != tc.ordered {
			t.Fatalf("shell call %q: expected ordered=%v", tc.args, tc.ordered)
		}
	}
	caller.Close()
}

// Two shell commands are not known to depend on each other: the failing one
// must not skip the next, unlike a failed file edit.
func TestNativeBatchFailingShellDoesNotSkipNextShellCall(t *testing.T) {
	caller := readsCaller(t)
	ran := &callLog{}
	caller.RegisterNative(core.ToolSpec{Name: "shell", Metadata: core.ToolMetadata{AlwaysVisible: true, Capabilities: core.ToolCapabilities{ExecutesCode: true}}},
		func(_ context.Context, call *core.ToolCall) (string, error) {
			ran.record(string(call.Arguments))
			if string(call.Arguments) == `{"command":"mkdir out"}` {
				return "", errors.New("mkdir: cannot create directory 'out': File exists")
			}
			return "ran", nil
		})
	p := &TurnProcessor{sessionID: "s1", syntax: syntax.NewTaggedJSONSyntax(), codec: OpenAINativeToolCodec{}, tools: caller, logger: zap.NewNop()}
	calls := []inference.ToolCall{
		{ID: "one", Name: "shell", Arguments: `{"command":"mkdir out"}`},
		{ID: "two", Name: "shell", Arguments: `{"command":"mkdir other"}`},
	}
	result, messages, err := p.Process(context.Background(), 0, ModelTurn{Completion: completionOutput{toolCalls: calls}})
	caller.Close()
	if err != nil {
		t.Fatal(err)
	}
	if got := ran.lines(); len(got) != 2 {
		t.Fatalf("shell ran [%s], want both calls", strings.Join(got, " | "))
	}
	if result.toolCallCount != 2 || len(messages) != len(calls)+1 {
		t.Fatalf("turn reported %d calls and %d messages, want 2 and %d", result.toolCallCount, len(messages), len(calls)+1)
	}
	if strings.Contains(messages[len(messages)-1].Content, "skipped:") {
		t.Fatalf("second shell call got a skip stub: %q", messages[len(messages)-1].Content)
	}
}

// A cancel mid-reply stops the calls that have not started yet; each still
// gets a result so the transcript keeps one entry per emitted call.
func TestNativeBatchOrderedStopsRemainingCallsOnCancel(t *testing.T) {
	caller := readsCaller(t)
	ran := &callLog{}
	var interrupt func()
	caller.RegisterNative(core.ToolSpec{Name: "shell", Metadata: core.ToolMetadata{AlwaysVisible: true, Capabilities: core.ToolCapabilities{ExecutesCode: true}}},
		func(_ context.Context, call *core.ToolCall) (string, error) {
			ran.record(string(call.Arguments))
			if string(call.Arguments) == `{"command":"sleep 1"}` {
				interrupt()
			}
			return "ran", nil
		})
	ctx, cancel := context.WithCancel(context.Background())
	interrupt = cancel
	p := &TurnProcessor{sessionID: "s1", syntax: syntax.NewTaggedJSONSyntax(), codec: OpenAINativeToolCodec{}, tools: caller, logger: zap.NewNop()}
	calls := []inference.ToolCall{
		{ID: "one", Name: "shell", Arguments: `{"command":"sleep 1"}`},
		{ID: "two", Name: "shell", Arguments: `{"command":"ls -la"}`},
	}
	result, messages, err := p.Process(ctx, 0, ModelTurn{Completion: completionOutput{toolCalls: calls}})
	caller.Close()
	if err != nil {
		t.Fatal(err)
	}
	if got := ran.lines(); len(got) != 1 || got[0] != `{"command":"sleep 1"}` {
		t.Fatalf("shell ran [%s], want only the interrupted call", strings.Join(got, " | "))
	}
	if len(messages) != len(calls)+1 {
		t.Fatalf("turn produced %d messages, want one result per call plus the assistant turn", len(messages))
	}
	last := messages[len(messages)-1]
	if !strings.Contains(last.Content, "canceled") {
		t.Fatalf("the unstarted call got %q, want a canceled result", last.Content)
	}
	if result.toolCallCount != 1 {
		t.Fatalf("turn counted %d calls, want only the one that ran", result.toolCallCount)
	}
}

func TestBatchOrderWritesRunInOrder(t *testing.T) {
	caller := readsCaller(t)
	p := &TurnProcessor{tools: caller}
	batches := [][]inference.ToolCall{
		[]inference.ToolCall{{Name: "shell", Arguments: `{"command":"mkdir -p out"}`}, {Name: "shell", Arguments: `{"command":"touch out/a"}`}},
		[]inference.ToolCall{{Name: "shell", Arguments: `{"command":"sleep 1; echo one >> f.txt"}`}, {Name: "shell", Arguments: `{"command":"echo two >> f.txt"}`}},
		[]inference.ToolCall{{Name: "apply_patch", Arguments: `{"path":"a.go","content":"x"}`}, {Name: "shell", Arguments: `{"command":"ls -la"}`}},
		[]inference.ToolCall{{Name: "tools", Arguments: `{"action":"enable","names":["code_interpreter"]}`}, {Name: "read", Arguments: `{"path":"a.go"}`}},
		[]inference.ToolCall{{Name: "shell", Arguments: `{"command":"ls missing"}`}, {Name: "shell", Arguments: `{"command":"echo ok > g.txt"}`}},
	}
	for _, calls := range batches {
		if !p.batchNeedsOrder(calls) {
			t.Fatalf("call %q may change something, so the reply must run in order", calls[0].Name)
		}
	}
	// Two shell commands are not known to depend on each other: a failing one
	// must not skip the rest of the reply.
	if p.batchHaltsOnFailure(batches[0]) || p.batchHaltsOnFailure(batches[4]) {
		t.Fatal("a failing shell command must not skip the later calls")
	}
	// A failed file edit keeps today's rule: the rest of the reply is skipped.
	if !p.batchHaltsOnFailure(batches[2]) {
		t.Fatal("a failed edit must still skip the rest of the reply")
	}
	caller.Close()
}
