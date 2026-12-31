package clients

import "testing"

func TestLocalProvider(t *testing.T) {
	for base, want := range map[string]bool{
		"http://localhost:8080/v1":         true,
		"http://127.0.0.1:8080":            true,
		"http://[::1]:8080":                true,
		"http://192.168.1.20:8080":         true,
		"http://0.0.0.0:8080":              true,
		"http://[::]:8080":                 true,
		"http://host.docker.internal:8080": true,
		"http://gpu.local:8080":            true,
		"https://openrouter.ai/api/v1":     false,
		"https://8.8.8.8/v1":               false,
		"":                                 false,
	} {
		if got := (&Client{BaseURL: base}).Local(); got != want {
			t.Errorf("Local(%q) = %v, want %v", base, got, want)
		}
	}
	routed := &Client{BaseURL: "http://localhost:8080", Router: RouterSpec{
		Active:    "hosted",
		Providers: map[string]RouterProvider{"a": {Type: "anthropic"}},
		Profiles:  map[string]RouterProfile{"hosted": {Provider: "a"}},
	}}
	if routed.Local() {
		t.Error("a hosted router profile is not local, whatever base_url says")
	}
}
