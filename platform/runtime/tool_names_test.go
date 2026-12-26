package runtime

import (
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
)

func TestToolsFlagRefusesAnUnknownName(t *testing.T) {
	for _, tc := range []struct {
		names []string
		flag  bool
		want  string
	}{
		{[]string{"shell", "raed"}, true, `no tool "raed"`},
		{[]string{"shell", "read", "mcp_my_docs_search"}, true, ""},
		{[]string{"minimal"}, true, ""},
		{[]string{"mcp_other_search"}, true, `no tool "mcp_other_search"`},
		{[]string{"raed"}, false, ""}, // from the config: may name tools of another machine
	} {
		app := config.AppConfig{
			Provider: config.ProviderConfig{BaseURL: "http://127.0.0.1:1", Model: "m"},
			Memory:   config.MemoryConfig{Dir: t.TempDir()}, Toolbox: config.ToolboxConfig{Dir: t.TempDir()},
			Tools: config.ToolsConfig{Allowlist: tc.names},
			MCP:   config.MCPConfig{Servers: map[string]config.MCPServerConfig{"my-docs": {Enabled: true, Command: "/nonexistent"}}},
		}
		rt, err := Bootstrap(app, Options{ToolsFlagSet: tc.flag, ModelFlagSet: true})
		if err == nil {
			_ = rt.Cleanup()
		}
		if (err != nil) != (tc.want != "") || err != nil && (!strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "file_search")) {
			t.Errorf("%v (flag %v): err = %v, want %q", tc.names, tc.flag, err, tc.want)
		}
	}
}
