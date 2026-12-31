package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools"
	"github.com/invokr-agent/invokr/tools/core"

	"go.uber.org/zap"
)

// gatedRead runs one read call the way a session does: the registered tool,
// then the result gate, both from the same settings.
func gatedRead(t *testing.T, root string, settings config.AgentConfig, args map[string]any) string {
	t.Helper()
	t.Setenv("INVOKR_HOME", t.TempDir())
	app := config.AppConfig{Workspace: config.WorkspaceConfig{Root: root}, Agent: settings}.WithDefaults()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tools.NewCaller(core.CallerDeps{App: app}, zap.NewNop()).HandleCall(context.Background(), &core.ToolCall{Name: "read", Arguments: raw})
	if err != nil {
		t.Fatal(err)
	}
	got, ref := newResultGate(app.Agent, "read-gate", zap.NewNop()).cap("read", raw, out)
	if got != out || ref != "" || len(got) > 32_000 {
		t.Fatalf("the gate changed a read result: %d -> %d bytes, spill %q", len(out), len(got), ref)
	}
	return got
}

func numberedLines(t *testing.T, root, name string, lines, width int) string {
	t.Helper()
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, "%s %0*d\n", name, width-len(name)-2, i)
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

var continueMarker = regexp.MustCompile(`\[read: lines (\d+)-(\d+) of (\d+) \(truncated\); call again with (\{.*\})\]$`)

// readToTheEnd follows the markers from result on and returns the text they lead to.
func readToTheEnd(t *testing.T, root string, settings config.AgentConfig, name, result string) string {
	t.Helper()
	var text strings.Builder
	for range 1000 {
		found := continueMarker.FindStringSubmatchIndex(result)
		if found == nil {
			return text.String() + result
		}
		text.WriteString(result[:found[0]])
		next := map[string]any{}
		if err := json.Unmarshal([]byte(result[found[8]:found[9]]), &next); err != nil {
			t.Fatal(err)
		}
		if next["paths"] == nil {
			next["paths"] = []string{name}
		}
		result = gatedRead(t, root, settings, next)
	}
	t.Fatal("the markers never reach the end of the file")
	return ""
}

func TestReadPagesSurviveTheGate(t *testing.T) {
	root := t.TempDir()
	want := numberedLines(t, root, "long.txt", 1000, 40)
	for name, settings := range map[string]config.AgentConfig{
		"default":        {},
		"small budget":   {ToolResultMaxTokens: 1000},
		"tiny budget":    {ToolResultMaxTokens: 100},
		"large budget":   {ToolResultMaxTokens: 9000},
		"read may spill": {ToolResultMaxTokens: 1000, ToolResultStrategies: map[string]string{"read": "spill"}},
	} {
		first := gatedRead(t, root, settings, map[string]any{"paths": []string{"long.txt"}})
		if !continueMarker.MatchString(first) {
			t.Fatalf("%s: no place to continue: %q", name, first[max(0, len(first)-120):])
		}
		if got := readToTheEnd(t, root, settings, "long.txt", first); got != want {
			t.Fatalf("%s: paging gave %d bytes, the file has %d", name, len(got), len(want))
		}
	}
}

func TestReadBatchKeepsEveryFile(t *testing.T) {
	root := t.TempDir()
	medium := numberedLines(t, root, "medium.txt", 350, 40)
	small := numberedLines(t, root, "small.txt", 5, 40)
	if got := gatedRead(t, root, config.AgentConfig{}, map[string]any{"paths": []string{"medium.txt", "small.txt"}}); got != "=== medium.txt ===\n"+medium+"=== small.txt ===\n"+small {
		t.Fatalf("a 14 KB file and a small one do not both arrive: %d bytes", len(got))
	}

	big := numberedLines(t, root, "big.txt", 3000, 40)
	for _, settings := range []config.AgentConfig{{}, {ToolResultMaxTokens: 3000}} {
		got := gatedRead(t, root, settings, map[string]any{"paths": []string{"big.txt", "medium.txt", "missing.txt", "small.txt"}})
		_, rest, _ := strings.Cut(got, "=== big.txt ===\n")
		section, rest, _ := strings.Cut(rest, "\n=== medium.txt ===\n")
		if !strings.HasPrefix(rest, medium+"=== missing.txt ===\nerror: ") || !strings.HasSuffix(rest, "=== small.txt ===\n"+small) {
			t.Fatalf("the big file pushed out another one, or the order changed: %.300q", rest)
		}
		if all := readToTheEnd(t, root, settings, "big.txt", section); all != big {
			t.Fatalf("the cut file does not continue where it stops: %d of %d bytes", len(all), len(big))
		}
	}
}
