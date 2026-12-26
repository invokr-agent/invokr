package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/invokr-agent/invokr/capability/memory"
	"github.com/invokr-agent/invokr/capability/skills"
	"github.com/invokr-agent/invokr/capability/syntax"
	"github.com/invokr-agent/invokr/clients"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/tools"
	"github.com/invokr-agent/invokr/tools/core"
	"go.uber.org/zap"
)

// fakeServer is a llama.cpp stand-in: it answers /props and hands every chat
// request to reply, which writes the stream with delta and finish.
type fakeServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []map[string]any
}

func newFakeServer(t *testing.T, props func(http.ResponseWriter), reply func(w http.ResponseWriter, r *http.Request, n int)) *fakeServer {
	t.Helper()
	s := &fakeServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/props":
			props(w)
		case "/v1/chat/completions":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			s.mu.Lock()
			s.requests = append(s.requests, body)
			n := len(s.requests)
			s.mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			reply(w, r, n)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *fakeServer) request(n int) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[n-1]
}

func (s *fakeServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func llamaProps(w http.ResponseWriter) {
	_, _ = w.Write([]byte(`{"build_info":"b1","default_generation_settings":{"n_ctx":128000},"chat_template_caps":{"supports_reasoning_effort":true}}`))
}

func delta(w http.ResponseWriter, body string) {
	_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":%s}]}\n\n", body)
	w.(http.Flusher).Flush()
}

func finish(w http.ResponseWriter, reason string) {
	_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", reason)
}

func newFakeServerSession(t *testing.T, server *fakeServer, bus events.Bus, agent config.AgentConfig, reasoningFormat ...string) *Session {
	t.Helper()
	provider := clients.NewClient(server.URL)
	provider.ReasoningFormat = clients.ReasoningKind(strings.Join(reasoningFormat, ""))
	app := config.AppConfig{
		Agent: agent, Provider: config.ProviderConfig{Model: "local-llama"},
		Memory: config.MemoryConfig{Dir: t.TempDir()}, Workspace: config.WorkspaceConfig{Root: t.TempDir()}, Toolbox: config.ToolboxConfig{Dir: t.TempDir()},
	}
	session, err := NewSession(SessionDeps{
		Logger: zap.NewNop(), Provider: provider, Events: bus, Memory: memory.NewNoopManager(),
		Skills: skills.NewManagerFromConfig(app, zap.NewNop()), Tools: tools.NewCaller(core.CallerDeps{App: app}, zap.NewNop()),
		Syntax: syntax.NewTaggedJSONSyntax(), BackgroundContext: context.Background(),
	}, app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	return session
}
