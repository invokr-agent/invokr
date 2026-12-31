package read_file

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/constants"
	"github.com/invokr-agent/invokr/support/mathutil"
	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/system/workspace"
)

const (
	defaultLineLimit = 2000
	maxLineLimit     = 5000
	// maxResultBytes keeps a whole result, headers and markers included, under
	// the 32000 bytes the result gate lets a read have by default (agent,
	// resultGate.cap). A cut made there would lose the place to continue.
	maxResultBytes = 31000
	// markerBytes is the room a single read leaves for the lines after its text.
	markerBytes = 490
	// Reserve space for omissions so headers, text and recovery guidance all fit.
	multiReadNoticeBytes = 1024
	// A shorter part of a file than this is not worth a section of its own.
	minPartBytes = 1000

	rangeIgnoredNote = "[offset/limit ignored: they apply only when one file is read]\n"
)

// resultBytes is the size a read result may have under these settings: what the
// result gate passes on unchanged, less a small margin.
func resultBytes(settings config.AgentConfig) int {
	budget := cmp.Or(settings.ToolResultMaxTokens, constants.ToolResultGateTokens) * 4
	if strategy, ok := settings.ToolResultStrategies["read"]; !ok || strategy == constants.ToolResultStrategyCap {
		budget *= 2
	}
	return min(budget-budget/32, maxResultBytes)
}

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

func RegisterReadFileTool(c core.NativeRegistrar, wsp workspace.Policy, settings config.AgentConfig) {
	room := resultBytes(settings)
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
				return runReadFile(ctx, args.Paths[0], args, wsp, room)
			}
			note := ""
			if args.Offset != 0 || args.Limit != 0 {
				note = rangeIgnoredNote
			}
			return note + runReadFiles(ctx, args.Paths, wsp, room-len(note)), nil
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
	args.Paths = core.DedupPreserveOrder(args.Paths)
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

func runReadFile(ctx context.Context, path string, args readArgs, wsp workspace.Policy, room int) (string, error) {
	window, err := readWindow(ctx, path, args, wsp, room)
	return window.Text + window.Marker(""), err
}

func readWindow(ctx context.Context, path string, args readArgs, wsp workspace.Policy, room int) (workspace.LineWindow, error) {
	var none workspace.LineWindow
	abs, _, err := wsp.ResolveRead(ctx, path)
	if err != nil {
		return none, err
	}
	if !wsp.AllowsHiddenPath(wsp.DisplayPath(abs)) {
		return none, fmt.Errorf("path %q is hidden; set workspace.allow_hidden_paths to read it", path)
	}
	info, err := os.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		// The model guessed the name from the task text; the raw stat error
		// with the host path taught nothing and it guessed again (#572).
		return none, fmt.Errorf("path %q does not exist; run file_search for the name or list the directory with shell before reading%s", path, similarNames(ctx, path, abs, wsp))
	}
	if err != nil {
		return none, pathError(path, err)
	}
	if info.IsDir() {
		return none, fmt.Errorf("path %q is a folder, not a regular file; list it with ls in the shell tool", path)
	}
	if !info.Mode().IsRegular() {
		return none, fmt.Errorf("path %q is not a regular file", path)
	}
	if workspace.ObviousBinaryExtension(abs) {
		return none, fmt.Errorf("path %q looks like a binary file; read returns text only", path)
	}
	window, err := workspace.ReadLineWindow(ctx, abs, max(args.Offset, 1), mathutil.ClampInt(args.Limit, defaultLineLimit, maxLineLimit), room-min(markerBytes, room/2))
	if err != nil {
		return none, pathError(path, err)
	}
	window.File = wsp.RelDisplayPath(abs)
	if window.Total == 0 {
		window.Text = "[empty file]"
	}
	return window, nil
}

// pathError names the path as the model gave it; an error from the file system
// carries the host path instead.
func pathError(path string, err error) error {
	var hostErr *fs.PathError
	if errors.As(err, &hostErr) {
		err = hostErr.Err
	}
	return fmt.Errorf("path %q: %w", path, err)
}

func nameable(ctx context.Context, path string, wsp workspace.Policy) bool {
	target, err := wsp.Resolve(path)
	return err == nil && wsp.Allows(target) && !workspace.PathHasHiddenComponent(wsp.DisplayPath(target)) && !core.ReadDenied(ctx, wsp.RuleNames(path, target)...)
}

// similarNames lists up to three files next to a missing one whose name, without
// its extension, contains the missing name or is contained in it. It names only
// files read would open here: nothing hidden, denied or beyond the workspace.
func similarNames(ctx context.Context, path, abs string, wsp workspace.Policy) string {
	stem := func(name string) string { return strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name))) }
	want, names := stem(filepath.Base(abs)), []string{}
	entries, _ := os.ReadDir(filepath.Dir(abs))
	for _, entry := range entries {
		have := stem(entry.Name())
		similar := min(len(have), len(want)) > 2 && (strings.Contains(have, want) || strings.Contains(want, have))
		if len(names) < 3 && similar && !strings.HasPrefix(entry.Name(), ".") && !entry.IsDir() && nameable(ctx, filepath.Join(filepath.Dir(abs), entry.Name()), wsp) {
			names = append(names, fmt.Sprintf("%q", filepath.Join(filepath.Dir(path), entry.Name())))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "; similar names: " + strings.Join(names, ", ")
}

// runReadFiles reads several files into one result. Pi reads a codebase
// in a handful of batched shell calls where invokr spent one read_file call
// per file (#577); this is the same batch as a native read. A file that does not
// fit whole is cut at its own place; one without room for a part is named.
func runReadFiles(ctx context.Context, paths []string, wsp workspace.Policy, room int) string {
	windows := core.MapSlice(paths, func(path string) workspace.LineWindow {
		window, err := readWindow(ctx, path, readArgs{}, wsp, room)
		if err != nil {
			window.Text = "error: " + err.Error()
		}
		return window
	})
	var b strings.Builder
	var skipped []string
	for i, text := range fitSections(paths, windows, room) {
		b.WriteString(text)
		if text == "" {
			skipped = append(skipped, paths[i])
		}
	}
	if len(skipped) > 0 {
		notice := fmt.Sprintf("=== not read (would exceed one result; read them in another call): %s ===\n", strings.Join(skipped, ", "))
		if len(notice) > noticeBytes(room) {
			notice = fmt.Sprintf("=== not read: %d requested paths exceeded the batch budget. Paths without a header above were omitted; use the original paths list to read them individually with offset/limit. ===\n", len(skipped))
		}
		b.WriteString(notice)
	}
	return b.String()
}

func noticeBytes(room int) int { return min(multiReadNoticeBytes, room/4) }

func section(path string, window workspace.LineWindow) string {
	return fmt.Sprintf("=== %s ===\n%s\n", path, strings.TrimSuffix(window.Text+window.Marker(path), "\n"))
}

// fitSections renders the files within room bytes, in the order asked for. The
// smallest files are placed first and stay whole; those that no longer fit share
// what is left. A file without a useful share gets an empty section.
func fitSections(paths []string, windows []workspace.LineWindow, room int) []string {
	sections, order, total := make([]string, len(paths)), make([]int, len(paths)), 0
	for i := range paths {
		sections[i], order[i] = section(paths[i], windows[i]), i
		total += len(sections[i])
	}
	if total <= room {
		return sections
	}
	left := room - noticeBytes(room)
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(len(sections[a]), len(sections[b])) })
	var tooLong []int
	for _, i := range order {
		if len(sections[i]) > left {
			tooLong = append(tooLong, i)
			continue
		}
		left -= len(sections[i])
	}
	slices.Sort(tooLong)
	for n, i := range tooLong {
		share := left / max(1, min(len(tooLong)-n, left/minPartBytes))
		sections[i] = partialSection(paths[i], windows[i], share)
		left -= len(sections[i])
	}
	return sections
}

// partialSection cuts the file to a section of at most room bytes, or returns ""
// when that leaves no useful part.
func partialSection(path string, window workspace.LineWindow, room int) string {
	const digits = 40 // the marker's line numbers grow with the text
	frame := len(section(path, window.Cut(0))) + digits
	if room < max(minPartBytes, frame) {
		return ""
	}
	window = window.Cut(room - frame)
	if window.Text == "" {
		return ""
	}
	return section(path, window)
}
