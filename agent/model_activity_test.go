package agent

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"go.uber.org/zap"
)

// TestThinkingAndToolCallsReportActivity: thinking arrives as it streams, and a
// tool call, which the router reports only when complete, still shows as data.
func TestThinkingAndToolCallsReportActivity(t *testing.T) {
	server := newFakeServer(t, llamaProps, func(w http.ResponseWriter, _ *http.Request, n int) {
		if n > 1 {
			delta(w, `{"content":"done"}`)
			finish(w, "stop")
			return
		}
		delta(w, `{"reasoning_content":"let me "}`)
		delta(w, `{"reasoning_content":"look"}`)
		time.Sleep(1100 * time.Millisecond) // activity is reported once a second
		delta(w, `{"tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"{\"path\":"}}]}`)
		delta(w, `{"tool_calls":[{"index":0,"function":{"arguments":"\"none\"}"}}]}`)
		finish(w, "tool_calls")
	})
	var thinking strings.Builder
	var log []string
	bus := events.NewOrderedDispatcher(zap.NewNop(), events.HandlerFunc(func(_ context.Context, ev events.Event) error {
		if ev.Type == events.EventModelActivity && server.count() == 1 {
			thinking.WriteString(ev.Delta.Text)
			log = append(log, ev.Delta.Text)
		}
		return nil
	}))
	session := newFakeServerSession(t, server, bus, config.AgentConfig{NativeToolCalling: true})
	if _, err := session.Send(t.Context(), "hi"); err != nil {
		t.Fatal(err)
	}
	if thinking.String() != "let me look" {
		t.Fatalf("thinking = %q", thinking.String())
	}
	if log[len(log)-1] != "" {
		t.Fatalf("activity = %q, want data reported after the thinking ended", log)
	}
}
