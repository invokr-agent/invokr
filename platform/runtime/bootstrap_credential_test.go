package runtime

import (
	"testing"

	"github.com/invokr-agent/invokr/clients"
	"github.com/invokr-agent/invokr/config"
	"go.uber.org/zap"
)

// TestNewProviderOmitsForeignEnvKey: a server that is not OpenAI gets no credential
// from OPENAI_API_KEY, so the chat request carries no Authorization header.
func TestNewProviderOmitsForeignEnvKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-from-openai")
	app := config.AppConfig{Provider: config.ProviderConfig{BaseURL: "http://127.0.0.1:1/v1", Model: "served"}}

	provider, _ := newProvider(app, Options{}, zap.NewNop())
	if provider.APIKey != "" {
		t.Fatalf("OPENAI_API_KEY reached a non-OpenAI server as %q", provider.APIKey)
	}
}

// TestApplyMainCredentialPerEntry: each entry is made the active one in turn, so
// every rule about which entry may receive the credential resolved for the main
// address is checked rather than only the one the active profile happens to pick.
func TestApplyMainCredentialPerEntry(t *testing.T) {
	t.Setenv("INVOKR_PROVIDER_API_KEY", "mine")
	t.Setenv("OPENAI_API_KEY", "")
	const main = "http://127.0.0.1:1/v1"
	for _, tc := range []struct {
		name  string
		entry clients.RouterProvider
		want  string
	}{
		{"repeats the main address", clients.RouterProvider{Type: "openai-compatible", BaseURL: main}, "mine"},
		{"names another address", clients.RouterProvider{Type: "openai-compatible", BaseURL: "http://10.0.0.9:8080/v1"}, ""},
		{"names no address", clients.RouterProvider{Type: "openai-compatible"}, ""},
		{"is a provider process on it", clients.RouterProvider{Type: "anthropic", BaseURL: main}, ""},
		{"carries its own key", clients.RouterProvider{Type: "openai-compatible", BaseURL: main, APIKey: "own"}, "own"},
		{"names its own variable", clients.RouterProvider{Type: "openai-compatible", BaseURL: main, APIKeyEnv: "OPENAI_API_KEY"}, ""},
	} {
		spec := clients.RouterSpec{
			Active:    "local",
			Providers: map[string]clients.RouterProvider{"local": tc.entry},
			Profiles:  map[string]clients.RouterProfile{"local": {Provider: "local", Model: "served"}},
		}

		applyMainCredential(&spec, config.ProviderConfig{BaseURL: main})
		if got := spec.Providers["local"].APIKey; got != tc.want {
			t.Errorf("%s: entry carries %q, want %q", tc.name, got, tc.want)
		}
	}
}
