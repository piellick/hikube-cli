// Package client sends requests to the Hikube API: authentication, retries,
// error decoding and wire-level debug logging.
package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// APIKeyHeader carries the project API key.
const APIKeyHeader = "X-Hikube-Api-Key"

// Backoff bounds between two attempts.
const (
	baseBackoff   = 500 * time.Millisecond
	maxBackoff    = 20 * time.Second
	maxRetryAfter = 2 * time.Minute
)

// Client calls the Hikube API.
type Client struct {
	Endpoint    string // scheme and host, without trailing slash
	AllowHTTP   bool   // accept a plain HTTP endpoint on another machine
	APIKey      string
	UserAgent   string
	MaxAttempts int // total attempts per request, at least 1
	HTTP        *http.Client
	Debug       io.Writer // wire log destination, nil to disable

	// Sleep and Jitter are replaceable in tests.
	Sleep  func(ctx context.Context, d time.Duration) error
	Jitter func() float64 // in [0, 1)
}

// Request is one API call.
type Request struct {
	Operation string // API operation name, used in error messages
	Method    string
	Path      string // expanded path, starting with "/"
	Query     url.Values
	Body      []byte // nil when the operation has no body
}

// Response is a successful (2xx) API response.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// TransportOptions configures the HTTP transport.
type TransportOptions struct {
	ConnectTimeout time.Duration // 0 disables the timeout
	ReadTimeout    time.Duration // time to wait for response headers, 0 disables
	CABundle       string        // PEM file of extra certificate authorities
	Insecure       bool          // skip TLS certificate verification
}

// noRedirect makes the HTTP client hand a redirect back instead of following
// it. The API key travels in a header of its own, which net/http would send
// along to wherever the redirect points: unlike Authorization, it is not
// dropped when the host changes.
func noRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// NewHTTPClient builds an HTTP client honouring the proxy environment
// variables and the given options. It never follows redirects.
func NewHTTPClient(opts TransportOptions) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: opts.ConnectTimeout, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = opts.ConnectTimeout
	tr.ResponseHeaderTimeout = opts.ReadTimeout
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if opts.CABundle != "" {
		pem, err := os.ReadFile(opts.CABundle)
		if err != nil {
			return nil, fmt.Errorf("read CA bundle: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("CA bundle %s contains no certificate", opts.CABundle)
		}
		tlsConfig.RootCAs = pool
	}
	if opts.Insecure {
		tlsConfig.InsecureSkipVerify = true //nolint:gosec // explicit --no-verify-ssl
	}
	tr.TLSClientConfig = tlsConfig
	return &http.Client{Transport: tr, CheckRedirect: noRedirect}, nil
}

// Do sends the request, retrying transient failures, and returns the response
// or an *APIError when the API answers with an error status.
func (c *Client) Do(ctx context.Context, req *Request) (*Response, error) {
	attempts := c.MaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	target, err := c.url(req)
	if err != nil {
		return nil, err
	}

	for attempt := 1; ; attempt++ {
		resp, err := c.send(ctx, req, target, attempt)
		if err == nil && resp.StatusCode < 300 {
			return resp, nil
		}
		if err == nil && resp.StatusCode < 400 {
			return nil, &RedirectError{
				Operation: req.Operation, Endpoint: c.Endpoint,
				StatusCode: resp.StatusCode, Location: resp.Header.Get("Location"),
			}
		}
		var apiErr *APIError
		if err == nil {
			apiErr = decodeError(req.Operation, resp)
			err = apiErr
		}
		if attempt >= attempts || ctx.Err() != nil || !retryable(req.Method, resp, err) {
			return nil, err
		}
		delay := c.backoff(attempt, resp)
		c.debugf("* attempt %d/%d failed (%v), retrying in %s", attempt, attempts, err, delay.Round(time.Millisecond))
		if err := c.sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

// ValidateEndpoint checks that the API key can be sent to an endpoint: an
// https URL, or an http one when it points to this machine or when plain HTTP
// was explicitly allowed. Over plain HTTP anyone on the path reads the key.
func ValidateEndpoint(endpoint string, allowHTTP bool) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("Invalid endpoint URL %q: expected something like https://api.hikube.cloud", endpoint)
	}
	if u.Scheme == "http" && !allowHTTP && !isLoopback(u.Hostname()) {
		return &InsecureEndpointError{Endpoint: endpoint}
	}
	return nil
}

// isLoopback reports whether a host name or address designates this machine.
func isLoopback(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Client) url(req *Request) (string, error) {
	if err := ValidateEndpoint(c.Endpoint, c.AllowHTTP); err != nil {
		return "", err
	}
	target := strings.TrimRight(c.Endpoint, "/") + req.Path
	if len(req.Query) > 0 {
		target += "?" + req.Query.Encode()
	}
	return target, nil
}

func (c *Client) send(ctx context.Context, req *Request, target string, attempt int) (*Response, error) {
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, target, body)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Accept", "application/json")
	if req.Body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if c.UserAgent != "" {
		httpReq.Header.Set("User-Agent", c.UserAgent)
	}
	if c.APIKey != "" {
		httpReq.Header.Set(APIKeyHeader, c.APIKey)
	}
	c.debugRequest(httpReq, req.Body, attempt)

	// A copy of the client, so that redirects are refused whichever one the
	// caller supplied.
	var httpClient http.Client
	if c.HTTP != nil {
		httpClient = *c.HTTP
	}
	httpClient.CheckRedirect = noRedirect
	start := time.Now()
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		c.debugf("* request failed after %s: %v", time.Since(start).Round(time.Millisecond), err)
		return nil, &TransportError{Operation: req.Operation, Endpoint: c.Endpoint, Err: err}
	}
	defer httpResp.Body.Close()
	data, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, &TransportError{Operation: req.Operation, Endpoint: c.Endpoint, Err: err}
	}
	c.debugResponse(httpResp, data, time.Since(start))
	return &Response{StatusCode: httpResp.StatusCode, Header: httpResp.Header, Body: data}, nil
}

// retryable decides whether another attempt may succeed and is safe.
func retryable(method string, resp *Response, err error) bool {
	idempotent := method == http.MethodGet || method == http.MethodPut || method == http.MethodDelete || method == http.MethodHead
	var te *TransportError
	if errors.As(err, &te) {
		if errors.Is(err, context.Canceled) {
			return false
		}
		if idempotent {
			return true
		}
		// A request that never left is safe to send again, whatever it does.
		var opErr *net.OpError
		return errors.As(err, &opErr) && opErr.Op == "dial"
	}
	if resp == nil {
		return false
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		// Rate limited, or the platform said to retry (code 10004): the
		// request was not processed.
		return true
	case http.StatusBadGateway, http.StatusGatewayTimeout:
		return idempotent
	}
	return false
}

// backoff returns how long to wait before the next attempt: the server's
// Retry-After when present, otherwise exponential backoff with full jitter.
func (c *Client) backoff(attempt int, resp *Response) time.Duration {
	if resp != nil {
		if d, ok := retryAfter(resp.Header.Get("Retry-After"), time.Now()); ok {
			if d > maxRetryAfter {
				d = maxRetryAfter
			}
			return d
		}
	}
	ceiling := baseBackoff << (attempt - 1)
	if ceiling > maxBackoff || ceiling <= 0 {
		ceiling = maxBackoff
	}
	jitter := rand.Float64 //nolint:gosec // jitter does not need a CSPRNG
	if c.Jitter != nil {
		jitter = c.Jitter
	}
	return time.Duration(jitter() * float64(ceiling))
}

func retryAfter(header string, now time.Time) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	if secs, err := strconv.ParseFloat(header, 64); err == nil && secs >= 0 {
		return time.Duration(secs * float64(time.Second)), true
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := t.Sub(now); d > 0 {
			return d, true
		}
		return 0, true
	}
	return 0, false
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) debugf(format string, args ...any) {
	if c.Debug != nil {
		fmt.Fprintf(c.Debug, format+"\n", args...)
	}
}

func (c *Client) debugRequest(r *http.Request, body []byte, attempt int) {
	if c.Debug == nil {
		return
	}
	c.debugf("> %s %s (attempt %d)", r.Method, r.URL.String(), attempt)
	c.debugHeaders(">", r.Header)
	if len(body) > 0 {
		c.debugf("> %s", redactBody(body))
	}
}

func (c *Client) debugResponse(r *http.Response, body []byte, elapsed time.Duration) {
	if c.Debug == nil {
		return
	}
	c.debugf("< HTTP %s (%s)", r.Status, elapsed.Round(time.Millisecond))
	c.debugHeaders("<", r.Header)
	if len(body) > 0 {
		c.debugf("< %s", redactBody(bytes.TrimSpace(body)))
	}
}

func (c *Client) debugHeaders(prefix string, h http.Header) {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, v := range h[name] {
			if secretHeaders[strings.ToLower(name)] {
				v = RedactKey(v)
			}
			c.debugf("%s %s: %s", prefix, name, v)
		}
	}
}

// secretHeaders are never written in full to the debug log.
var secretHeaders = map[string]bool{
	strings.ToLower(APIKeyHeader): true,
	"authorization":               true,
	"proxy-authorization":         true,
	"cookie":                      true,
	"set-cookie":                  true,
}

// RedactKey hides the secret part of an API key (sk_hk_<keyId>_<secret>),
// keeping the key identifier so that logs still tell which key was used.
func RedactKey(key string) string {
	parts := strings.SplitN(key, "_", 4)
	if len(parts) == 4 && parts[0] == "sk" && parts[1] == "hk" {
		return "sk_hk_" + parts[2] + "_********"
	}
	return "********"
}
