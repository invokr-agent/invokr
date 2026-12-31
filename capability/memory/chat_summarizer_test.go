package memory

import (
	"context"
	"testing"

	"github.com/invokr-agent/invokr/clients"
)

type titleProvider struct {
	local bool
	calls int
}

func (p *titleProvider) Local() bool { return p.local }
func (p *titleProvider) Summarize(context.Context, clients.SummaryInput) (string, error) {
	p.calls++
	return "Generated title", nil
}

// A title request would evict the conversation from a local server's prompt cache.
func TestTitleAsksOnlyRemoteProviders(t *testing.T) {
	lines := []string{"user: fix the build\nlog follows", "assistant: done"}
	for _, tc := range []struct {
		local bool
		title string
		calls int
	}{{true, "fix the build", 0}, {false, "Generated title", 1}} {
		provider := &titleProvider{local: tc.local}
		title, err := chatSummarizer{client: provider}.Title(context.Background(), lines)
		if err != nil || title != tc.title || provider.calls != tc.calls {
			t.Errorf("local=%v: title %q, %d calls, err %v; want %q, %d calls", tc.local, title, provider.calls, err, tc.title, tc.calls)
		}
	}
}
