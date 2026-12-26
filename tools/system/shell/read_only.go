package shell

import (
	"encoding/json"

	"github.com/invokr-agent/invokr/tools/core"
	"github.com/invokr-agent/invokr/tools/system/workspace"
)

// ReadOnlyCall reports whether a shell call's line classifies as read-only. It
// only orders the calls of one reply; the approval path classifies the line
// again with the session's own policy.
func ReadOnlyCall(arguments json.RawMessage) bool {
	var args shellArgs
	if json.Unmarshal(arguments, &args) != nil || args.Background {
		return false
	}
	pol, err := classifyLine(commandLine(args), core.StringSet(ClassifiedCommands()), nil, workspace.Policy{}, "", true)
	return err == nil && pol.tier == shellTierReadonly
}
