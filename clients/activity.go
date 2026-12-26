package clients

import (
	"bytes"
	"io"
	"net/http"
	"time"
)

// activityKey holds the func() a request's context wants called while its
// response body delivers data.
type activityKey struct{}

// The router reports a tool call only once it is complete, so the bytes are the
// one sign that a long one is still arriving.
type activityTransport struct{ base http.RoundTripper }

func withActivity(client *http.Client) *http.Client {
	out := *client
	if out.Transport == nil {
		out.Transport = http.DefaultTransport
	}
	out.Transport = activityTransport{out.Transport}
	return &out
}

func (t activityTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if notify, ok := req.Context().Value(activityKey{}).(func()); ok && err == nil {
		resp.Body = &activityBody{ReadCloser: resp.Body, notify: notify}
	}
	return resp, err
}

type activityBody struct {
	io.ReadCloser
	notify func()
	last   time.Time
}

func (b *activityBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	// A keep-alive comment is not output, so only data lines count.
	if time.Since(b.last) >= time.Second && bytes.Contains(p[:n], []byte("data:")) {
		b.last = time.Now()
		b.notify()
	}
	return n, err
}
