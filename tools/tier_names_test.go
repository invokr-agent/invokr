package tools

import (
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/tools/core"
)

// Every tier a built-in tool names must stay usable with --allow.
func TestBuiltInTiersAreKnownPermissions(t *testing.T) {
	c := NewCaller(core.CallerDeps{App: config.AppConfig{Memory: config.MemoryConfig{Dir: t.TempDir()}, Toolbox: config.ToolboxConfig{Dir: t.TempDir()}}})
	defer c.Close()
	for _, spec := range c.Specs() {
		if err := approval.CheckTiers(spec.Metadata.Policy.Tiers, nil); err != nil {
			t.Errorf("%s: %v", spec.Name, err)
		}
	}
}
