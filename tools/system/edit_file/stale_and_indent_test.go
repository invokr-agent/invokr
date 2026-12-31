package edit_file

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestStalePlanWritesNothing changes the disk between plan and write, as
// happens while the approval question is open.
func TestStalePlanWritesNothing(t *testing.T) {
	text := "mine\n"
	grow := func(t *testing.T, path string) {
		write(t, filepath.Dir(path), filepath.Base(path), "one\ntwo\nthree\n")
	}
	remove := func(t *testing.T, path string) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	relink := func(t *testing.T, path string) {
		write(t, filepath.Dir(path), "twin", "one\ntwo\n")
		remove(t, path)
		if err := os.Symlink("twin", path); err != nil {
			t.Fatal(err)
		}
	}
	edits := []editOp{{Old: "one", New: "uno"}}
	for _, tc := range []struct {
		name   string
		args   editArgs
		during func(*testing.T, string)
	}{
		{"edits", editArgs{Path: "a.txt", Edits: edits}, grow},
		{"edits through a symlink", editArgs{Path: "link.txt", Edits: edits}, grow},
		{"edits, file gone", editArgs{Path: "a.txt", Edits: edits}, remove},
		{"edits, file now a symlink", editArgs{Path: "a.txt", Edits: edits}, relink},
		{"content", editArgs{Path: "a.txt", Content: &text}, grow},
		{"content, file gone", editArgs{Path: "a.txt", Content: &text}, remove},
		{"delete", editArgs{Path: "a.txt", Delete: true}, grow},
		{"new file", editArgs{Path: "new.txt", Content: &text}, grow},
		{"new file, dangling symlink", editArgs{Path: "new.txt", Content: &text}, func(t *testing.T, path string) {
			if err := os.Symlink("nowhere", path); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wsp, root := testPolicy(t)
			write(t, root, "a.txt", "one\ntwo\n")
			if err := os.Symlink("a.txt", filepath.Join(root, "link.txt")); err != nil {
				t.Fatal(err)
			}
			p, err := plan(t, wsp, tc.args)
			if err != nil {
				t.Fatal(err)
			}
			tc.during(t, p.absPath)
			before, _ := os.ReadFile(p.absPath)
			_, err = runPreparedEdit(t.Context(), nil, p)
			if err == nil || !strings.Contains(err.Error(), "changed since it was read; read it again and repeat the edit") {
				t.Fatalf("err = %v", err)
			}
			if after, _ := os.ReadFile(p.absPath); string(after) != string(before) {
				t.Fatalf("file changed to %q", after)
			}
		})
	}
}

func TestWriteKeepsTheModeOfTheReplacedFile(t *testing.T) {
	wsp, root := testPolicy(t)
	write(t, root, "a.sh", "one\n")
	if err := os.Symlink("a.sh", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	p, err := plan(t, wsp, editArgs{Path: "link", Edits: []editOp{{Old: "one", New: "uno"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "a.sh"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := runPreparedEdit(t.Context(), nil, p); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(root, "a.sh")); err != nil || info.Mode().Perm() != 0o750 || read(t, filepath.Join(root, "link")) != "uno\n" {
		t.Fatalf("info %v, err %v", info, err)
	}
	if info, err := os.Lstat(filepath.Join(root, "link")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink replaced: %v, %v", info, err)
	}
}

func TestLooseMatchKeepsTheFilesIndentation(t *testing.T) {
	const python = "class Box:\n    def put(self, x):\n        if x:\n            self.add(x)\n\n        return self\n"
	op := editOp{Old: "    if x:\n        self.add(x)\n", New: "    if x is not None:\n        self.add(x)\n\n        self.n += 1\n"}
	const want = "class Box:\n    def put(self, x):\n        if x is not None:\n            self.add(x)\n\n            self.n += 1\n\n        return self\n"
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	for _, tc := range []struct {
		name, file, want string
		ops              []editOp
	}{
		{"four spaces short", python, want, []editOp{op}},
		{"CRLF", crlf(python), crlf(want), []editOp{op}},
		{"CRLF from the model too", crlf(python), crlf(want), []editOp{{Old: crlf(op.Old), New: crlf(op.New)}}},
		{"BOM", "\ufeff" + python, "\ufeff" + want, []editOp{op}},
		{"exact stays as sent", "        return self\n", "    return self\n", []editOp{{Old: "        return self", New: "    return self"}}},
		{"replace_all, each place its own shift", "  if a:\n    b\nx\n      if a:\n        b\n", "  if c:\n    b\nx\n      if c:\n        b\n",
			[]editOp{{Old: "if a: \n  b", New: "if c:\n  b", ReplaceAll: true}}},
		{"entries shifted differently", "    if a:\n        b\n\tif c:\n\t\td\n", "    if A:\n        b\n\tif C:\n\t\td\n",
			[]editOp{{Old: "  if a:\n      b", New: "  if A:\n      b"}, {Old: "if c: \n\td", New: "if C:\n\td"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wsp, root := testPolicy(t)
			write(t, root, "a.py", tc.file)
			p, err := plan(t, wsp, editArgs{Path: "a.py", Edits: tc.ops})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runPreparedEdit(t.Context(), nil, p); err != nil {
				t.Fatal(err)
			}
			if got := read(t, filepath.Join(root, "a.py")); got != tc.want || editApprovalRequest(p).Diff.After != got {
				t.Fatalf("got %q\nwant %q\nshown %q", got, tc.want, editApprovalRequest(p).Diff.After)
			}
		})
	}
}

func TestUnevenIndentationIsNotFound(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		op   editOp
		uses string
	}{
		"uneven":             {"x\n    if a:\n        b\n", editOp{Old: "  if a:\n   b", New: "  if c:\n   b"}, " (the file uses spaces)"},
		"tab against spaces": {"x\n\treturn 1\n", editOp{Old: "    return 1", New: "    return 2"}, " (the file uses tabs)"},
		"one place of two":   {"    if a:\n        b\nif a:\n  b\n", editOp{Old: "   if a:\n       b", New: "c", ReplaceAll: true}, " (the file uses spaces)"},
		"file has none":      {"return 1\n", editOp{Old: "\treturn 1\n", New: "return 2"}, "\n"},
	} {
		_, _, err := applyOriginalOps(tc.file, editArgs{Edits: []editOp{tc.op}}, "a.py", "\n")
		if err == nil || !strings.Contains(err.Error(), "closest match") || !strings.Contains(err.Error(), "oldText differs only in indentation"+tc.uses) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestShiftIndent(t *testing.T) {
	for _, tc := range []struct {
		name, matched, old, new, want string
		refused                       bool
	}{
		{name: "add 4 spaces", matched: "        a\n            b", old: "    a\n        b", new: "    c\n        d", want: "        c\n            d"},
		{name: "add a tab", matched: "\t\ta\n\t\t\tb", old: "\ta\n\t\tb", new: "\tc", want: "\t\tc"},
		{name: "new text is at the file's depth already", matched: "    a\n        b", old: "a\n    b", new: "    a\n\n        c", refused: true},
		{name: "deletion is no such case", matched: "    a\n        b", old: "a\n    b", new: "", want: ""},
		{name: "blank first line, then too deep", matched: "\n    a", old: "\na", new: "\n    c", refused: true},
		{name: "remove 4 spaces", matched: "    a\n        b", old: "        a\n            b", new: "        c\n            d", want: "    c\n        d"},
		{name: "remove, a new line is too shallow", matched: "a\n    b", old: "    a\n        b", new: "    c\nd", refused: true},
		{name: "no difference", matched: "  a", old: "  a ", new: "c\n    d", want: "c\n    d"},
		{name: "first line only", matched: "    a\n    b", old: "a\n    b", new: "c\n    d", want: "    c\n    d"},
		{name: "first line only, new one is indented", matched: "    a\n    b", old: "a\n    b", new: "    c\n    d", want: "    c\n    d"},
		{name: "first line only, but too deep", matched: "a\n    b", old: "  a\n    b", new: "c", refused: true},
		{name: "second line only", matched: "    a\n        b", old: "    a\n    b", new: "c", refused: true},
		{name: "uneven", matched: "    a\n        b", old: "  a\n   b", new: "c", refused: true},
		{name: "tab against spaces", matched: "\ta", old: "    a", new: "    c", refused: true},
		{name: "blank lines stay blank", matched: "    a\n\n    b", old: "a\n  \nb", new: "c\n\n  \nd", want: "    c\n\n  \n    d"},
		{name: "newline at the end of old and new", matched: "    a", old: "a\n", new: "c\n", want: "    c\n"},
		{name: "other number of lines", matched: "    a\n  x\n    b", old: "a\nb", new: "c", want: "    c"},
		{name: "only blank lines", matched: "\n  ", old: "  \n", new: "c", want: "c"},
	} {
		got, ok := shiftIndent(tc.matched, tc.old, tc.new)
		if got != tc.want || ok == tc.refused {
			t.Errorf("%s: got %q, %v", tc.name, got, ok)
		}
	}
}

func TestEditDistanceStopsEarlyWithTheSameResult(t *testing.T) {
	full := func(a, b string) int {
		prev := make([]int, len(b)+1)
		for j := range prev {
			prev[j] = j
		}
		for i := range len(a) {
			cur := []int{i + 1}
			for j := range len(b) {
				cost := 1
				if a[i] == b[j] {
					cost = 0
				}
				cur = append(cur, min(prev[j]+cost, cur[j]+1, prev[j+1]+1))
			}
			prev = cur
		}
		return prev[len(b)]
	}
	random := rand.New(rand.NewPCG(1, 2))
	text := func() string {
		b := make([]byte, random.IntN(24))
		for i := range b {
			b[i] = "abc"[random.IntN(3)]
		}
		return string(b)
	}
	for range 20000 {
		a, b, limit := text(), text(), random.IntN(26)
		if got, want := editDistance(a, b, limit), min(full(a, b), limit+1); got != want {
			t.Fatalf("editDistance(%q, %q, %d) = %d, want %d", a, b, limit, got, want)
		}
	}
}

func TestHopelessSearchEndsQuickly(t *testing.T) {
	var file, old strings.Builder
	for i := range 800 {
		fmt.Fprintf(&file, "\tif ready(alpha, %d) { // a stage of the whole run, long\n\t\trun(gamma, delta, epsilon, %d) // and then the next stage\n\t}\n", i, i)
	}
	old.WriteString("\t}\n")
	for range 39 {
		old.WriteString("\tvalue := compute(omega, beta, 42) // step\n")
	}
	started := time.Now()
	if _, _, err := replacementSpans(file.String(), old.String(), false); err != errOldNotFound {
		t.Fatalf("err = %v", err)
	}
	limit := 2 * time.Second
	if raceDetector {
		limit *= 10
	}
	took := time.Since(started)
	if t.Logf("took %v", took); took > limit {
		t.Fatal("too slow")
	}
}

func TestExactMatchDoesNotDoubleTheIndentation(t *testing.T) {
	for name, tc := range map[string]struct {
		file, want string // no want: refused
		op         editOp
	}{
		"new text has the indentation":        {"a\n    x\n", "", editOp{Old: "x", New: "    y"}},
		"tabs":                                {"\t\tx\n", "", editOp{Old: "x", New: "\t\ty\n\t\tz"}},
		"part of it is in oldText":            {"        x\n", "", editOp{Old: "    x", New: "        y"}},
		"deeper, but from where":              {"    x\n", "", editOp{Old: "x", New: "        x"}},
		"several lines":                       {"    x\n    z\n", "", editOp{Old: "x\n    z", New: "    y\n    z"}},
		"one place of two":                    {"  x\nx\n", "", editOp{Old: "x", New: "  y", ReplaceAll: true}},
		"deeper on purpose":                   {"    x\n", "        x\n", editOp{Old: "    x", New: "        x"}},
		"deeper on purpose, line end":         {"a\n  x\n", "a\n    x\n", editOp{Old: "\n  x", New: "\n    x"}},
		"both without":                        {"    x\n", "    y\n", editOp{Old: "x", New: "y"}},
		"both with the same part":             {"        x\n", "        y\n", editOp{Old: "    x", New: "    y"}},
		"wrapped in a block":                  {"    x\n", "    if a {\n        x\n    }\n", editOp{Old: "x", New: "if a {\n        x\n    }"}},
		"other whitespace than the file":      {"\tx\n", "\t  y\n", editOp{Old: "x", New: "  y"}},
		"text before the match":               {"a  x\n", "a    y\n", editOp{Old: "x", New: "  y"}},
		"no indentation in the file":          {"x\n", "    y\n", editOp{Old: "x", New: "    y"}},
		"the whitespace itself is the change": {"    x\n", "        x\n", editOp{Old: "  ", New: "    ", ReplaceAll: true}},
	} {
		got, _, err := applyOriginalOps(tc.file, editArgs{Edits: []editOp{tc.op}}, "a.py", "\n")
		if tc.want == "" {
			if err == nil || !strings.Contains(err.Error(), "newText would indent line ") || strings.Contains(err.Error(), "closest match") {
				t.Errorf("%s: got %q, err = %v", name, got, err)
			}
		} else if err != nil || got != tc.want {
			t.Errorf("%s: got %q, err = %v", name, got, err)
		}
	}
}

func TestDoubledIndentationHintNamesTheLine(t *testing.T) {
	_, _, err := applyOriginalOps("a\n\t\tx\n", editArgs{Edits: []editOp{{Old: "x", New: "\t\ty"}, {Old: "\tx", New: "\t\tz"}}}, "a.go", "\n")
	const hint = `newText would indent line 2 twice, because oldText leaves out its indentation "\t\t". Start oldText with that indentation, and newText with the one the line should get`
	if err == nil || strings.Count(err.Error(), hint) != 2 {
		t.Fatalf("err = %v", err)
	}
}

// A block whose body is no deeper than its first line was indented from column 0,
// while the file keeps the indentation in front of the match.
func TestExactMatchRefusesABlockBodyThatIsTooShallow(t *testing.T) {
	for name, tc := range map[string]struct {
		file, old, new string
		refused        bool
	}{
		"shallower":              {"        return a\n", "return a", "if b:\n    return a", true},
		"same depth":             {"    return a\n", "return a", "if b:\n    return a", true},
		"braces":                 {"\t\treturn a\n", "return a", "if b {\n\treturn a\n}", true},
		"after a blank line":     {"        return a\n", "return a", "if b:\n\n    return a", true},
		"body at the full depth": {"        return a\n", "return a", "if b:\n            return a", false},
		"no block":               {"        return a\n", "return a", "return b\n\n    def c(self):", false},
		"cases":                  {"\tx()\n", "x()", "switch a {\n\tcase 1:\n\t\tx()\n\t}", false},
		"list of a key":          {"    a: 1\n", "a: 1", "a:\n    - 1", false},
		"whole indentation":      {"    x:\n    y\n", "    x:", "    z:", false},
		"no indentation":         {"return a\n", "return a", "if b:\n    return a", false},
	} {
		got, _, err := applyOriginalOps(tc.file, editArgs{Edits: []editOp{{Old: tc.old, New: tc.new}}}, "a.py", "\n")
		if tc.refused {
			if err == nil || !strings.Contains(err.Error(), "leaves out its indentation") {
				t.Errorf("%s: got %q, err = %v", name, got, err)
			}
		} else if want := strings.Replace(tc.file, tc.old, tc.new, 1); err != nil || got != want {
			t.Errorf("%s: got %q, err = %v", name, got, err)
		}
	}
}
