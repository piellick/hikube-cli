package client

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type recorder struct {
	sleeps []time.Duration
}

func (r *recorder) sleep(_ context.Context, d time.Duration) error {
	r.sleeps = append(r.sleeps, d)
	return nil
}

func newClient(t *testing.T, handler http.HandlerFunc) (*Client, *recorder) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	rec := &recorder{}
	return &Client{
		Endpoint:    srv.URL,
		APIKey:      "sk_hk_keyid_secret",
		UserAgent:   "hikube-cli/test",
		MaxAttempts: 3,
		Sleep:       rec.sleep,
		Jitter:      func() float64 { return 0.5 },
	}, rec
}

func TestDoSendsTheRequest(t *testing.T) {
	var got *http.Request
	var body string
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		data, _ := io.ReadAll(r.Body)
		body = string(data)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	resp, err := c.Do(context.Background(), &Request{
		Operation: "CreateThing", Method: http.MethodPost, Path: "/svc/v1/things",
		Query: url.Values{"a": {"1"}, "b": {"x y"}}, Body: []byte(`{"name":"n"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.Body) != `{"ok":true}` || resp.StatusCode != http.StatusOK {
		t.Errorf("response = %d %s", resp.StatusCode, resp.Body)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/svc/v1/things" || got.URL.RawQuery != "a=1&b=x+y" {
		t.Errorf("request = %s %s?%s", got.Method, got.URL.Path, got.URL.RawQuery)
	}
	for header, want := range map[string]string{
		APIKeyHeader: "sk_hk_keyid_secret", "User-Agent": "hikube-cli/test",
		"Content-Type": "application/json", "Accept": "application/json",
	} {
		if got.Header.Get(header) != want {
			t.Errorf("%s = %q, want %q", header, got.Header.Get(header), want)
		}
	}
	if body != `{"name":"n"}` {
		t.Errorf("body = %q", body)
	}
}

func TestAPIErrorDecoding(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			w.Header().Set("X-Request-Id", "from-header")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"requestId":"from-body","code":20002,"message":"instance already exists","details":[{"field":"name"}]}`)
		case "/nocode":
			w.Header().Set("X-Request-Id", "from-header")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"message":"bad"}`)
		case "/text":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "upstream exploded")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	do := func(path string) *APIError {
		_, err := c.Do(context.Background(), &Request{Operation: "GetThing", Method: http.MethodPost, Path: path})
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("%s: error = %v", path, err)
		}
		return apiErr
	}

	e := do("/json")
	if e.Code != 20002 || e.StatusCode != http.StatusConflict || e.RequestID != "from-body" || len(e.Details) != 1 || e.NotFound() {
		t.Errorf("error = %+v", e)
	}
	if want := "An error occurred (20002) when calling the GetThing operation: instance already exists"; e.Error() != want {
		t.Errorf("message = %q", e.Error())
	}
	if e := do("/nocode"); e.RequestID != "from-header" || e.CodeLabel() != "HTTP 400" || e.Message != "bad" {
		t.Errorf("error = %+v", e)
	}
	if e := do("/text"); e.Message != "Internal Server Error: upstream exploded" {
		t.Errorf("message = %q", e.Message)
	}
	if e := do("/missing"); !e.NotFound() || e.Message != "Not Found" {
		t.Errorf("error = %+v", e)
	}
}

func TestRetryPolicy(t *testing.T) {
	cases := []struct {
		method string
		status int
		calls  int
	}{
		{http.MethodGet, 429, 3}, {http.MethodPost, 429, 3}, {http.MethodPatch, 503, 3},
		{http.MethodGet, 502, 3}, {http.MethodDelete, 504, 3}, {http.MethodPut, 502, 3},
		{http.MethodPost, 502, 1}, {http.MethodPatch, 504, 1}, // may have been processed: never replayed
		{http.MethodGet, 500, 1}, {http.MethodGet, 404, 1}, {http.MethodPost, 400, 1}, {http.MethodGet, 403, 1},
	}
	for _, tc := range cases {
		calls := 0
		c, rec := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
			calls++
			w.WriteHeader(tc.status)
		})
		_, err := c.Do(context.Background(), &Request{Operation: "Op", Method: tc.method, Path: "/x"})
		if err == nil || calls != tc.calls || len(rec.sleeps) != tc.calls-1 {
			t.Errorf("%s %d: calls = %d (want %d), sleeps = %v, err = %v", tc.method, tc.status, calls, tc.calls, rec.sleeps, err)
		}
	}
}

func TestBackoffAndRetryAfter(t *testing.T) {
	c := &Client{Jitter: func() float64 { return 0.5 }}
	for attempt, want := range map[int]time.Duration{1: 250 * time.Millisecond, 2: 500 * time.Millisecond, 3: time.Second, 20: 10 * time.Second, 80: 10 * time.Second} {
		if got := c.backoff(attempt, nil); got != want {
			t.Errorf("backoff(%d) = %s, want %s", attempt, got, want)
		}
	}
	header := func(v string) *Response { return &Response{Header: http.Header{"Retry-After": {v}}} }
	if got := c.backoff(1, header("5")); got != 5*time.Second {
		t.Errorf("Retry-After seconds = %s", got)
	}
	if got := c.backoff(1, header("100000")); got != maxRetryAfter {
		t.Errorf("Retry-After is capped, got %s", got)
	}
	if got := c.backoff(1, header("soon")); got != 250*time.Millisecond {
		t.Errorf("an unreadable Retry-After falls back to backoff, got %s", got)
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if d, ok := retryAfter(now.Add(30*time.Second).Format(http.TimeFormat), now); !ok || d != 30*time.Second {
		t.Errorf("Retry-After date = %s, %v", d, ok)
	}
	if d, ok := retryAfter(now.Add(-time.Hour).Format(http.TimeFormat), now); !ok || d != 0 {
		t.Errorf("Retry-After in the past = %s, %v", d, ok)
	}
}

func TestSuccessAfterRetry(t *testing.T) {
	calls := 0
	c, rec := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	})
	if _, err := c.Do(context.Background(), &Request{Operation: "Op", Method: http.MethodPost, Path: "/x", Body: []byte(`{"a":1}`)}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(rec.sleeps) != 1 || rec.sleeps[0] != 2*time.Second {
		t.Errorf("calls = %d, sleeps = %v", calls, rec.sleeps)
	}
}

func TestTransportErrors(t *testing.T) {
	// A closed port: the connection is refused before anything is sent, so
	// even a POST is retried.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + l.Addr().String()
	l.Close()
	rec := &recorder{}
	c := &Client{Endpoint: endpoint, MaxAttempts: 3, Sleep: rec.sleep}
	_, err = c.Do(context.Background(), &Request{Operation: "Op", Method: http.MethodPost, Path: "/x", Body: []byte(`{}`)})
	var te *TransportError
	if !errors.As(err, &te) || len(rec.sleeps) != 2 {
		t.Fatalf("error = %v, sleeps = %v", err, rec.sleeps)
	}
	if !strings.HasPrefix(err.Error(), `Could not connect to the endpoint URL "`+endpoint+`"`) {
		t.Errorf("message = %q", err.Error())
	}

	// A cancelled context is not retried.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec.sleeps = nil
	if _, err := c.Do(ctx, &Request{Operation: "Op", Method: http.MethodGet, Path: "/x"}); err == nil || len(rec.sleeps) != 0 {
		t.Errorf("error = %v, sleeps = %v", err, rec.sleeps)
	}

	for _, bad := range []string{"", "api.hikube.cloud", "://x"} {
		c := &Client{Endpoint: bad}
		if _, err := c.Do(context.Background(), &Request{Method: http.MethodGet, Path: "/x"}); err == nil || !strings.Contains(err.Error(), "invalid endpoint URL") {
			t.Errorf("endpoint %q: error = %v", bad, err)
		}
	}
}

func TestDebugLogRedactsSecrets(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	var log strings.Builder
	c.Debug = &log
	if _, err := c.Do(context.Background(), &Request{Operation: "Op", Method: http.MethodPost, Path: "/x", Body: []byte(`{"a":1}`)}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"> POST " + c.Endpoint + "/x (attempt 1)", "> X-Hikube-Api-Key: sk_hk_keyid_********", `> {"a":1}`, "< HTTP 200 OK", `< {"ok":true}`} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("missing %q in:\n%s", want, log.String())
		}
	}
	if strings.Contains(log.String(), "sk_hk_keyid_secret") {
		t.Error("the API key leaked in the debug log")
	}
}

func TestRedactKey(t *testing.T) {
	for in, want := range map[string]string{
		"sk_hk_0123abcd_s3cr3t":       "sk_hk_0123abcd_********",
		"sk_hk_0123abcd_s3c_with_und": "sk_hk_0123abcd_********",
		"something-else":              "********",
		"":                            "********",
	} {
		if got := RedactKey(in); got != want {
			t.Errorf("RedactKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNewHTTPClient(t *testing.T) {
	hc, err := NewHTTPClient(TransportOptions{ConnectTimeout: time.Second, ReadTimeout: 2 * time.Second, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	tr := hc.Transport.(*http.Transport)
	if tr.ResponseHeaderTimeout != 2*time.Second || tr.TLSHandshakeTimeout != time.Second || !tr.TLSClientConfig.InsecureSkipVerify {
		t.Errorf("transport = %+v", tr)
	}
	if _, err := NewHTTPClient(TransportOptions{CABundle: "/does/not/exist.pem"}); err == nil {
		t.Error("a missing CA bundle was accepted")
	}
	empty := t.TempDir() + "/empty.pem"
	if err := writeEmpty(empty); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHTTPClient(TransportOptions{CABundle: empty}); err == nil {
		t.Error("a CA bundle without certificate was accepted")
	}
}
