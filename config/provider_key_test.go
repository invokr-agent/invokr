package config

import "testing"

// TestAPIKeyForAddress covers which credential a request to an address may carry.
// OPENAI_API_KEY is scoped to OpenAI's own host over https: a key exported for
// another program never rides to a configured server, and a look-alike host or
// plain http does not qualify.
func TestAPIKeyForAddress(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-from-openai")
	cases := []struct {
		address string
		want    string
	}{
		{"https://api.openai.com/v1", "sk-from-openai"},
		{"https://api.openai.com", "sk-from-openai"},
		{"https://eu.api.openai.com/v1", "sk-from-openai"},
		{"https://US.API.OpenAI.com/v1", "sk-from-openai"},
		{"http://api.openai.com/v1", ""},
		{"http://eu.api.openai.com/v1", ""},
		{"https://api.openai.com.evil.com/v1", ""},
		{"https://eu.api.openai.com.evil.com/v1", ""},
		{"https://evilapi.openai.com/v1", ""},
		{"https://eu.api.openai.com@evil.com/v1", ""},
		{"https://api.openai.com.example/v1", ""},
		{"https://api.openai.example.com/v1", ""},
		{"http://192.168.0.7:8080/v1", ""},
		{"https://litellm.invalid:8080/v1", ""},
	}
	for _, c := range cases {
		got := (ProviderConfig{BaseURL: c.address}).APIKeyFor(c.address)
		if got != c.want {
			t.Errorf("address %q: got %q, want %q", c.address, got, c.want)
		}
	}
	openAIFileKey := ProviderConfig{BaseURL: "https://api.openai.com/v1", APIKey: "from-file"}
	if got := openAIFileKey.APIKeyFor(openAIFileKey.BaseURL); got != "sk-from-openai" {
		t.Errorf("openai host with a file key: got %q, want sk-from-openai", got)
	}
}

// TestAPIKeyForAddressHonoursOwnKeys: INVOKR_PROVIDER_API_KEY names invokr's own
// server, so it outranks the OpenAI credential wherever that credential applies.
// The order is INVOKR_PROVIDER_API_KEY, then OPENAI_API_KEY (only on OpenAI's own
// host), then provider.api_key - so a key in the config file never outranks an
// OPENAI_API_KEY aimed at OpenAI's host.
func TestAPIKeyForAddressHonoursOwnKeys(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-from-openai")
	t.Setenv("INVOKR_PROVIDER_API_KEY", "mine")
	for _, address := range []string{"http://192.168.0.7:8080/v1", "https://api.openai.com/v1"} {
		if got := (ProviderConfig{BaseURL: address}).APIKeyFor(address); got != "mine" {
			t.Errorf("address %q: got %q, want mine", address, got)
		}
	}
	fileKey := ProviderConfig{BaseURL: "http://192.168.0.7:8080/v1", APIKey: "from-file"}
	if got := fileKey.APIKeyFor(fileKey.BaseURL); got != "mine" {
		t.Errorf("configured address with an invokr env key: got %q, want mine", got)
	}
}

// TestAPIKeyForAddressKeepsFileKey: a credential written into the config file goes
// to the configured address, with nothing in the environment to override it.
func TestAPIKeyForAddressKeepsFileKey(t *testing.T) {
	fileKey := ProviderConfig{BaseURL: "http://192.168.0.7:8080/v1", APIKey: "from-file"}
	if got := fileKey.APIKeyFor(fileKey.BaseURL); got != "from-file" {
		t.Errorf("got %q, want from-file", got)
	}
}
