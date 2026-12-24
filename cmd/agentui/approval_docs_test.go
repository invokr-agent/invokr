package agentui

import (
	"os"
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
)

// A wrong key in the docs gives a standing permission by accident, so the docs
// have to spell the approval keys exactly as the key map binds them.
func TestDocsNameTheApprovalKeys(t *testing.T) {
	keys := defaultKeyMap(false)
	var parts []string
	for _, b := range []key.Binding{keys.ApproveItem, keys.AlwaysAllow, keys.DenyItem, keys.ExpandItem, keys.ApproveAll, keys.DenyAll} {
		parts = append(parts, "`"+strings.Join(b.Keys(), "`/`")+"` "+b.Help().Desc)
	}
	want := strings.Join(parts, ", ")
	for _, doc := range []string{"reference.md", "onboarding/07-approvals.md", "onboarding/09-tui.md"} {
		text, err := os.ReadFile("../../docs/" + doc)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), want) {
			t.Errorf("docs/%s does not name the approval keys as bound: %s", doc, want)
		}
	}
}
