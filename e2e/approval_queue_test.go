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

// twoWebFetchStep returns a single assistant response that issues two web_fetch
// tool calls at once. web_fetch only reads, so the reply keeps its calls in
// parallel and both land in the batch approval queue concurrently; a call that
// may change something would be run in order and would ask one after the other.
func twoWebFetchStep(fixture *webFixture) providertest.CompletionStep {
	call := func(id, path string) providertest.CompletionToolCall {
		return providertest.CompletionToolCall{
			ID:   id,
			Type: "function",
			Function: providertest.CompletionToolFunction{
				Name:      "web_fetch",
				Arguments: map[string]any{"url": fixture.url(path)},
			},
		}
	}
	return providertest.CompletionStep{ToolCalls: []providertest.CompletionToolCall{
		call("q-one", "/page.html"),
		call("q-two", "/big.html"),
	}}
}

var queuePending = regexp.MustCompile(`APPROVAL\s+\d+ of 2|approval queue \(2 pending\)`)

// TestApprovalQueueApproveAll drives the TUI until two approvals are queued,
// presses A (yes to all), and confirms both calls ran and the turn completed.
func TestApprovalQueueApproveAll(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("BLOCKED: tmux not installed")
	}
	provider := providertest.NewScripted(t,
		twoWebFetchStep(newWebFixture(t)),
		providertest.ReplyStep("both approved and done"),
	)
	defer provider.Close()
	home := newHome(t, provider.URL())
	// web_fetch is an optional tool: Core makes it directly callable, and the
	// fixture server is loopback, which its SSRF guard would otherwise refuse.
	rewriteConfig(t, &home, func(app *config.AppConfig) {
		app.Tools.Core = []string{"web_fetch"}
		app.WebSearch.AllowPrivateHosts = true
	})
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
		twoWebFetchStep(newWebFixture(t)),
		providertest.ReplyStep("both denied and done"),
	)
	defer provider.Close()
	home := newHome(t, provider.URL())
	// web_fetch is an optional tool: Core makes it directly callable, and the
	// fixture server is loopback, which its SSRF guard would otherwise refuse.
	rewriteConfig(t, &home, func(app *config.AppConfig) {
		app.Tools.Core = []string{"web_fetch"}
		app.WebSearch.AllowPrivateHosts = true
	})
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
