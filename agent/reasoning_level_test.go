package agent

import (
	"fmt"
	"net/http"
	"sync/atomic"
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

// The first request waits for the server check, also with no level chosen and
// also when the first answer to the check is "still loading".
func TestFirstRequestWaitsForTheServerCheck(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	for _, level := range []string{"", "high"} {
		var checks atomic.Int32
		loading := func(w http.ResponseWriter) {
			time.Sleep(100 * time.Millisecond)
			if checks.Add(1) < 3 {
				http.Error(w, "loading model", http.StatusServiceUnavailable)
				return
			}
			llamaProps(w)
		}
		var known atomic.Bool
		server := newFakeServer(t, loading, func(w http.ResponseWriter, r *http.Request, n int) {
			known.Store(checks.Load() >= 3)
			delta(w, `{"content":"done"}`)
			finish(w, "stop")
		})
		session := newFakeServerSession(t, server, events.NewOrderedDispatcher(zap.NewNop()), config.AgentConfig{ReasoningEffort: level})
		if _, err := session.Send(t.Context(), "hi"); err != nil {
			t.Fatal(err)
		}
		if !known.Load() {
			t.Errorf("level %q: the first request went out before the server check", level)
		}
		if got := server.request(1)["reasoning_effort"]; level != "" && got != level {
			t.Errorf("first request: reasoning_effort = %v, want %s", got, level)
		}
	}
}

// An unrecognised server gets the level in the field provider.reasoning_format
// names, and none without it.
func TestUnknownServerGetsTheLevelInTheConfiguredField(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	for _, tc := range []struct{ format, level, field, want string }{
		{"reasoning_effort", "low", "reasoning_effort", "low"},
		{"reasoning", "low", "reasoning", "map[effort:low]"},
		{"enable_thinking", "none", "chat_template_kwargs", "map[enable_thinking:false]"},
		{"enable_thinking", "high", "chat_template_kwargs", "map[enable_thinking:true]"},
		{"", "low", "reasoning_effort", "<nil>"},
	} {
		noProps := func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }
		server := newFakeServer(t, noProps, func(w http.ResponseWriter, r *http.Request, n int) {
			delta(w, `{"content":"done"}`)
			finish(w, "stop")
		})
		session := newFakeServerSession(t, server, events.NewOrderedDispatcher(zap.NewNop()), config.AgentConfig{ReasoningEffort: tc.level}, tc.format)
		if _, err := session.Send(t.Context(), "hi"); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(server.request(1)[tc.field]); got != tc.want {
			t.Errorf("%q %s: %s = %s, want %s", tc.format, tc.level, tc.field, got, tc.want)
		}
		if got := session.ReasoningEffort().Supported; got != (tc.format != "") {
			t.Errorf("%q: supported = %v", tc.format, got)
		}
	}
}
