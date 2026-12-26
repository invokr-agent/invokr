package cmd

import (
	"io"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/config"
)

// A fresh setup has no router table: storing a hosted provider's key adds one,
// `config use` switches there and back, and each server keeps its own key.
func TestSetKeyThenUseProviderOnFreshSetup(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	t.Setenv("INVOKR_PROVIDER_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "openai-key")
	if err := config.SetSetupFields(config.DefaultConfigPath(), "http://mine/v1", "m", false); err != nil {
		t.Fatal(err)
	}
	invoke := func(stdin string, args ...string) {
		t.Helper()
		app, err := config.LoadDefaultFileWithProfile("")
		if err != nil {
			t.Fatal(err)
		}
		root, _ := NewRootCmd(app)
		root.SetIn(strings.NewReader(stdin))
		root.SetOut(io.Discard)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	check := func(active, model string) {
		t.Helper()
		app, err := config.LoadDefaultFileWithProfile("")
		if err != nil {
			t.Fatal(err)
		}
		r := app.Provider.Router
		if r.Active != active || r.Profiles[active].Model != model {
			t.Fatalf("active = %q with %+v, want %q with %q", r.Active, r.Profiles[active], active, model)
		}
		hosted, local := r.Providers["anthropic"], r.Providers["local"]
		if hosted.Type != "anthropic" || hosted.APIKey != "anthropic-key" || hosted.APIKeyEnv != "" {
			t.Fatalf("anthropic = %+v", hosted)
		}
		if local.BaseURL != "http://mine/v1" || local.APIKey != "" || local.APIKeyEnv != "" {
			t.Fatalf("local = %+v, want its address and no other provider's key", local)
		}
	}
	invoke("anthropic-key\n", "provider", "set-key", "anthropic")
	check("local", "m")
	invoke("", "config", "use", "anthropic")
	check("anthropic", defaultProviderModels["anthropic"])
	invoke("", "config", "use", "local")
	check("local", "m")
}

// Users see providers; the table behind them is named nowhere on the screen.
func TestScreenSaysProviderNotRouter(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	if err := config.SetSetupFields(config.DefaultConfigPath(), "http://mine/v1", "m", false); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		app, err := config.LoadDefaultFileWithProfile("")
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		root, _ := NewRootCmd(app)
		root.SetIn(strings.NewReader("key\n"))
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			out.WriteString(err.Error())
		}
		return strings.ReplaceAll(out.String(), "go-inference-router-provider", "")
	}
	for _, tc := range []struct{ args, want string }{
		{"config use nope", "no other provider"},
		{"provider set-key anthropic", "stored key"},
		{"config use nope", `no provider or profile "nope"`},
		{"config use anthropic", "now using provider anthropic"},
		{"config", "provider   anthropic"},
		{"config --help", "--profile"},
		{"provider set-key --help", "api_key_env"},
		{"provider install --help", "cache folder"},
	} {
		got := run(strings.Fields(tc.args)...)
		if !strings.Contains(got, tc.want) || strings.Contains(got, "router") {
			t.Errorf("%s: %s\nwant %q and no \"router\"", tc.args, got, tc.want)
		}
	}
	if _, err := config.LoadDefaultFileWithProfile("nope"); err == nil || strings.Contains(err.Error(), "router") {
		t.Errorf("--profile nope: %v", err)
	}
}
