package runtime

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/invokr-agent/invokr/config"
)

// oldSetupFile is the shape setup wrote before the address had one place: the
// router's copy is the one requests used.
const oldSetupFile = `{"provider":{"base_url":"OLD","model":"m","http_timeout":600000000000,"router":{"active":"local",
"providers":{"local":{"type":"openai-compatible","base_url":"OLD","options":{"metadata_path":"/props"}},"anthropic":{"type":"anthropic","api_key_env":"ANTHROPIC_API_KEY"}},
"profiles":{"local":{"provider":"local","model":"m"},"anthropic":{"provider":"anthropic","model":"claude"}}}},"future":{"keep":1}}`

// TestSavedServerAddressIsTheOneCalled: an old file still reaches its server,
// and an address saved over it is called from the next start on.
func TestSavedServerAddressIsTheOneCalled(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	var oldCalls, newCalls atomic.Int32
	serve := func(calls *atomic.Int32) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	oldURL, newURL := serve(&oldCalls), serve(&newCalls)
	path := config.DefaultConfigPath()
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(oldSetupFile, "OLD", oldURL)), 0o600); err != nil {
		t.Fatal(err)
	}
	start := func(want string) {
		t.Helper()
		app, err := config.LoadDefaultFileWithProfile("")
		if err != nil {
			t.Fatal(err)
		}
		if app.Provider.BaseURL != want {
			t.Fatalf("shown address = %q, want %q", app.Provider.BaseURL, want)
		}
		app.Workspace.Root = t.TempDir()
		rt, err := Bootstrap(app, Options{})
		if err != nil {
			t.Fatal(err)
		}
		_ = rt.Cleanup()
	}
	start(oldURL)
	if oldCalls.Load() == 0 {
		t.Fatal("the old file no longer reaches its server")
	}
	if err := config.SetSetupFields(path, newURL, "m", false); err != nil {
		t.Fatal(err)
	}
	oldCalls.Store(0)
	start(newURL)
	if newCalls.Load() == 0 || oldCalls.Load() != 0 {
		t.Fatalf("calls after saving: new %d, old %d", newCalls.Load(), oldCalls.Load())
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), oldURL) || strings.Count(string(data), newURL) != 1 || !strings.Contains(string(data), `"keep": 1`) {
		t.Fatalf("the address is not in one place, or other keys are lost:\n%s", data)
	}
}

// A server the user runs never sees the key another program left in the
// environment, but does see the one set for invokr.
func TestCustomServerGetsNoOpenAIKey(t *testing.T) {
	var auth atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv("OPENAI_API_KEY", "openai-key")
	for invokrKey, want := range map[string]string{"": "", "mine": "Bearer mine"} {
		t.Setenv("INVOKR_HOME", t.TempDir())
		t.Setenv("INVOKR_PROVIDER_API_KEY", invokrKey)
		if err := config.SetSetupFields(config.DefaultConfigPath(), server.URL, "m", false); err != nil {
			t.Fatal(err)
		}
		app, err := config.LoadDefaultFileWithProfile("")
		if err != nil {
			t.Fatal(err)
		}
		app.Workspace.Root = t.TempDir()
		rt, err := Bootstrap(app, Options{})
		if err != nil {
			t.Fatal(err)
		}
		_ = rt.Cleanup()
		if got := auth.Load(); got != want {
			t.Fatalf("Authorization = %q, want %q", got, want)
		}
	}
}
