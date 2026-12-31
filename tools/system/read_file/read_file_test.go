package read_file

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/system/workspace"
)

func testPolicy(t *testing.T, allowHidden bool) (workspace.Policy, string) {
	t.Helper()
	root := t.TempDir()
	return workspace.NewWorkspacePolicy(config.WorkspaceConfig{Root: root, AllowHiddenPaths: allowHidden}), root
}

func TestReadFileReturnsVerbatimContent(t *testing.T) {
	wsp, root := testPolicy(t, false)
	content := "line one\nline two\nline three\n"
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := runReadFile(context.Background(), "a.txt", readArgs{}, wsp, maxResultBytes)
	if err != nil {
		t.Fatalf("runReadFile: %v", err)
	}
	if got != content {
		t.Fatalf("content = %q", got)
	}
}

func TestReadFileRejectsTraversalAndSymlinkEscape(t *testing.T) {
	wsp, root := testPolicy(t, false)
	if err := os.Symlink("/etc", filepath.Join(root, "etc-link")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../../../../etc/passwd", "etc-link/passwd"} {
		if _, err := runReadFile(context.Background(), path, readArgs{}, wsp, maxResultBytes); err == nil {
			t.Fatalf("expected %q to be rejected", path)
		} else if !strings.Contains(err.Error(), "outside allowed workspace roots") {
			t.Fatalf("unexpected error for %q: %v", path, err)
		}
	}
}

func TestReadFileRejectsHiddenPathUnlessAllowed(t *testing.T) {
	wsp, root := testPolicy(t, false)
	if err := os.WriteFile(filepath.Join(root, ".hidden"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runReadFile(context.Background(), ".hidden", readArgs{}, wsp, maxResultBytes); err == nil || !strings.Contains(err.Error(), "hidden") {
		t.Fatalf("expected hidden-path rejection, got %v", err)
	}
	allowed := workspace.NewWorkspacePolicy(config.WorkspaceConfig{Root: root, AllowHiddenPaths: true})
	if got, err := runReadFile(context.Background(), ".hidden", readArgs{}, allowed, maxResultBytes); err != nil || got != "secret" {
		t.Fatalf("allow_hidden_paths read = %q, %v", got, err)
	}
}

func TestReadFileRejectsDirectoryAndBinaryFile(t *testing.T) {
	wsp, root := testPolicy(t, false)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := runReadFile(context.Background(), "sub", readArgs{}, wsp, maxResultBytes); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected directory rejection, got %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "img.png"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runReadFile(context.Background(), "img.png", readArgs{}, wsp, maxResultBytes); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("expected binary-extension rejection, got %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "nul.txt"), []byte("ok\nbad\x00line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runReadFile(context.Background(), "nul.txt", readArgs{}, wsp, maxResultBytes); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("expected mid-file NUL rejection, got %v", err)
	}
}

func TestReadFilePagesWithOffsetAndLimit(t *testing.T) {
	wsp, root := testPolicy(t, false)
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "p.txt"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := runReadFile(context.Background(), "p.txt", readArgs{Offset: 3, Limit: 2}, wsp, maxResultBytes)
	if err != nil {
		t.Fatalf("runReadFile: %v", err)
	}
	want := "line 3\nline 4\n[read: lines 3-4 of 10 (truncated); call again with {\"offset\":5}]"
	if got != want {
		t.Fatalf("paged read = %q, want %q", got, want)
	}
}

// A small model sends {"path":"a.txt"} or {"paths":"a.txt"}, and may repeat
// the key in another spelling; every accepted form has to decode to the same
// files the approval layer saw.
func TestReadCallDecodesEveryPathForm(t *testing.T) {
	for _, given := range []struct {
		arguments string
		paths     []string
		offset    int
	}{
		{`{"paths":["a.txt","b.txt"]}`, []string{"a.txt", "b.txt"}, 0},
		{`{"paths":"a.txt"}`, []string{"a.txt"}, 0},
		{`{"path":"a.txt"}`, []string{"a.txt"}, 0},
		{`{"Path":"a.txt"}`, []string{"a.txt"}, 0},
		{`{"Paths":["a.txt","b.txt"]}`, []string{"a.txt", "b.txt"}, 0},
		{`{"path":"b.txt","paths":["a.txt"]}`, []string{"a.txt"}, 0},
		{`{"paths":"b.txt","Paths":["a.txt"]}`, []string{"a.txt"}, 0},
		{`{"paths":["a.txt"],"Paths":"b.txt"}`, []string{"b.txt"}, 0},
		{`{"paths":[],"path":"a.txt"}`, []string{"a.txt"}, 0},
		{`{"paths":null,"path":"a.txt"}`, []string{"a.txt"}, 0},
		{`{"paths":"","path":"a.txt"}`, []string{"a.txt"}, 0},
		{`{"paths":"[\"a.txt\",\"b.txt\"]"}`, []string{"a.txt", "b.txt"}, 0},
		{`{"path":"p.txt","offset":3,"limit":2}`, []string{"p.txt"}, 3},
	} {
		call := &core.ToolCall{Name: "read", Arguments: []byte(given.arguments)}
		args, err := decodeCall(call)
		if err != nil || !slices.Equal(args.Paths, given.paths) || args.Offset != given.offset {
			t.Fatalf("%s: %v, %v", given.arguments, args.Paths, err)
		}
		if listed, err := ReadPaths(call); err != nil || !slices.Equal(listed, given.paths) {
			t.Fatalf("%s: approval sees %v, %v", given.arguments, listed, err)
		}
	}
}

func TestReadSaysWhenTheRangeIsIgnored(t *testing.T) {
	wsp, root := testPolicy(t, false)
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(strings.Repeat(name+"\n", 3000)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	caller := &captureRegistrar{}
	RegisterReadFileTool(caller, wsp, config.AgentConfig{})
	read := func(arguments string) string {
		t.Helper()
		got, err := caller.handler(context.Background(), &core.ToolCall{Name: "read", Arguments: []byte(arguments)})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const note = "[offset/limit ignored: they apply only when one file is read]\n"
	plain := read(`{"paths":["a.txt","b.txt"]}`)
	if !strings.HasPrefix(plain, "=== a.txt ===\n") {
		t.Fatalf("batch without a range starts with %.80q", plain)
	}
	for _, given := range []string{`"offset":2`, `"limit":5`, `"offset":2,"limit":5`} {
		got := read(`{"paths":["a.txt","b.txt"],` + given + `}`)
		if !strings.HasPrefix(got, note+"=== a.txt ===\n") || len(got) > maxResultBytes {
			t.Fatalf("%s: %d bytes, starts with %.120q", given, len(got), got)
		}
	}
	// One file named twice is one file: read once, and the range applies.
	if got := read(`{"paths":["a.txt","a.txt"],"offset":3000}`); got != "a.txt\n" {
		t.Fatalf("same path twice = %.120q", got)
	}
	if got := read(`{"paths":["a.txt","b.txt","a.txt"]}`); got != plain {
		t.Fatalf("a repeated path changes the batch: %.120q", got)
	}
}

// A wrong type is reported, not turned into a guessed filename; a null or
// empty `paths` names no file at all, so the call still asks for paths.
func TestReadCallRejectsWrongPathTypes(t *testing.T) {
	for _, arguments := range []string{`{}`, `{"paths":null}`, `{"paths":""}`} {
		args, err := decodeCall(&core.ToolCall{Name: "read", Arguments: []byte(arguments)})
		if err == nil || !strings.Contains(err.Error(), "paths is required") {
			t.Fatalf("%s decoded to %v, %v", arguments, args.Paths, err)
		}
	}
	for _, arguments := range []string{`{"paths":5}`, `{"paths":[5]}`, `{"paths":{"a":"b"}}`, `{"path":5}`} {
		if args, err := decodeCall(&core.ToolCall{Name: "read", Arguments: []byte(arguments)}); err == nil {
			t.Fatalf("%s decoded to %v", arguments, args.Paths)
		}
	}
}

func TestReadFileTruncationMarkerAbsentOnCompleteRead(t *testing.T) {
	wsp, root := testPolicy(t, false)
	if err := os.WriteFile(filepath.Join(root, "s.txt"), []byte("only line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := runReadFile(context.Background(), "s.txt", readArgs{}, wsp, maxResultBytes)
	if err != nil {
		t.Fatalf("runReadFile: %v", err)
	}
	if strings.Contains(got, "[read:") {
		t.Fatalf("complete read carries a marker: %q", got)
	}
}

type captureRegistrar struct {
	specs   []core.ToolSpec
	handler core.NativeHandler
}

func (r *captureRegistrar) RegisterNative(spec core.ToolSpec, handler core.NativeHandler) {
	r.specs, r.handler = append(r.specs, spec), handler
}
func (r *captureRegistrar) HasNative(string) bool      { return false }
func (r *captureRegistrar) NativeSource(string) string { return "" }
func (r *captureRegistrar) ReplaceNativeToolsBySource(string, []core.DynamicNativeTool) []string {
	return nil
}

func TestReadFileMetadataIsReadOnly(t *testing.T) {
	wsp, _ := testPolicy(t, false)
	registrar := &captureRegistrar{}
	RegisterReadFileTool(registrar, wsp, config.AgentConfig{})
	if len(registrar.specs) != 1 {
		t.Fatalf("registered specs = %d, want 1", len(registrar.specs))
	}
	spec := registrar.specs[0]
	if spec.Name != "read" {
		t.Fatalf("name = %q", spec.Name)
	}
	caps := spec.Metadata.Capabilities
	if caps.ExecutesCode || !caps.ReadsWorkspace || caps.WritesWorkspace {
		t.Fatalf("capabilities = %+v, want read-only workspace", caps)
	}
	// The tolerated call shapes stay unadvertised: the model is still told paths.
	properties, _ := spec.Parameters["properties"].(map[string]any)
	if properties["path"] != nil || properties["paths"] == nil || properties["offset"] == nil || properties["limit"] == nil {
		t.Fatalf("advertised properties = %v", properties)
	}
}

// A guessed filename gets the next step, not the host path (#572).
func TestReadFileMissingPathPointsAtFileSearch(t *testing.T) {
	wsp, _ := testPolicy(t, false)
	_, err := runReadFile(context.Background(), "internal/render/detail.go", readArgs{}, wsp, maxResultBytes)
	if err == nil || !strings.Contains(err.Error(), `"internal/render/detail.go" does not exist; run file_search`) || strings.Contains(err.Error(), "/tmp") {
		t.Fatalf("err = %v", err)
	}
}

func TestReadFilesBatchesUnderOneResult(t *testing.T) {
	wsp, root := testPolicy(t, false)
	for name, body := range map[string]string{"a.go": "package a\n", "b.go": "package b\n" + strings.Repeat("// b\n", 200), "big.txt": strings.Repeat("x", maxResultBytes) + "\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := runReadFiles(context.Background(), []string{"a.go", "missing.go", "b.go", "big.txt"}, wsp, maxResultBytes)
	for _, want := range []string{"=== a.go ===\npackage a\n", "=== b.go ===\npackage b\n", "=== missing.go ===\nerror: ", "not read (would exceed one result; read them in another call): big.txt"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if len(got) > maxResultBytes {
		t.Fatalf("batch result %d bytes exceeds the budget", len(got))
	}
}

type approverFunc func(context.Context, approval.Request) (approval.Decision, error)

func (f approverFunc) RequestApproval(ctx context.Context, req approval.Request) (approval.Decision, error) {
	return f(ctx, req)
}

// A batch mixing workspace and outside paths asks once, for the outside ones
// only; approving reads them all, denying refuses the call.
func TestReadOutsideWorkspaceAsksOncePerBatch(t *testing.T) {
	wsp, root := testPolicy(t, false)
	other := t.TempDir()
	for path, body := range map[string]string{filepath.Join(root, "in.txt"): "inside", filepath.Join(other, "a.txt"): "alpha", filepath.Join(other, "b.txt"): "beta"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{"in.txt", filepath.Join(other, "a.txt"), filepath.Join(other, "b.txt")}
	for _, approve := range []bool{true, false} {
		var asked []approval.Request
		p := approval.NewPolicy(approval.Manual, false)
		p.SetOutsideReads(true)
		ctx, done := p.Begin(context.Background(), approval.Request{Tool: "read"}, approverFunc(func(_ context.Context, req approval.Request) (approval.Decision, error) {
			asked = append(asked, req)
			return approval.Decision{Approved: approve, Reason: "no"}, nil
		}))
		err := approveOutside(ctx, paths, wsp)
		if len(asked) != 1 || len(asked[0].Paths) != 2 {
			t.Fatalf("approve=%v: prompts=%+v, want one for the two outside paths", approve, asked)
		}
		var denied *approval.DeniedError
		if approve {
			if err != nil {
				t.Fatalf("approved: %v", err)
			}
			if got := runReadFiles(ctx, paths, wsp, maxResultBytes); !strings.Contains(got, "inside") || !strings.Contains(got, "alpha") || !strings.Contains(got, "beta") {
				t.Fatalf("approved batch = %q", got)
			}
		} else if !errors.As(err, &denied) {
			t.Fatalf("denied: err=%v, want DeniedError", err)
		}
		done()
	}
}
