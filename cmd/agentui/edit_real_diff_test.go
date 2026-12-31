package agentui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
	"github.com/invokr-agent/invokr/tools"
	"github.com/invokr-agent/invokr/tools/core"
)

// runEdit makes the real tool change file and feeds the chat log the events of
// that call. It returns the settled block and the result the model gets.
func runEdit(t *testing.T, file, args string) (block, result string) {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	bus, log := events.NewOrderedDispatcher(nil), newChatLog(progressAll)
	var wire strings.Builder
	defer registerToolEvents(bus, nil, func(ev events.Event) {
		if data, err := json.Marshal(ev.Audit); err != nil {
			t.Error(err)
		} else {
			wire.Write(data)
		}
		log.ApplyEvent(ev)
	}, nil)()
	policy := approval.NewPolicy(approval.YOLO, false)
	caller := tools.NewCaller(core.CallerDeps{App: config.AppConfig{Workspace: config.WorkspaceConfig{Root: root}}, Policy: policy, Dispatcher: bus})
	defer caller.Close()

	payload := events.ToolPayload{ID: "1", Name: "edit", Arguments: args}
	started := payload
	bus.Dispatch(t.Context(), events.Event{Type: events.EventToolStarted, Tool: &started})
	out, err := caller.HandleCall(context.WithValue(t.Context(), core.ToolCallIDKey{}, "1"), &core.ToolCall{Name: "edit", Arguments: []byte(args)})
	done, kind := payload, events.EventToolCompleted
	if done.Output = out; err != nil {
		done.Error, kind = err.Error(), events.EventToolFailed
	}
	bus.Dispatch(t.Context(), events.Event{Type: kind, Tool: &done})
	if strings.Contains(wire.String(), "context") {
		t.Fatalf("the file's contents are in the events' JSON: %s", wire.String())
	}
	var b strings.Builder
	writeMessage(&b, *log.Last(), 80, "")
	return ansi.Strip(b.String()), out
}

func TestSettledEditShowsTheRealChange(t *testing.T) {
	for _, tc := range []struct {
		name, file, args, result string
		want, not                []string
	}{
		{name: "line of the replaced text", file: "a\nb\ncontext\n", args: `{"path":"a.txt","edits":[{"oldText":"a","newText":"b"}]}`,
			result: `{"path":"a.txt","action":"update","replaced":1}`,
			want:   []string{"+1 −1", "1 - a", "1 + b", "2   b"}},
		{name: "loose match shows the file's text", file: "context\n\tif  a {\n", args: `{"path":"a.txt","edits":[{"oldText":"if a {","newText":"if b {"}]}`,
			result: `{"path":"a.txt","action":"update","replaced":1}`,
			want:   []string{"+1 −1", "-     if  a {", "+     if b {"}, not: []string{"- if a {"}},
		{name: "overwrite", file: "context\nold\n", args: `{"path":"a.txt","content":"context\nnew\n"}`,
			result: `{"path":"a.txt","action":"overwrite","replaced":1}`,
			want:   []string{"+1 −1", "- old", "+ new"}},
		{name: "new file", file: "", args: `{"path":"b.txt","content":"fresh\n"}`,
			result: `{"path":"b.txt","action":"create","replaced":1}`,
			want:   []string{"b.txt +1 −0", "+ fresh"}},
		{name: "delete", file: "context\ngone\n", args: `{"path":"a.txt","delete":true}`,
			result: `{"path":"a.txt","action":"delete","replaced":0}`,
			want:   []string{"+0 −2", "- gone"}},
		{name: "no change", file: "context\nsame\n", args: `{"path":"a.txt","edits":[{"oldText":"same","newText":"same"}]}`,
			result: `{"path":"a.txt","action":"no change","replaced":0}`, not: []string{"−", "- same"}},
		{name: "dry run", file: "context\nsame\n", args: `{"path":"a.txt","dry_run":true,"edits":[{"oldText":"same","newText":"other"}]}`,
			result: `{"path":"a.txt","action":"update","replaced":1,"dry_run":true}`, not: []string{"−", "- same"}},
		{name: "failed", file: "context\nsame\n", args: `{"path":"a.txt","edits":[{"oldText":"missing","newText":"other"}]}`,
			not: []string{"−", "+ other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			block, result := runEdit(t, tc.file, tc.args)
			if result != tc.result {
				t.Fatalf("result = %s", result)
			}
			for _, want := range tc.want {
				if !strings.Contains(block, want) {
					t.Errorf("missing %q in\n%s", want, block)
				}
			}
			for _, not := range tc.not {
				if strings.Contains(block, not) {
					t.Errorf("unwanted %q in\n%s", not, block)
				}
			}
		})
	}
}

// A failure after the approval leaves the approved diff undrawn: it was not made.
func TestApprovedEditThatFailedShowsNoDiff(t *testing.T) {
	log := newChatLog(progressAll)
	call := events.ToolPayload{ID: "1", Name: "edit", Arguments: editedArgs}
	log.ApplyEvent(events.Event{Type: events.EventToolStarted, Tool: &call})
	log.insertAboveRunning("edit", message{role: "tool", text: "approval granted: edit"}, &approval.FileDiff{Path: "README.md", Before: "alpha\n", After: "omega\n"})
	failed := call
	failed.Error = "README.md changed since it was read"
	log.ApplyEvent(events.Event{Type: events.EventToolFailed, Tool: &failed})
	if got := ansi.Strip(log.Content(80, "")); strings.Contains(got, "omega") || strings.Contains(got, "−1") {
		t.Fatalf("a failed edit drew a diff:\n%s", got)
	}
}

func TestResumedEditStillDraws(t *testing.T) {
	log := newChatLog(progressAll)
	log.appendTranscript(turn.TranscriptMessage{Role: "assistant", Text: "ok", ExecutionEvidence: []turn.ExecutionEvidence{{CallID: "1", Tool: "edit", Outcome: "completed", Arguments: `{"path":"README.md"}`}}})
	if got := ansi.Strip(log.Content(80, "")); !strings.Contains(got, "README.md") {
		t.Fatalf("resumed edit = %q", got)
	}
}

func TestPlainModeSkipsTheFileChange(t *testing.T) {
	var out strings.Builder
	r := plainResponseRenderer{out: &out, errOut: &out}
	r.handleEvent(events.Event{Type: events.EventAudit, Audit: &events.AuditPayload{Action: "edit"}})
	if out.String() != "" {
		t.Fatalf("printed %q", out.String())
	}
}

func TestAuditWithoutAChangeIsIgnored(t *testing.T) {
	log := newChatLog(progressAll)
	log.ApplyEvent(events.Event{Type: events.EventToolStarted, Tool: &events.ToolPayload{ID: "1", Name: "edit", Arguments: editedArgs}})
	for _, audit := range []*events.AuditPayload{nil, {Tool: "edit"}, {Tool: "edit", Change: &events.FileChange{CallID: "1", After: "x"}}} {
		log.ApplyEvent(events.Event{Type: events.EventAudit, Audit: audit})
	}
	if log.Len() != 1 || log.Last().editFile != (patchSection{}) {
		t.Fatalf("log = %+v", log.messages)
	}
}
