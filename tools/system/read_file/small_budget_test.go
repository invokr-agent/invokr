package read_file

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/constants"
)

// The result gate cuts what is over its limit, and with it the marker at the
// end, so the smallest limit config allows has to leave room for every marker.
func TestReadStaysUnderTheSmallestResultLimit(t *testing.T) {
	wsp, root := testPolicy(t, false)
	lines := strings.Repeat("some text\n", 3000)
	longName := strings.Repeat("'", 36) + ".txt" // four bytes each when quoted
	for name, body := range map[string]string{"a.txt": lines, "b.txt": lines, longName: strings.Repeat("\n", 99999) + strings.Repeat("a\xe9", 5_000_000) + "\nend\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for strategy, limit := range map[string]int{constants.ToolResultStrategyCap: 8 * constants.ToolResultMinTokens, constants.ToolResultStrategySpill: 4 * constants.ToolResultMinTokens} {
		room := resultBytes(config.AgentConfig{ToolResultMaxTokens: constants.ToolResultMinTokens, ToolResultStrategies: map[string]string{"read": strategy}})
		if room < 2*markerBytes {
			t.Errorf("%s: %d bytes leave less than %d for the marker", strategy, room, markerBytes)
		}
		for path, args := range map[string]readArgs{"a.txt": {}, longName: {Offset: 100000}} {
			got, err := runReadFile(t.Context(), path, args, wsp, room)
			if err != nil || len(got) > limit || !strings.Contains(got, "call again with") {
				t.Errorf("%s, %s: %d bytes of %d, %v", strategy, path, len(got), limit, err)
			}
		}
		if got := runReadFiles(t.Context(), []string{"a.txt", "b.txt"}, wsp, room); len(got) > limit {
			t.Errorf("%s, batch: %d bytes of %d", strategy, len(got), limit)
		}
	}
}

func TestCutLineSaysHowToGoOn(t *testing.T) {
	wsp, root := testPolicy(t, false)
	for name, line := range map[string]string{"it's a \"long\" line.txt": strings.Repeat("aé", 20000), "-latin1.txt": strings.Repeat("a\xe9b", 20000)} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("first\n"+line+"\nlast\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := runReadFile(t.Context(), name, readArgs{Offset: 2}, wsp, maxResultBytes)
		if err != nil {
			t.Fatal(err)
		}
		recipe := regexp.MustCompile(`to go on, in shell: (sed -n 2p -- .+ \| cut -b \d+-\d+)\]`).FindStringSubmatch(got)
		if recipe == nil {
			t.Fatalf("%s ends with %q", name, got[len(got)-300:])
		}
		cmd := exec.Command("sh", "-c", recipe[1])
		cmd.Dir = root // where the shell tool starts
		out, err := cmd.Output()
		shown, _, _ := strings.Cut(got, "\n")
		rest := strings.TrimSuffix(string(out), "\n")
		if next := len(strings.ReplaceAll(shown, "\uFFFD", "?")); err != nil || len(rest) < 9000 || !strings.HasPrefix(line[next:], rest) {
			t.Errorf("%s: %d bytes that do not continue the text, %v", name, len(rest), err)
		}
	}
}

func TestBatchMarkerIsValidJSON(t *testing.T) {
	wsp, root := testPolicy(t, false)
	name := "bell\a\x7f \"q\" é.txt"
	for _, file := range []string{name, "b.txt"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(strings.Repeat("some text\n", 3000)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := runReadFiles(t.Context(), []string{name, "b.txt"}, wsp, maxResultBytes)
	_, call, _ := strings.Cut(got, "call again with ")
	call, _, _ = strings.Cut(call, "]\n")
	var args readArgs
	if err := json.Unmarshal([]byte(call), &args); err != nil || len(args.Paths) != 1 || args.Paths[0] != name || args.Offset < 2 {
		t.Fatalf("%q: %v, %+v", call, err, args)
	}
}

func TestCutLineOfALongPathFitsTheSmallestLimit(t *testing.T) {
	wsp, root := testPolicy(t, false)
	path := filepath.Join(strings.Repeat("d", 200), strings.Repeat("e", 200), "x.txt")
	if err := errors.Join(os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o700), os.WriteFile(filepath.Join(root, path), []byte(strings.Repeat("a", 5000)+"\nend\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	got, err := runReadFile(t.Context(), path, readArgs{}, wsp, 992)
	if err != nil || len(got) > 992 || !strings.Contains(got, "sed -n 1p -- FILE |") {
		t.Fatalf("%d bytes, %v: %s", len(got), err, got)
	}
}
