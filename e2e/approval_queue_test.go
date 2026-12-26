//go:build e2e

package e2e

import (
	"os/exec"
	"regexp"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/support/testutil/providertest"
)

// twoFetchStep returns a single assistant response that issues two fetches at
// once. Each needs an approval and neither writes, so both land in the batch
// approval queue concurrently; calls that write run, and ask, one by one.
func twoFetchStep() providertest.CompletionStep {
	call := func(id, host string) providertest.CompletionToolCall {
		return providertest.CompletionToolCall{
			ID:   id,
			Type: "function",
			Function: providertest.CompletionToolFunction{
				Name:      "web_fetch",
				Arguments: map[string]any{"url": "http://" + host + ".invalid/"},
			},
		}
	}
	return providertest.CompletionStep{ToolCalls: []providertest.CompletionToolCall{
		call("q-one", "queue-one"),
		call("q-two", "queue-two"),
	}}
}

var queuePending = regexp.MustCompile(`APPROVAL\s+\d+ of 2|approval queue \(2 pending\)`)

// TestApprovalQueueApproveAll drives the TUI until two approvals are queued,
// presses A (yes to all), and confirms the turn completed.
func TestApprovalQueueApproveAll(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("BLOCKED: tmux not installed")
	}
	provider := providertest.NewScripted(t,
		twoFetchStep(),
		providertest.ReplyStep("both approved and done"),
	)
	defer provider.Close()
	home := newHome(t, provider.URL())
	rewriteConfig(t, &home, func(app *config.AppConfig) { app.Tools.Core = []string{"web_fetch"} })
	s := newTUITmux(t, home, provider.URL())

	s.waitFor(regexp.MustCompile(`agent started`), 10*time.Second)
	s.submit("fetch two pages")
	s.waitFor(queuePending, 5*time.Second)

	s.decide("Y") // yes to all
	s.waitFor(regexp.MustCompile(`both approved and done`), 5*time.Second)

	s.quit(5 * time.Second)
	provider.AssertClean(t)
	provider.AssertExhausted(t)
}

// TestApprovalQueueDenyAll drives the TUI to the same two-pending state, presses
// N (no to all), and confirms both are denied and the turn still completes.
func TestApprovalQueueDenyAll(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("BLOCKED: tmux not installed")
	}
	provider := providertest.NewScripted(t,
		twoFetchStep(),
		providertest.ReplyStep("both denied and done"),
	)
	defer provider.Close()
	home := newHome(t, provider.URL())
	rewriteConfig(t, &home, func(app *config.AppConfig) { app.Tools.Core = []string{"web_fetch"} })
	s := newTUITmux(t, home, provider.URL())

	s.waitFor(regexp.MustCompile(`agent started`), 10*time.Second)
	s.submit("fetch two pages")
	s.waitFor(queuePending, 5*time.Second)

	s.decide("N") // no to all
	s.waitFor(regexp.MustCompile(`denied all 2 pending requests`), 5*time.Second)
	s.waitFor(regexp.MustCompile(`both denied and done`), 5*time.Second)

	s.quit(5 * time.Second)
	provider.AssertClean(t)
	provider.AssertExhausted(t)
}
