package clients

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	inference "github.com/rivt-ai/go-inference-router"
)

func TestDescribeError(t *testing.T) {
	refused := &url.Error{Op: "Post", URL: "http://127.0.0.1:19201/v1/chat/completions",
		Err: errors.New("dial tcp 127.0.0.1:19201: connect: connection refused")}
	dropped := &url.Error{Op: "Post", URL: "http://127.0.0.1:19201/v1/chat/completions", Err: errors.New("unexpected EOF")}
	cases := []struct {
		name string
		err  error
		want string
		not  []string
	}{
		{"refused", &inference.Error{Kind: inference.KindTransport, Provider: "default", Err: refused},
			"Can't reach the model server at 127.0.0.1:19201", []string{"default:", "dial tcp"}},
		{"dropped", &inference.Error{Kind: inference.KindTransport, Provider: "default", Err: dropped},
			"Lost the connection to the model server mid-reply", nil},
		{"empty", fmt.Errorf("provider stream ended: %w", &inference.Error{Kind: inference.KindEmptyResponse, Status: 200}),
			"closed the reply without sending anything", []string{"empty_response"}},
		{"503", &inference.Error{Kind: inference.KindUnavailable, Status: 503, Message: "loading model"},
			"returned an error (HTTP 503): loading model.", []string{"unavailable"}},
		{"404", &inference.Error{Kind: inference.KindInvalidRequest, Status: 404, Message: "not found"},
			"Check provider.base_url (it usually ends in /v1)", nil},
		{"400", &inference.Error{Kind: inference.KindInvalidRequest, Status: 400, Message: "bad field"},
			"rejected the request (HTTP 400): bad field.", nil},
		{"auth", &inference.Error{Kind: inference.KindAuth, Status: 401}, "rejected the credentials (HTTP 401)", nil},
		{"full stop", &inference.Error{Kind: inference.KindRateLimit, Status: 429, Message: "invalid_request_error: Try again in 20s."},
			"requests (HTTP 429): Try again in 20s. Wait a moment", []string{"..", "invalid_request_error"}},
		{"403", &inference.Error{Kind: inference.KindAuth, Status: 403, Message: "no access"},
			"refused access (HTTP 403): no access. Check that the API key", []string{"rejected the credentials"}},
		{"html page", &inference.Error{Kind: inference.KindUnavailable, Status: 502, Message: "server_error: <html><body>Bad Gateway</body></html>"},
			"returned an error (HTTP 502). Try again", []string{"<"}},
		{"plain", errors.New("something else"), "something else", nil},
	}
	for _, c := range cases {
		got := DescribeError(c.err)
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want it to contain %q", c.name, got, c.want)
		}
		for _, bad := range c.not {
			if strings.Contains(got, bad) {
				t.Errorf("%s: got %q, must not contain %q", c.name, got, bad)
			}
		}
	}
	if DescribeError(nil) != "" {
		t.Error("nil error must describe as empty")
	}
}

// A server that wants a key gets none from OPENAI_API_KEY, so the error says why
// and which setting to use. It stays quiet when that is not the reason.
func TestDescribeErrorNamesTheUnusedOpenAIKey(t *testing.T) {
	status := http.StatusUnauthorized
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"message":"who are you"}}`))
	}))
	defer server.Close()
	table := func(p RouterProvider) *Client {
		return NewRouterClient(RouterSpec{Providers: map[string]RouterProvider{"p": p},
			Profiles: map[string]RouterProfile{"p": {Provider: "p", Model: "m"}}}, 0, 0)
	}
	for _, tc := range []struct {
		name, openaiKey, ownKey string
		status                  int
		client                  func() *Client
		hint                    bool
	}{
		{"401", "sk-o", "", 401, func() *Client { return NewClient(server.URL) }, true},
		{"403", "sk-o", "", 403, func() *Client { return NewClient(server.URL) }, true},
		{"500", "sk-o", "", 500, func() *Client { return NewClient(server.URL) }, false},
		{"no OPENAI_API_KEY", "", "", 401, func() *Client { return NewClient(server.URL) }, false},
		{"a key was sent", "sk-o", "", 401, func() *Client { return NewClientWithSettings(server.URL, "mine", 0, 0) }, false},
		{"own key is set", "sk-o", "mine", 401, func() *Client { return NewClient(server.URL) }, false},
		{"table entry", "sk-o", "", 401, func() *Client { return table(RouterProvider{Type: compatProviderType, BaseURL: server.URL}) }, true},
		{"table entry with a key", "sk-o", "", 401, func() *Client {
			return table(RouterProvider{Type: compatProviderType, BaseURL: server.URL, APIKey: "mine"})
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", tc.openaiKey)
			t.Setenv("INVOKR_PROVIDER_API_KEY", tc.ownKey)
			status = tc.status
			client := tc.client()
			defer func() { _ = client.Close() }()
			_, listErr := client.ListModels(context.Background())
			_, chatErr := client.Completion(context.Background(), inference.Request{Model: "m", Messages: []inference.Message{inference.UserMessage("hi")}})
			for call, err := range map[string]error{"list": listErr, "chat": chatErr} {
				got := DescribeError(err)
				if err == nil || strings.Contains(got, "sk-o") || !strings.Contains(got, fmt.Sprintf("HTTP %d", tc.status)) {
					t.Errorf("%s: %v described as %q", call, err, got)
				}
				for _, want := range []string{"OPENAI_API_KEY is only used for OpenAI's own address", "INVOKR_PROVIDER_API_KEY", "`invokr provider`"} {
					if (tc.hint || want == "`invokr provider`" && tc.status == 401) != strings.Contains(got, want) {
						t.Errorf("%s: %q in %q, want %v", call, want, got, tc.hint)
					}
				}
			}
		})
	}
}
