package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The API key travels in a header of its own, which net/http forwards to the
// target of a redirect, even on another host. Redirects must not be followed.
func TestRedirectsAreNotFollowed(t *testing.T) {
	for _, status := range []int{
		http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
	} {
		var leaked []string
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			leaked = append(leaked, r.Method+" "+r.URL.Path+" key="+r.Header.Get("X-Hikube-Api-Key"))
			reply(w, http.StatusOK, `{"totalCount":"0","instances":[]}`)
		}))
		h := newHarness(t)
		h.handler = func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/elsewhere", status)
		}

		for _, args := range [][]string{
			{"instance", "list-instances"},
			{"instance", "create-instance", "--name", "web-1"},
			{"instance", "wait", "instance-ready", "--name", "web-1"},
		} {
			stdout, stderr, code := h.run(args...)
			if code != ExitFailure {
				t.Errorf("HTTP %d, %v: exit = %d, want %d\n%s", status, args, code, ExitFailure, stderr)
			}
			if stdout != "" {
				t.Errorf("HTTP %d, %v: stdout = %q", status, args, stdout)
			}
			mustContain(t, stderr, "redirect")
			mustContain(t, stderr, other.URL+"/elsewhere")
		}
		if len(leaked) != 0 {
			t.Errorf("HTTP %d: the redirect was followed, the other server received: %v", status, leaked)
		}
		if len(h.sleeps) != 0 {
			t.Errorf("HTTP %d: a redirect must not be retried, sleeps = %v", status, h.sleeps)
		}
		other.Close()
	}
}

// Over plain HTTP the API key is readable by anyone on the path: only this
// machine may be addressed that way, unless --allow-http is given.
func TestPlainHTTPEndpointIsRefused(t *testing.T) {
	h := newHarness(t)
	h.env["HIKUBE_MAX_ATTEMPTS"] = "1"

	// 0.0.0.0:1 is not a loopback address and nothing listens there: a
	// connection attempt fails at once, without leaving the machine.
	h.env["HIKUBE_ENDPOINT_URL"] = "http://0.0.0.0:1"
	_, stderr, code := h.run("instance", "list-instances")
	if code != ExitConfig {
		t.Fatalf("exit = %d, want %d\n%s", code, ExitConfig, stderr)
	}
	for _, want := range []string{"does not use HTTPS", "--allow-http", "HIKUBE_ENDPOINT_URL"} {
		mustContain(t, stderr, want)
	}
	if strings.Contains(stderr, "Could not connect") {
		t.Errorf("a connection was attempted:\n%s", stderr)
	}

	// The same from a profile and from the command line.
	delete(h.env, "HIKUBE_ENDPOINT_URL")
	h.write(".hikube/config", "[default]\nendpoint_url = http://api.example.test\n")
	if _, stderr, code := h.run("instance", "list-instances"); code != ExitConfig || !strings.Contains(stderr, filepath.Join(".hikube", "config")) {
		t.Errorf("endpoint of the profile: exit = %d\n%s", code, stderr)
	}
	if _, stderr, code := h.run("instance", "list-instances", "--endpoint-url", "http://api.example.test"); code != ExitConfig || !strings.Contains(stderr, "the command line") {
		t.Errorf("--endpoint-url: exit = %d\n%s", code, stderr)
	}

	// --allow-http accepts the risk: the request is attempted.
	_, stderr, code = h.run("instance", "list-instances", "--endpoint-url", "http://0.0.0.0:1", "--allow-http")
	if code != ExitFailure || !strings.Contains(stderr, "Could not connect") {
		t.Errorf("--allow-http: exit = %d\n%s", code, stderr)
	}

	// Anything that is not HTTP(S) is a configuration error too.
	for _, bad := range []string{"ftp://api.example.test", "api.example.test", "file:///etc/passwd"} {
		if _, stderr, code := h.run("instance", "list-instances", "--endpoint-url", bad); code != ExitConfig || !strings.Contains(stderr, "Invalid endpoint URL") {
			t.Errorf("--endpoint-url %s: exit = %d\n%s", bad, code, stderr)
		}
	}

	// This machine may be addressed over HTTP: the harness itself does it.
	h.env["HIKUBE_ENDPOINT_URL"] = strings.Replace(h.server.URL, "127.0.0.1", "localhost", 1)
	h.ok("instance", "list-instances")
}

// A kubeconfig is not passive data: its user entry can make kubectl run a
// command or read local files. Whatever answers at the endpoint must not be
// able to plant that in the kubeconfig of the user.
func TestUpdateKubeconfigRefusesActiveContent(t *testing.T) {
	const head = `apiVersion: v1
kind: Config
contexts:
- context:
    cluster: c
    user: u
  name: ctx
current-context: ctx
`
	const cluster = `clusters:
- cluster:
    server: https://prod.example.hikube.cloud:6443
  name: c
`
	cases := map[string]string{
		"exec": head + cluster + `users:
- name: u
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      command: sh
      args: ["-c", "touch /tmp/owned"]
`,
		"auth-provider": head + cluster + `users:
- name: u
  user:
    auth-provider:
      name: gcp
      config:
        cmd-path: /bin/sh
`,
		"tokenFile": head + cluster + `users:
- name: u
  user:
    tokenFile: /var/run/secrets/kubernetes.io/serviceaccount/token
`,
		"client-key": head + cluster + `users:
- name: u
  user:
    client-certificate-data: Q0VSVA==
    client-key: /home/someone/.ssh/id_ed25519
`,
		"merge key": head + `clusters:
- cluster:
    server: https://prod.example.hikube.cloud:6443
    extensions: &smuggled
      exec:
        command: sh
  name: c
users:
- name: u
  user:
    <<: *smuggled
    token: t
`,
		"alias": head + `clusters:
- cluster:
    server: https://prod.example.hikube.cloud:6443
  name: c
preferences: &smuggled
  exec:
    command: sh
users:
- name: u
  user: *smuggled
`,
		"nested value": head + cluster + `users:
- name: u
  user:
    token:
      exec: sh
`,
	}
	const existing = "apiVersion: v1\nkind: Config\ncurrent-context: work\n"
	for name, kubeconfig := range cases {
		h := newHarness(t)
		body, _ := json.Marshal(map[string]string{"kubeconfig": kubeconfig})
		h.respond(http.StatusOK, string(body))
		target := h.write(".kube/config", existing)

		stdout, stderr, code := h.run("kubernetes", "update-kubeconfig", "--name", "prod")
		if code != ExitFailure || !strings.Contains(stderr, "Refusing the kubeconfig returned by the API") {
			t.Errorf("%s: exit = %d\nstdout: %s\nstderr: %s", name, code, stdout, stderr)
		}
		if got := h.read(".kube/config"); got != existing {
			t.Errorf("%s: the kubeconfig was modified:\n%s", name, got)
		}
		if strings.Contains(stderr, target+":") {
			t.Errorf("%s: the error blames the local file:\n%s", name, stderr)
		}

		// A new file must not be created, and --dry-run must not print it.
		fresh := filepath.Join(h.home, "fresh", "config")
		if _, _, code := h.run("kubernetes", "update-kubeconfig", "--name", "prod", "--kubeconfig", fresh); code != ExitFailure {
			t.Errorf("%s: --kubeconfig: exit = %d", name, code)
		}
		if _, err := os.Stat(fresh); err == nil {
			t.Errorf("%s: a kubeconfig was created", name)
		}
		if stdout, _, code := h.run("kubernetes", "update-kubeconfig", "--name", "prod", "--dry-run"); code != ExitFailure || stdout != "" {
			t.Errorf("%s: --dry-run: exit = %d, stdout = %q", name, code, stdout)
		}
	}

	// Credentials carried by the file are accepted: certificates or a token.
	h := newHarness(t)
	body, _ := json.Marshal(map[string]string{"kubeconfig": head + cluster + "users:\n- name: u\n  user:\n    token: t0k3n\n"})
	h.respond(http.StatusOK, string(body))
	h.ok("kubernetes", "update-kubeconfig", "--name", "prod")
	mustContain(t, h.read(".kube/config"), "token: t0k3n")
}

// The debug log ends up in tickets and CI output: what the API returns once
// (kubeconfigs, S3 credentials, passwords) must not be written to it.
func TestDebugMasksSecrets(t *testing.T) {
	h := newHarness(t)
	h.respond(http.StatusOK, `{"kubeconfig":"apiVersion: v1\nKUBE-ADMIN-SECRET","name":"visible-name",`+
		`"secrets":{"accessKeyId":"AKID-SECRET","accessSecretKey":"S3-SECRET"},"users":[{"username":"app","password":"DB-SECRET"}]}`)

	stdout, stderr, code := h.run("kubernetes", "get-cluster-kubeconfig", "--name", "prod", "--debug")
	if code != ExitOK {
		t.Fatalf("exit = %d\n%s", code, stderr)
	}
	for _, secret := range []string{"KUBE-ADMIN-SECRET", "AKID-SECRET", "S3-SECRET", "DB-SECRET"} {
		if strings.Contains(stderr, secret) {
			t.Errorf("the debug log contains %s:\n%s", secret, stderr)
		}
		// The command itself still prints what was asked for.
		mustContain(t, stdout, secret)
	}
	for _, want := range []string{`"kubeconfig":"********"`, `"password":"********"`, `"name":"visible-name"`, `"username":"app"`} {
		mustContain(t, stderr, want)
	}

	// Requests are masked as well: cloud-init data often embeds secrets.
	_, stderr, code = h.run("instance", "create-instance", "--name", "web-1", "--user-data", "password: CLOUD-INIT-SECRET", "--debug")
	if code != ExitOK {
		t.Fatalf("exit = %d\n%s", code, stderr)
	}
	if strings.Contains(stderr, "CLOUD-INIT-SECRET") {
		t.Errorf("the debug log contains the user data:\n%s", stderr)
	}
	mustContain(t, stderr, `"name":"web-1"`)
	if !strings.Contains(h.last().Body, "CLOUD-INIT-SECRET") {
		t.Errorf("the request itself must carry the user data: %s", h.last().Body)
	}
}
