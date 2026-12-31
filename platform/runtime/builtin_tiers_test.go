package runtime

import (
	"testing"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/tools"
	"github.com/invokr-agent/invokr/tools/core"
	"go.uber.org/zap"
)

// Every tier a built-in tool declares must be a word --allow accepts, even
// when the tool that declares it is switched off now.
func TestBuiltInToolTiersAcceptedByAllow(t *testing.T) {
	caller := tools.NewCaller(core.CallerDeps{
		App:        config.AppConfig{},
		Dispatcher: events.NewOrderedDispatcher(nil),
		Approver:   approval.NewBroker(),
	}, zap.NewNop())
	defer caller.Close()
	for _, spec := range caller.Specs() {
		if err := approval.ValidateTierNames(spec.Metadata.Policy.Tiers, nil); err != nil {
			t.Errorf("%s declares an unaccepted tier: %v", spec.Name, err)
		}
	}
}
