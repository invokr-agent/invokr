package agent

import (
	"net/http"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"go.uber.org/zap"
)

func toolThenAnswer(w http.ResponseWriter, _ *http.Request, n int) {
	if n == 1 {
		delta(w, `{"tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"{\"path\":\"none\"}"}}]}`)
		finish(w, "tool_calls")
		return
	}
	delta(w, `{"content":"done"}`)
	finish(w, "stop")
}

// TestChosenLevelIsInEveryRequest: the first request waits for the probe that
// says how to send the level, and tool results do not cap a chosen level.
func TestChosenLevelIsInEveryRequest(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	slowProps := func(w http.ResponseWriter) {
		time.Sleep(200 * time.Millisecond)
		llamaProps(w)
	}
	server := newFakeServer(t, slowProps, toolThenAnswer)
	session := newFakeServerSession(t, server, events.NewOrderedDispatcher(zap.NewNop()), config.AgentConfig{NativeToolCalling: true, ReasoningEffort: "high"})
	if _, err := session.Send(t.Context(), "hi"); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 2; n++ {
		req := server.request(n)
		if req["reasoning_effort"] != "high" {
			t.Errorf("request %d: reasoning_effort = %v, want high", n, req["reasoning_effort"])
		}
		if budget, capped := req["reasoning_budget_tokens"]; capped {
			t.Errorf("request %d: thinking capped at %v", n, budget)
		}
	}
}

func TestLevelIsKeptPerModel(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	session := newFakeServerSession(t, newFakeServer(t, llamaProps, toolThenAnswer), events.NewOrderedDispatcher(zap.NewNop()), config.AgentConfig{ReasoningEffort: "low"})
	if err := session.SetReasoningEffort("high"); err != nil {
		t.Fatal(err)
	}
	session.SetModel("other")
	if got := session.ReasoningEffort().Level; got != "low" {
		t.Fatalf("other model = %q, want the configured low", got)
	}
	if err := session.SetReasoningEffort("default"); err != nil {
		t.Fatal(err)
	}
	if got := session.ReasoningEffort().Level; got != "" {
		t.Fatalf("default on other = %q, want none", got)
	}
	session.SetModel("local-llama")
	if got := session.ReasoningEffort().Level; got != "high" {
		t.Fatalf("back on the first model = %q, want high", got)
	}
}
