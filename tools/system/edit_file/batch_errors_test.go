package edit_file

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/tools/core"
)

func TestEntriesThatChangeNothing(t *testing.T) {
	const file = "one\ntwo\ntwo\n"
	for _, tc := range []struct {
		name, want, fails string
		replaced          int
		ops               []editOp
	}{
		{name: "overlap with a real one", want: "uno\ntwo\ntwo\n", replaced: 1, ops: []editOp{{Old: "one\ntwo", New: "one\ntwo"}, {Old: "one", New: "uno"}}},
		{name: "found in two places", want: "uno\ntwo\ntwo\n", replaced: 1, ops: []editOp{{Old: "two", New: "two"}, {Old: "one", New: "uno"}}},
		{name: "found loosely", want: "uno\ntwo\ntwo\n", replaced: 1, ops: []editOp{{Old: "  two\ntwo", New: "  two\ntwo"}, {Old: "one", New: "uno"}}},
		{name: "copied with line numbers", want: "uno\ntwo\ntwo\n", replaced: 1, ops: []editOp{{Old: "line 2: two", New: "line 2: two"}, {Old: "one", New: "uno"}}},
		{name: "not found", fails: "edits[0]: oldText not found", ops: []editOp{{Old: "six", New: "six"}, {Old: "one", New: "uno"}}},
		{name: "all", want: file, ops: []editOp{{Old: "one", New: "one"}, {Old: "two", New: "two"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wsp, root := testPolicy(t)
			write(t, root, "a.txt", file)
			p, err := plan(t, wsp, editArgs{Path: "a.txt", Edits: tc.ops})
			if tc.fails != "" {
				if err == nil || !strings.Contains(err.Error(), tc.fails) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			out, err := runPreparedEdit(t.Context(), nil, p)
			if err != nil {
				t.Fatal(err)
			}
			var resp editResponse
			if err := json.Unmarshal([]byte(out), &resp); err != nil {
				t.Fatal(err)
			}
			if got := read(t, filepath.Join(root, "a.txt")); got != tc.want || resp.Replaced != tc.replaced || (resp.Action == "no change") != (tc.replaced == 0) {
				t.Fatalf("file %q, result %s", got, out)
			}
		})
	}
}

func TestAllFailingEntriesAreReported(t *testing.T) {
	const file = "alpha beta\ngamma delta\nx\n"
	ops := []editOp{{Old: "alpha bota", New: "1"}, {Old: "x", New: "2"}, {Old: "", New: "3"}, {Old: "gamma dolta", New: "4"}}
	_, _, err := applyOriginalOps(file, editArgs{Edits: slices.Clone(ops)}, "a.txt", "\n")
	if err == nil || strings.Contains(err.Error(), "edits[1]") || strings.Contains(err.Error(), "more") {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"edit a.txt: edits[0]: oldText not found", "\nedits[2]: empty oldText", "\nedits[3]: oldText not found", "starts at line 1", "starts at line 2"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}

	_, _, err = applyOriginalOps(file, editArgs{Edits: slices.Repeat([]editOp{{Old: "nothing like it", New: "1"}}, 7)}, "a.txt", "\n")
	if err == nil || !strings.Contains(err.Error(), "edits[4]") || strings.Contains(err.Error(), "edits[5]") || !strings.HasSuffix(err.Error(), "\nand 2 more") {
		t.Fatalf("err = %v", err)
	}
	if n := strings.Count(err.Error(), "alpha beta"); n != 1 {
		t.Fatalf("the whole file is quoted %d times:\n%v", n, err)
	}
}

func TestAmbiguousMatchNamesLines(t *testing.T) {
	_, _, err := replaceIn("a\nx\nx\na\n"+strings.Repeat("x\n", 5), "x", "y", false, "\n")
	if err == nil || !strings.Contains(err.Error(), "oldText matches 7 locations (lines 2, 3, 5, 6, 7, ...); include") {
		t.Fatalf("err = %v", err)
	}
	_, _, err = replaceIn("a\nx\nx\n", "x", "y", false, "\n")
	if err == nil || !strings.Contains(err.Error(), "(lines 2, 3);") {
		t.Fatalf("err = %v", err)
	}
}

func TestEditsAsOneObject(t *testing.T) {
	one := `{"oldText":"one","newText":"uno"}`
	quoted, _ := json.Marshal(one)
	list, _ := json.Marshal("[" + one + "]")
	for _, edits := range []string{one, string(quoted), string(list), "[" + one + "]"} {
		wsp, root := testPolicy(t)
		write(t, root, "a.txt", "one\n")
		p, err := prepareEdit(&core.ToolCall{Name: "edit", Arguments: []byte(`{"path":"a.txt","edits":` + edits + `}`)}, wsp)
		if err != nil || p.updated != "uno\n" {
			t.Fatalf("%s: %q, %v", edits, p.updated, err)
		}
	}
}

type refusingApprover struct{ asked int }

func (a *refusingApprover) RequestApproval(context.Context, approval.Request) (approval.Decision, error) {
	a.asked++
	return approval.Decision{}, nil
}

type toolRecorder struct {
	core.NativeRegistrar
	approver approval.Approver
	handler  core.NativeHandler
}

func (r *toolRecorder) Approver() approval.Approver { return r.approver }

func (r *toolRecorder) RegisterNative(_ core.ToolSpec, h core.NativeHandler) { r.handler = h }

func TestNoChangeNeitherAsksNorWrites(t *testing.T) {
	wsp, root := testPolicy(t)
	write(t, root, "a.txt", "one\n")
	path := filepath.Join(root, "a.txt")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	approver := &refusingApprover{}
	tool := &toolRecorder{approver: approver}
	RegisterEditFileTool(tool, nil, wsp)
	call := func(newText string) error {
		ctx, done := approval.NewPolicy(approval.Manual, false).Begin(t.Context(), approval.Request{Tool: "edit"}, approver)
		defer done()
		_, err := tool.handler(ctx, &core.ToolCall{Name: "edit", Arguments: []byte(`{"path":"a.txt","edits":[{"oldText":"one","newText":"` + newText + `"}]}`)})
		return err
	}
	if err := call("one"); err != nil || approver.asked != 0 {
		t.Fatalf("err = %v, asked %d times", err, approver.asked)
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("the file was written: %v, %v", after, err)
	}
	if err := call("uno"); err == nil || approver.asked != 1 {
		t.Fatalf("a real change: err = %v, asked %d times", err, approver.asked)
	}
}
