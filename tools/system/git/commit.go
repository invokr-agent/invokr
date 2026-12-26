package git

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/support/strutil"
	"github.com/invokr-agent/invokr/tools/core/sandbox"
)

// commitPlan is a commit resolved before approval, with the paths it stages
// first: the prompt lists every file the commit will hold.
type commitPlan struct {
	add, commit []string // argv; add is nil when only the index is committed
	paths       []string
	files       string
	state       string // hash of what files lists, to refuse a commit of anything else
}

func prepareCommit(ctx context.Context, root string, args writeArgs) (*commitPlan, error) {
	p := &commitPlan{commit: args.argv, paths: args.Paths}
	if len(p.paths) > 0 {
		p.add = append([]string{"add", "--"}, p.paths...)
	}
	var err error
	p.files, p.state, err = commitContent(ctx, root, p.paths)
	return p, err
}

// commitContent lists the files a commit holds once paths are staged, and
// hashes the index and the content of those paths.
func commitContent(ctx context.Context, root string, paths []string) (files, state string, err error) {
	raw, err := gitProbe(ctx, root, "diff", "--cached", "--raw", "--no-abbrev", "--no-renames")
	if err != nil {
		return "", "", err
	}
	hash := sha256.New()
	_, _ = io.WriteString(hash, raw)
	names := map[string]string{}
	staged, err := statusEntries(ctx, root, "--untracked-files=no")
	if err != nil {
		return "", "", err
	}
	for _, entry := range staged {
		if entry[0] != ' ' {
			names[entry[3:]] = entry[:1]
		}
	}
	if len(paths) > 0 {
		top, err := gitProbe(ctx, root, "rev-parse", "--show-toplevel")
		if err != nil {
			return "", "", err
		}
		added, err := statusEntries(ctx, root, append([]string{"--untracked-files=all", "--"}, paths...)...)
		if err != nil {
			return "", "", err
		}
		for _, entry := range added {
			names[entry[3:]] = stagedLetter(entry)
			_, _ = io.WriteString(hash, entry)
			hashFile(hash, filepath.Join(top, entry[3:]))
		}
	}
	lines := make([]string, 0, len(names))
	for name, letter := range names {
		lines = append(lines, letter+"  "+strutil.OneLine(name))
	}
	slices.SortFunc(lines, func(a, b string) int { return cmp.Or(cmp.Compare(a[3:], b[3:]), cmp.Compare(a, b)) })
	return strings.Join(lines, "\n"), fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// statusEntries returns git's "XY name" status entries.
func statusEntries(ctx context.Context, root string, args ...string) ([]string, error) {
	// --branch puts a line first, so trimming the output costs no entry its blank.
	out, err := gitProbe(ctx, root, append([]string{"status", "--porcelain=v1", "-z", "--branch", "--no-renames"}, args...)...)
	return slices.DeleteFunc(strings.Split(out, "\x00"), func(entry string) bool {
		return len(entry) < 4 || strings.HasPrefix(entry, "## ")
	}), err
}

// stagedLetter is the change git add records for a status entry.
func stagedLetter(entry string) string {
	switch {
	case entry[1] == 'D':
		return "D"
	case entry[0] == 'A', entry[0] == '?':
		return "A"
	case entry[1] == ' ':
		return entry[:1]
	}
	return "M"
}

// hashFile adds a file's mode and content; what cannot be read adds its error.
func hashFile(hash io.Writer, path string) {
	info, err := os.Lstat(path)
	if err != nil {
		_, _ = io.WriteString(hash, "gone")
		return
	}
	_, _ = io.WriteString(hash, info.Mode().String())
	if info.Mode()&os.ModeSymlink != 0 {
		target, _ := os.Readlink(path)
		_, _ = io.WriteString(hash, target)
	}
	if !info.Mode().IsRegular() {
		return
	}
	file, err := os.Open(path) //nolint:gosec // a path git listed in this repository
	if err != nil {
		_, _ = io.WriteString(hash, err.Error())
		return
	}
	defer func() { _ = file.Close() }()
	_, _ = io.Copy(hash, file)
}

func (p *commitPlan) preview() string {
	return "Files in this commit:\n" + cmp.Or(p.files, "(none staged)")
}

func (p *commitPlan) request(root string) approval.Request {
	display := "git " + strings.Join(p.commit, " ")
	req := approval.Request{
		Confined: sandbox.Available(), Writes: true,
		Tool: writeToolName, Reason: "git_write modifies the repository", Tier: "write_workspace",
		Preview: p.preview(),
	}
	if p.add != nil {
		// A rule against either command also holds for the two together: Paths
		// is what a standing denial matches besides the subject.
		req.Paths = []string{"git " + strings.Join(p.add, " "), display}
		display = strings.Join(req.Paths, " && ")
	}
	req.Summary, req.Subject = "Run "+display, display
	req.Details = fmt.Sprintf("Command: %s\nRepository: %s\n%s", display, root, p.preview())
	return req
}

// stage refuses a commit of anything but what was asked about, then stages the
// paths.
func (p *commitPlan) stage(ctx context.Context, root string) error {
	_, state, err := commitContent(ctx, root, p.paths)
	if err != nil {
		return err
	}
	if state != p.state {
		return errors.New("nothing was committed: the files changed after the commit was asked about; send the commit again")
	}
	if p.add == nil {
		return nil
	}
	_, err = gitText(ctx, root, p.add...)
	return err
}
