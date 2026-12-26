package runtime

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/tools"
	"github.com/invokr-agent/invokr/tools/core"
)

// Each way to lose an extension reaches the user, with its reason.
func TestSkippedExtensionsAreReported(t *testing.T) {
	t.Setenv("INVOKR_TOOLBOX_ALLOW_UNSANDBOXED", "1")
	dir := t.TempDir()
	write := func(path, text string) {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("toolbox/broken/manifest.json", "{")
	write("agents/helper.md", "---\nname: helper\ndescription: helps\ntools: [shell, no_such_tool, mcp_later_x]\n---\nHelp.\n")
	write("bad-agents/bad.md", "---\nname: [\n---\n")

	var mu sync.Mutex
	var shown []string
	skips := &events.Skips{}
	skips.Attach(func(text string) {
		mu.Lock()
		defer mu.Unlock()
		shown = append(shown, text)
	})
	app := config.AppConfig{
		Memory:  config.MemoryConfig{Dir: filepath.Join(dir, "memory")},
		Toolbox: config.ToolboxConfig{Dir: filepath.Join(dir, "toolbox")},
		MCP: config.MCPConfig{Servers: map[string]config.MCPServerConfig{
			"gone": {Command: filepath.Join(dir, "no-such-server"), Enabled: true},
		}},
	}
	caller := tools.NewCaller(core.CallerDeps{App: app, Skips: skips})
	t.Cleanup(caller.Close)
	logUnknownAgentTools(zap.NewNop(), loadAgentRegistry(filepath.Join(dir, "agents"), zap.NewNop(), skips), caller, skips)
	loadAgentRegistry(filepath.Join(dir, "bad-agents"), zap.NewNop(), skips)

	for _, want := range []string{`toolbox tool "broken": `, `agent "helper": it names the unknown tool "no_such_tool"`, "all custom agents: ", `MCP server "gone": `} {
		found := false
		for deadline := time.Now().Add(5 * time.Second); !found && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			found = slices.ContainsFunc(shown, func(text string) bool { return strings.HasPrefix(text, "skipped "+want) })
			mu.Unlock()
		}
		if !found {
			t.Errorf("no report %q", want)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(shown) != 4 {
		t.Errorf("shown = %q", shown)
	}
}
