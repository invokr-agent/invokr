package read_file

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/invokr-agent/invokr/support/mathutil"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/system/workspace"
)

const (
	defaultLineLimit = 2000
	maxLineLimit     = 5000
	maxReadBytes     = 256 << 10
	// multiReadBytes keeps a multi-file read under the 4000-token spill gate
	// (constants.ToolResultGateTokens), so the files arrive in context rather
	// than as a spilled preview the model has to page (#577).
	multiReadBytes = 14000
	// Reserve space for omissions so headers, text and recovery guidance all fit.
	multiReadNoticeBytes = 1024
)

// PathList carries the files a read call names. The advertised shape is a
// list, but a small model sends one bare filename, or the list as a string;
// each decodes to the same files. A number, an object or a list that is not
// all strings is reported, never guessed at.
type PathList []string

func (paths *PathList) UnmarshalJSON(raw []byte) error {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		// A null or "" carries no name at all: leave paths empty so the caller
		// reports the missing paths rather than opening an empty filename.
		if single == "" {
			return nil
		}
		var packed []string
		if json.Unmarshal([]byte(strings.TrimSpace(single)), &packed) == nil {
			*paths = PathList(packed)
			return nil
		}
		*paths = PathList{single}
		return nil
	}
	var items []string
	if json.Unmarshal(raw, &items) != nil {
		return fmt.Errorf("paths must be a list of file paths or one file path")
	}
	*paths = PathList(items)
	return nil
}

type readArgs struct {
	Paths  PathList `json:"paths" desc:"Files to read, whole, each under a === path === header. Give every file you need in this one call; a single file is a list of one."`
	Path   string   `json:"path,omitempty"`
	Offset int      `json:"offset,omitempty" desc:"1-based first line to return. Defaults to 1."`
	Limit  int      `json:"limit,omitempty" desc:"Maximum lines to return, capped at 5000."`
}

func RegisterReadFileTool(c core.NativeRegistrar, wsp workspace.Policy) {
	core.Register(c, core.Tool[readArgs]{
		Spec: core.ToolSpec{
			Name: "read", Description: "Read workspace text verbatim. Batch needed files in paths; use a one-item list for one file. offset/limit apply only to single-file reads. Absolute paths outside the workspace need the user's approval when /reads ask is on.",
			Example:    `{"name":"read","arguments":{"paths":["README.md","src/app.py","src/models.py"]}}`,
			Parameters: core.SchemaFor[readArgs](core.WithOnly("paths", "offset", "limit")), Metadata: core.ReadWorkspaceMetadata("workspace", core.ToolCapabilities{ReadsWorkspace: true}),
		},
		Decode: decodeCall,
		Execute: func(ctx context.Context, args readArgs) (string, error) {
			if err := approveOutside(ctx, args.Paths, wsp); err != nil {
				return "", err
			}
			if len(args.Paths) == 1 {
				return runReadFile(ctx, args.Paths[0], args, wsp)
			}
			return runReadFiles(ctx, args.Paths, wsp), nil
		},
	})
}

// decodeCall is read's one argument decoder: `paths` wins when it names at
// least one file, otherwise the singular `path` does. Go's own key matching
// decides the winner when a call repeats the key as `paths` and `Paths`.
func decodeCall(call *core.ToolCall) (readArgs, error) {
	args, err := core.DecodeOptionalToolArgs[readArgs](call)
	if err != nil {
		return args, err
	}
	if len(args.Paths) == 0 && args.Path != "" {
		args.Paths = PathList{args.Path}
	}
	if len(args.Paths) == 0 {
		return args, errors.New("paths is required: a list of files to read, one entry for a single file")
	}
	return args, nil
}

// ReadPaths lists the files a read call opens. Approval uses it rather than
// parsing the arguments on its own: approval and read use the same decoder,
// so both see the same files.
func ReadPaths(call *core.ToolCall) ([]string, error) {
	args, err := decodeCall(call)
	return args.Paths, err
}

// approveOutside asks once for every path beyond the roots; denying it refuses
// the whole call. Paths that fail to resolve are left for runReadFile to report.
func approveOutside(ctx context.Context, paths []string, wsp workspace.Policy) error {
	var outside []string
	for _, path := range paths {
		if abs, ok, err := wsp.ResolveRead(ctx, path); err == nil && ok {
			outside = append(outside, abs)
		}
	}
	return workspace.AuthorizeOutsideReads(ctx, workspace.CommonDir(outside), outside...)
}

func runReadFile(ctx context.Context, path string, args readArgs, wsp workspace.Policy) (string, error) {
	abs, _, err := wsp.ResolveRead(ctx, path)
	if err != nil {
		return "", err
	}
	if !wsp.AllowsHiddenPath(wsp.DisplayPath(abs)) {
		return "", fmt.Errorf("path %q is hidden; set workspace.allow_hidden_paths to read it", path)
	}
	info, err := os.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		// The model guessed the name from the task text; the raw stat error
		// with the host path taught nothing and it guessed again (#572).
		return "", fmt.Errorf("path %q does not exist; run file_search for the name or list the directory with shell before reading", path)
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("path %q is not a regular file", path)
	}
	if workspace.ObviousBinaryExtension(abs) {
		return "", fmt.Errorf("path %q looks like a binary file; read returns text only", path)
	}
	window, err := workspace.ReadLineWindow(abs, max(args.Offset, 1), mathutil.ClampInt(args.Limit, defaultLineLimit, maxLineLimit), maxReadBytes)
	if err != nil {
		return "", err
	}
	return window.Text + window.Marker(), nil
}

// runReadFiles reads several files whole into one result. Pi reads a codebase
// in a handful of batched shell calls where invokr spent one read_file call
// per file (#577); this is the same batch as a native read. Files that would
// push the result past multiReadBytes are named, not silently dropped.
func runReadFiles(ctx context.Context, paths []string, wsp workspace.Policy) string {
	var b strings.Builder
	var skipped []string
	for _, p := range paths {
		text, err := runReadFile(ctx, p, readArgs{}, wsp)
		if err != nil {
			text = "error: " + err.Error()
		}
		entry := fmt.Sprintf("=== %s ===\n%s\n", p, strings.TrimSuffix(text, "\n"))
		if b.Len()+len(entry) > multiReadBytes-multiReadNoticeBytes {
			skipped = append(skipped, p)
			continue
		}
		b.WriteString(entry)
	}
	if len(skipped) > 0 {
		notice := fmt.Sprintf("=== not read (would exceed one result; read them in another call): %s ===\n", strings.Join(skipped, ", "))
		if len(notice) > multiReadNoticeBytes {
			notice = fmt.Sprintf("=== not read: %d requested paths exceeded the batch budget. Paths without a header above were omitted; use the original paths list to read them individually with offset/limit. ===\n", len(skipped))
		}
		b.WriteString(notice)
	}
	return b.String()
}
