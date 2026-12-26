package tools

import (
	"testing"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
)

func TestRetrievalIsRegisteredOnlyWhenNamed(t *testing.T) {
	for _, tc := range []struct {
		tools config.ToolsConfig
		want  bool
	}{
		{config.ToolsConfig{}, false},
		{config.ToolsConfig{Core: []string{"retrieval"}}, true},
		{config.ToolsConfig{Allowlist: []string{"shell", "retrieval"}}, true},
	} {
		c := NewCaller(core.CallerDeps{App: config.AppConfig{Tools: tc.tools, Memory: config.MemoryConfig{Dir: t.TempDir()}, Toolbox: config.ToolboxConfig{Dir: t.TempDir()}}})
		if c.HasNative("retrieval") != tc.want {
			t.Errorf("%+v: registered = %v", tc.tools, !tc.want)
		}
		c.Close()
	}
}
