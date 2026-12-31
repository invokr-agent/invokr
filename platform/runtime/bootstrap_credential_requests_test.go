package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/invokr-agent/invokr/clients"
	"github.com/invokr-agent/invokr/config"
	inference "github.com/rivt-ai/go-inference-router"
	"go.uber.org/zap"
)

// asksLog records the Authorization header of every request, keyed by path.
type asksLog struct {
	lock sync.Mutex
	saw  map[string][]string
}

func (l *asksLog) record(path, auth string) {
	l.lock.Lock()
	defer l.lock.Unlock()
	if l.saw == nil {
		l.saw = map[string][]string{}
	}
	l.saw[path] = append(l.saw[path], auth)
}

func (l *asksLog) auths(path string) []string {
	l.lock.Lock()
	defer l.lock.Unlock()
	found, ok := l.saw[path]
	if !ok {
		return []string{}
	}
	return found
}

// asksServer answers a chat completion, llama.cpp's /props and GET /v1/models.
func asksServer(l *asksLog) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.record(r.URL.Path, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"build_info":"b1","max_model_len":4096,"data":[{"id":"served"}],` +
			`"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
}

// asksPaths lists the endpoints a session touches on its provider: the chat call
// plus the /props and /v1/models probes.
func asksPaths() []string { return []string{"/v1/chat/completions", "/props", "/v1/models"} }

// askSession asks a running provider the three questions a session asks it.
func askSession(t *testing.T, provider *clients.Client, model string) {
	if _, err := provider.ListModels(context.Background()); err != nil {
		t.Fatalf("model list: %v", err)
	}
	if _, err := provider.Metadata(context.Background(), model); err != nil {
		t.Fatalf("metadata probe: %v", err)
	}
	if _, err := provider.CompletionOnce(context.Background(), inference.Request{
		Model: model, Messages: []inference.Message{inference.UserMessage("hi")},
	}); err != nil {
		t.Fatalf("chat: %v", err)
	}
}

// TestCredentialReachesEveryAsk: with a table entry active, the credential that
// entry carries - the main key it was handed, nothing for an entry naming another
// address, its own api_key or api_key_env otherwise - rides on the chat request and
// on the /props and /v1/models probes, which talk to the provider without going
// through the router's own secret lookup.
func TestCredentialReachesEveryAsk(t *testing.T) {
	t.Setenv("INVOKR_PROVIDER_API_KEY", "main-key")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("INVOKR_TEST_ENTRY_SECRET", "entry-secret")
	for _, tc := range []struct {
		name      string
		entryKey  string
		entryEnv  string // api_key_env instead of an inline key
		elsewhere bool   // the entry names its own address, not the main one
		want      string
	}{
		{"entry repeats the main address", "", "", false, "Bearer main-key"},
		{"entry names its own address", "", "", true, ""},
		{"entry carries its own key", "entry-key", "", true, "Bearer entry-key"},
		{"entry names its own variable", "", "INVOKR_TEST_ENTRY_SECRET", false, "Bearer entry-secret"},
	} {
		var log asksLog
		server := asksServer(&log)
		defer server.Close()
		main := server.URL + "/v1"
		if tc.elsewhere {
			main = "http://127.0.0.1:1/v1"
		}
		app := config.AppConfig{Provider: config.ProviderConfig{BaseURL: main, Model: "served", Router: config.RouterConfig{
			Active: "local",
			Providers: map[string]config.RouterProviderConfig{"local": {
				Type: "openai-compatible", BaseURL: server.URL + "/v1", APIKey: tc.entryKey, APIKeyEnv: tc.entryEnv,
			}},
			Profiles: map[string]config.RouterProfileConfig{"local": {Provider: "local", Model: "served"}},
		}}}
		provider, _ := newProvider(app, Options{}, zap.NewNop())
		defer func() { _ = provider.Close() }()
		askSession(t, provider, "served")
		for _, path := range asksPaths() {
			got := log.auths(path)
			if len(got) == 0 {
				t.Errorf("%s: %s never reached the server", tc.name, path)
				continue
			}
			for _, header := range got {
				if header != tc.want {
					t.Errorf("%s: %s carried %q, want %q", tc.name, path, header, tc.want)
				}
			}
		}
	}
}

// TestFileKeyReachesEveryAskWithoutATable: with no router table configured, the
// single-provider path's provider.api_key is the credential for the configured
// address, so it rides on the chat request and on both probes exactly as a table
// entry's key does.
func TestFileKeyReachesEveryAskWithoutATable(t *testing.T) {
	t.Setenv("INVOKR_PROVIDER_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	var log asksLog
	server := asksServer(&log)
	defer server.Close()
	app := config.AppConfig{Provider: config.ProviderConfig{
		BaseURL: server.URL + "/v1", Model: "served", APIKey: "file-key",
	}}

	provider, _ := newProvider(app, Options{}, zap.NewNop())
	defer func() { _ = provider.Close() }()
	askSession(t, provider, "served")
	for _, path := range asksPaths() {
		got := log.auths(path)
		if len(got) == 0 {
			t.Errorf("%s never reached the server", path)
			continue
		}
		for _, header := range got {
			if header != "Bearer file-key" {
				t.Errorf("%s carried %q, want %q", path, header, "Bearer file-key")
			}
		}
	}
}
