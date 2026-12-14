package client

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRedirectIsAnErrorWhateverTheHTTPClient(t *testing.T) {
	var received int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received++ }))
	defer other.Close()

	configured, err := NewHTTPClient(TransportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for name, httpClient := range map[string]*http.Client{
		"none":       nil,
		"default":    {}, // would follow redirects
		"configured": configured,
	} {
		c, rec := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/there", http.StatusTemporaryRedirect)
		})
		c.HTTP = httpClient
		_, err := c.Do(context.Background(), &Request{Operation: "ListThings", Method: http.MethodGet, Path: "/things"})
		var redirect *RedirectError
		if !errors.As(err, &redirect) {
			t.Fatalf("%s: error = %v, want a RedirectError", name, err)
		}
		if redirect.StatusCode != http.StatusTemporaryRedirect || redirect.Location != other.URL+"/there" || redirect.Operation != "ListThings" {
			t.Errorf("%s: redirect = %+v", name, redirect)
		}
		for _, want := range []string{"HTTP 307", other.URL + "/there", "not followed", c.Endpoint} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: message %q lacks %q", name, err.Error(), want)
			}
		}
		if len(rec.sleeps) != 0 {
			t.Errorf("%s: a redirect was retried", name)
		}
		// The caller's client is left as it was.
		if httpClient != nil && name == "default" && httpClient.CheckRedirect != nil {
			t.Errorf("%s: the supplied client was modified", name)
		}
	}
	if received != 0 {
		t.Errorf("the redirect target received %d request(s)", received)
	}

	// A redirect without a target (304 and the like) is reported as well.
	c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotModified) })
	_, err = c.Do(context.Background(), &Request{Operation: "Op", Method: http.MethodGet, Path: "/x"})
	var redirect *RedirectError
	if !errors.As(err, &redirect) || redirect.Location != "" || strings.Contains(err.Error(), ` to "`) {
		t.Errorf("error = %v", err)
	}
}

func TestValidateEndpoint(t *testing.T) {
	for _, c := range []struct {
		endpoint  string
		allowHTTP bool
		want      string // "" when accepted, else part of the error
	}{
		{"https://api.hikube.cloud", false, ""},
		{"https://api.hikube.cloud:8443/prefix", false, ""},
		{"http://localhost:8080", false, ""},
		{"http://LOCALHOST", false, ""},
		{"http://api.localhost:8080", false, ""},
		{"http://127.0.0.1:8080", false, ""},
		{"http://127.8.9.10", false, ""},
		{"http://[::1]:8080", false, ""},
		{"http://api.hikube.cloud", false, "does not use HTTPS"},
		{"http://api.hikube.cloud", true, ""},
		{"http://10.0.0.5:8080", false, "does not use HTTPS"},
		{"http://0.0.0.0:8080", false, "does not use HTTPS"},
		{"http://[::ffff:10.0.0.5]", false, "does not use HTTPS"},
		{"http://localhost.example.com", false, "does not use HTTPS"},
		{"http://notlocalhost", false, "does not use HTTPS"},
		{"http://127.0.0.1.example.com", false, "does not use HTTPS"},
		{"", false, "Invalid endpoint URL"},
		{"api.hikube.cloud", false, "Invalid endpoint URL"},
		{"://x", false, "Invalid endpoint URL"},
		{"ftp://api.hikube.cloud", true, "Invalid endpoint URL"},
		{"file:///etc/passwd", true, "Invalid endpoint URL"},
		{"https://", false, "Invalid endpoint URL"},
	} {
		err := ValidateEndpoint(c.endpoint, c.allowHTTP)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("ValidateEndpoint(%q, %v) = %v, want no error", c.endpoint, c.allowHTTP, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("ValidateEndpoint(%q, %v) = %v, want an error with %q", c.endpoint, c.allowHTTP, err, c.want)
		}
	}

	// The client itself refuses, before anything is sent.
	c := &Client{Endpoint: "http://api.example.test", APIKey: "sk_hk_keyid_secret"}
	_, err := c.Do(context.Background(), &Request{Operation: "Op", Method: http.MethodGet, Path: "/x"})
	var insecure *InsecureEndpointError
	if !errors.As(err, &insecure) || insecure.Endpoint != "http://api.example.test" {
		t.Errorf("error = %v, want an InsecureEndpointError", err)
	}
}

func TestRedactBody(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// Nothing secret: the bytes are untouched, layout included.
		{`{ "name": "web-1",  "sshKeys": ["ssh-ed25519 AAAA"], "authEnabled": true, "maxConnections": 10, "certManager": {"enabled": true} }`, ""},
		{`[]`, ""},
		{`not json <html>password=x</html>`, ""},
		// Secret fields, at any depth, whatever the spelling.
		{`{"password":"p4ss","name":"n"}`, `{"password":"********","name":"n"}`},
		{`{"Password":"a","db_password":"b","access_secret_key":"c","accessKeyId":"d","client-key-data":"e","apiKey":"f","userData":"g","tokenFile":"h","kubeconfig":"i","privateKey":"j"}`,
			`{"Password":"********","db_password":"********","access_secret_key":"********","accessKeyId":"********","client-key-data":"********","apiKey":"********","userData":"********","tokenFile":"********","kubeconfig":"********","privateKey":"********"}`},
		{`{"users":[{"username":"app","password":"x"},{"username":"ro","password":"y"}]}`,
			`{"users":[{"username":"app","password":"********"},{"username":"ro","password":"********"}]}`},
		// Everything below a secret field is masked, structure kept.
		{`{"secrets":{"accessKeyId":"a","nested":{"deep":["x","y"]},"port":5432}}`,
			`{"secrets":{"accessKeyId":"********","nested":{"deep":["********","********"]},"port":"********"}}`},
		{`{"credentials":["a","b"]}`, `{"credentials":["********","********"]}`},
		// Empty values, booleans and nulls say nothing and are kept.
		{`{"password":"","token":null,"secretEnabled":true}`, ""},
		// Key order and the other values are preserved.
		{`{"z":1,"password":"p","a":[1,2.5,"s"],"big":12345678901234567890}`, `{"z":1,"password":"********","a":[1,2.5,"s"],"big":12345678901234567890}`},
	} {
		want := c.want
		if want == "" {
			want = c.in
		}
		if got := string(redactBody([]byte(c.in))); got != want {
			t.Errorf("redactBody(%s)\n got: %s\nwant: %s", c.in, got, want)
		}
	}
}

func TestDebugLogMasksSecrets(t *testing.T) {
	var log bytes.Buffer
	c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "session=COOKIE-SECRET")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":3,"message":"bad password","details":[{"password":"ECHOED-SECRET"}]}`))
	})
	c.Debug = &log
	_, err := c.Do(context.Background(), &Request{
		Operation: "CreateUser", Method: http.MethodPost, Path: "/users", Body: []byte(`{"username":"app","password":"SENT-SECRET"}`),
	})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Message != "bad password" {
		t.Fatalf("error = %v", err)
	}
	out := log.String()
	for _, secret := range []string{"SENT-SECRET", "ECHOED-SECRET", "COOKIE-SECRET", "sk_hk_keyid_secret"} {
		if strings.Contains(out, secret) {
			t.Errorf("the debug log contains %s:\n%s", secret, out)
		}
	}
	for _, want := range []string{`> {"username":"app","password":"********"}`, `"message":"bad password"`, "Set-Cookie: ********", "X-Hikube-Api-Key: sk_hk_keyid_********"} {
		if !strings.Contains(out, want) {
			t.Errorf("the debug log lacks %q:\n%s", want, out)
		}
	}
}
