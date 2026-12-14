package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	testKey     = "sk_hk_0123456789abcdef0123456789abcdef_topsecret"
	testProject = "11111111-2222-3333-4444-555555555555"
)

type recorded struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   string
}

// harness runs the CLI in-process against a fake Hikube API.
type harness struct {
	t        *testing.T
	server   *httptest.Server
	home     string
	env      map[string]string
	stdin    string
	requests []recorded
	sleeps   []time.Duration
	handler  http.HandlerFunc
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, home: t.TempDir()}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.requests = append(h.requests, recorded{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: string(body),
		})
		if h.handler == nil {
			reply(w, http.StatusOK, `{}`)
			return
		}
		h.handler(w, r)
	}))
	t.Cleanup(h.server.Close)
	h.env = map[string]string{
		"HIKUBE_API_KEY":      testKey,
		"HIKUBE_PROJECT_ID":   testProject,
		"HIKUBE_ENDPOINT_URL": h.server.URL,
	}
	return h
}

func reply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// respond makes the fake API answer every request with the same response.
func (h *harness) respond(status int, body string) {
	h.handler = func(w http.ResponseWriter, _ *http.Request) { reply(w, status, body) }
}

func (h *harness) run(args ...string) (stdout, stderr string, code int) {
	h.t.Helper()
	var out, errOut bytes.Buffer
	code = Run(context.Background(), Options{
		Args:   args,
		Stdin:  strings.NewReader(h.stdin),
		Stdout: &out,
		Stderr: &errOut,
		LookupEnv: func(name string) (string, bool) {
			v, ok := h.env[name]
			return v, ok
		},
		HomeDir: h.home,
		Sleep: func(_ context.Context, d time.Duration) error {
			h.sleeps = append(h.sleeps, d)
			return nil
		},
	})
	return out.String(), errOut.String(), code
}

// ok runs a command that must succeed and returns its standard output.
func (h *harness) ok(args ...string) string {
	h.t.Helper()
	stdout, stderr, code := h.run(args...)
	if code != ExitOK {
		h.t.Fatalf("hikube %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, stdout, stderr)
	}
	return stdout
}

func (h *harness) last() recorded {
	h.t.Helper()
	if len(h.requests) == 0 {
		h.t.Fatal("no request was sent")
	}
	return h.requests[len(h.requests)-1]
}

func (h *harness) write(rel, content string) string {
	h.t.Helper()
	path := filepath.Join(h.home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		h.t.Fatal(err)
	}
	return path
}

func (h *harness) read(rel string) string {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.home, rel))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(data)
}

func jsonEqual(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad expectation: %v\n%s", err, want)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if !bytes.Equal(gb, wb) {
		t.Errorf("JSON mismatch\n got: %s\nwant: %s", gb, wb)
	}
}

// fileMode returns the permission bits of a file. Windows has none, so the
// mode of a private file is reported there.
func fileMode(path string) (os.FileMode, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if runtime.GOOS == "windows" {
		return 0o600, nil
	}
	return st.Mode().Perm(), nil
}

func mustContain(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("missing %q in:\n%s", want, text)
	}
}

const instances = `{
  "totalCount": "2",
  "instances": [
    {"id": "i-1", "name": "web-1", "instanceType": "u1.medium", "status": "ready", "running": true,
     "disks": [{"name": "system", "size": "20"}], "network": {"publicIpv4": true, "publicIp": "203.0.113.10"}},
    {"id": "i-2", "name": "db-1", "instanceType": "m1.large", "status": "provisioning", "running": false,
     "disks": [{"name": "system", "size": "50"}, {"name": "data", "size": "200"}], "network": {"publicIpv4": false}}
  ]
}`

func TestListSendsAuthenticatedRequest(t *testing.T) {
	h := newHarness(t)
	h.respond(200, instances)
	out := h.ok("instance", "list-instances")

	req := h.last()
	if req.Method != http.MethodGet || req.Path != "/instance/v1alpha1/projects/"+testProject+"/instances" {
		t.Errorf("unexpected request %s %s", req.Method, req.Path)
	}
	if got := req.Header.Get("X-Hikube-Api-Key"); got != testKey {
		t.Errorf("api key header = %q", got)
	}
	if ua := req.Header.Get("User-Agent"); !strings.HasPrefix(ua, "hikube-cli/") {
		t.Errorf("user agent = %q", ua)
	}
	if req.Body != "" {
		t.Errorf("GET carried a body: %q", req.Body)
	}
	// JSON output: four-space indent, server key order, int64 strings as numbers.
	mustContain(t, out, "{\n    \"totalCount\": 2,\n    \"instances\": [\n        {\n            \"id\": \"i-1\",")
	mustContain(t, out, `"size": 200`)
}

func TestQueryAndOutputFormats(t *testing.T) {
	h := newHarness(t)
	h.respond(200, instances)

	if got := h.ok("instance", "list-instances", "--query", "instances[?status=='ready'].name", "--output", "text"); got != "web-1\n" {
		t.Errorf("text = %q", got)
	}
	// Normalised integers compare as numbers in JMESPath.
	if got := h.ok("instance", "list-instances", "--query", "instances[?disks[0].size > `30`].name | [0]", "--output", "text"); got != "db-1\n" {
		t.Errorf("numeric filter = %q", got)
	}
	got := h.ok("instance", "list-instances", "--query", "instances[].[name,status]", "--output", "text")
	if got != "web-1\tready\ndb-1\tprovisioning\n" {
		t.Errorf("text rows = %q", got)
	}
	yaml := h.ok("instance", "list-instances", "--output", "yaml")
	mustContain(t, yaml, "totalCount: 2\ninstances:\n  - id: i-1\n    name: web-1\n")
	table := h.ok("instance", "list-instances", "--output", "table", "--query", "instances[].{Name:name,Status:status}")
	want := "----------------------------\n" +
		"|      ListInstances       |\n" +
		"+---------+----------------+\n" +
		"|  Name   |     Status     |\n" +
		"+---------+----------------+\n" +
		"|  web-1  |  ready         |\n" +
		"|  db-1   |  provisioning  |\n" +
		"+---------+----------------+\n"
	if table != want {
		t.Errorf("table output\n got:\n%s\nwant:\n%s", table, want)
	}
}

func TestTextOutputOfAListResponse(t *testing.T) {
	h := newHarness(t)
	h.respond(200, instances)
	got := h.ok("instance", "list-instances", "--output", "text")
	want := "2\n" +
		"INSTANCES\ti-1\tu1.medium\tweb-1\tTrue\tready\n" +
		"DISKS\tsystem\t20\n" +
		"NETWORK\t203.0.113.10\tTrue\n" +
		"INSTANCES\ti-2\tm1.large\tdb-1\tFalse\tprovisioning\n" +
		"DISKS\tsystem\t50\n" +
		"DISKS\tdata\t200\n" +
		"NETWORK\tFalse\n"
	if got != want {
		t.Errorf("text output\n got: %q\nwant: %q", got, want)
	}
}

func TestCreateInstanceBuildsTheBody(t *testing.T) {
	h := newHarness(t)
	h.respond(200, `{"name":"web-1","status":"provisioning"}`)
	h.ok("instance", "create-instance",
		"--name", "web-1",
		"--instance-type", "u1.medium",
		"--image", "ubuntu-24.04",
		"--disks", "name=system,size=20", "name=data,size=100,encrypted=true",
		"--network", "publicIpv4=true,firewall={enabled=true,allowedInboundPorts=[22,443]},vpcs=[{name=main,subnets=[front,back]}]",
		"--ssh-keys", "ssh-ed25519 AAAAC3Nza me@laptop", "ssh-rsa AAAAB3Nza other",
		"--automatic-restart",
	)
	req := h.last()
	if req.Method != http.MethodPost || !strings.HasSuffix(req.Path, "/instances") {
		t.Fatalf("unexpected request %s %s", req.Method, req.Path)
	}
	if ct := req.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q", ct)
	}
	jsonEqual(t, req.Body, `{
	  "name": "web-1",
	  "instanceType": "u1.medium",
	  "image": "ubuntu-24.04",
	  "disks": [{"name": "system", "size": 20}, {"name": "data", "size": 100, "encrypted": true}],
	  "network": {
	    "publicIpv4": true,
	    "firewall": {"enabled": true, "allowedInboundPorts": [22, 443]},
	    "vpcs": [{"name": "main", "subnets": ["front", "back"]}]
	  },
	  "sshKeys": ["ssh-ed25519 AAAAC3Nza me@laptop", "ssh-rsa AAAAB3Nza other"],
	  "automaticRestart": true
	}`)
	// The body follows the order of the API model, not of the command line.
	if !strings.HasPrefix(req.Body, `{"name":"web-1","instanceType":"u1.medium","image":`) {
		t.Errorf("body order: %s", req.Body)
	}
}

func TestJSONValuesAndFiles(t *testing.T) {
	h := newHarness(t)
	userData := h.write("cloud-init.yaml", "#cloud-config\npackages: [nginx]\n")
	disks := h.write("disks.json", `[{"name": "system", "size": 40}]`)
	h.ok("instance", "create-instance", "--name", "web-2",
		"--disks", "file://"+disks,
		"--network", `{"publicIpv4": false}`,
		"--user-data", "file://"+userData,
		"--no-automatic-restart")
	jsonEqual(t, h.last().Body, `{
	  "name": "web-2",
	  "disks": [{"name": "system", "size": 40}],
	  "network": {"publicIpv4": false},
	  "userData": "#cloud-config\npackages: [nginx]\n",
	  "automaticRestart": false
	}`)
}

func TestMapOfStructuresAndDocuments(t *testing.T) {
	h := newHarness(t)
	h.ok("kubernetes", "create-cluster", "--name", "prod", "--version", "v1.31",
		"--control-plane", "preset=s1.small,replicas=3",
		"--node-groups", "workers={instanceType=u1.large,minReplicas=1,maxReplicas=5}", "gpu={instanceType=u1.xlarge,minReplicas=0,maxReplicas=2,gpus=[l40s]}",
		"--addons", `{"certManager": {"enabled": true, "configOverride": {"replicaCount": 2}}}`)
	req := h.last()
	if !strings.HasSuffix(req.Path, "/kubernetes/v1alpha1/projects/"+testProject+"/clusters") {
		t.Errorf("path = %s", req.Path)
	}
	jsonEqual(t, req.Body, `{
	  "name": "prod",
	  "version": "v1.31",
	  "controlPlane": {"preset": "s1.small", "replicas": 3},
	  "nodeGroups": {
	    "workers": {"instanceType": "u1.large", "minReplicas": 1, "maxReplicas": 5},
	    "gpu": {"instanceType": "u1.xlarge", "minReplicas": 0, "maxReplicas": 2, "gpus": ["l40s"]}
	  },
	  "addons": {"certManager": {"enabled": true, "configOverride": {"replicaCount": 2}}}
	}`)
}

func TestOperationAliasAndPathParameters(t *testing.T) {
	h := newHarness(t)
	h.ok("kubernetes", "get-kubernetes-cluster", "--name", "prod") // full name of get-cluster
	if got := h.last().Path; got != "/kubernetes/v1alpha1/projects/"+testProject+"/clusters/prod" {
		t.Errorf("path = %s", got)
	}
	h.ok("postgres", "rotate-user-password", "--cluster-name", "main", "--username", "app")
	req := h.last()
	if req.Method != http.MethodPost || req.Path != "/postgres/v1alpha1/projects/"+testProject+"/clusters/main/users/app/rotate-password" {
		t.Errorf("unexpected request %s %s", req.Method, req.Path)
	}
	h.ok("instance", "stop-instance", "--name", "web-1")
	if req := h.last(); req.Method != http.MethodPut || req.Body != "" {
		t.Errorf("stop: %s body %q", req.Method, req.Body)
	}
}

func TestQueryParametersAndCatalogs(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "HIKUBE_PROJECT_ID") // catalogs are not project scoped
	h.ok("billing", "list-instance-prices", "--currency", "CHF")
	if req := h.last(); req.Path != "/billing/v1alpha1/prices/instance" || req.Query != "currency=CHF" {
		t.Errorf("unexpected request %s?%s", req.Path, req.Query)
	}
	h.env["HIKUBE_PROJECT_ID"] = testProject
	h.ok("backup", "delete-backup", "--name", "b1", "--confirm-destructive")
	if req := h.last(); req.Method != http.MethodDelete || req.Query != "confirmDestructive=true" {
		t.Errorf("unexpected request %s ?%s", req.Method, req.Query)
	}
}

func TestUpdateSendsOnlyWhatWasGiven(t *testing.T) {
	h := newHarness(t)
	h.ok("disk", "update-disk", "--name", "data", "--size", "100")
	req := h.last()
	if req.Method != http.MethodPatch || !strings.HasSuffix(req.Path, "/disks/data") {
		t.Errorf("unexpected request %s %s", req.Method, req.Path)
	}
	jsonEqual(t, req.Body, `{"size": 100}`)
}

func TestEmptyResponsePrintsNothing(t *testing.T) {
	h := newHarness(t)
	if out := h.ok("instance", "delete-instance", "--name", "web-1"); out != "" {
		t.Errorf("output = %q", out)
	}
}

func TestCLIInputDocuments(t *testing.T) {
	h := newHarness(t)
	doc := h.write("disk.json", `{"name": "data", "size": 50, "encrypted": true}`)
	h.ok("disk", "create-disk", "--cli-input-json", "file://"+doc, "--size", "80")
	jsonEqual(t, h.last().Body, `{"name": "data", "size": 80, "encrypted": true}`)

	h.ok("disk", "create-disk", "--cli-input-yaml", "name: logs\nsize: 30\nasyncReplication: true\n")
	jsonEqual(t, h.last().Body, `{"name": "logs", "size": 30, "asyncReplication": true}`)

	_, stderr, code := h.run("disk", "create-disk", "--cli-input-json", `{"nme": "x"}`)
	if code != ExitUsage {
		t.Errorf("exit = %d", code)
	}
	mustContain(t, stderr, `Unknown parameter in --cli-input-json: "nme"`)

	// An option replaces the member of the document, whatever it holds: a
	// skeleton that still has its placeholders works with --name and --size.
	skeleton := "name: \"\"\nsize: 0\nencrypted: true\n"
	h.ok("disk", "create-disk", "--cli-input-yaml", skeleton, "--name", "data", "--size", "50", "--no-encrypted")
	jsonEqual(t, h.last().Body, `{"name": "data", "size": 50, "encrypted": false}`)

	// What no option replaces is still checked.
	sent := len(h.requests)
	_, stderr, code = h.run("disk", "create-disk", "--cli-input-yaml", skeleton, "--size", "50")
	if code != ExitUsage || len(h.requests) != sent {
		t.Errorf("exit = %d, requests sent = %d", code, len(h.requests)-sent)
	}
	mustContain(t, stderr, "Invalid length for parameter name, value: 0")
}

func TestSkeletons(t *testing.T) {
	h := newHarness(t)
	h.env = map[string]string{} // no credentials needed
	before := len(h.requests)
	out := h.ok("bucket", "create-bucket", "--generate-cli-skeleton")
	jsonEqual(t, out, `{"name": "", "locking": true, "encrypted": true}`)
	out = h.ok("bucket", "create-user", "--generate-cli-skeleton", "output")
	mustContain(t, out, `"accessKeyId": ""`)
	out = h.ok("bucket", "create-bucket", "--generate-cli-skeleton", "yaml-input")
	mustContain(t, out, "name: \"\"\nlocking: true\n")
	if len(h.requests) != before {
		t.Error("a skeleton must not call the API")
	}
}

func TestUsageErrors(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{}, "the following arguments are required: service"},
		{[]string{"instance"}, "the following arguments are required: operation"},
		{[]string{"instanc", "list-instances"}, "Did you mean:\n\n  instance"},
		{[]string{"instance", "list-instance"}, "list-instances"},
		{[]string{"instance", "get-instance"}, "the following arguments are required: --name"},
		{[]string{"instance", "get-instance", "--name", "a", "extra"}, "Unknown options: extra"},
		{[]string{"instance", "get-instance", "--nope"}, "unknown flag: --nope"},
		{[]string{"instance", "list-instances", "--output", "xml"}, "argument --output: Invalid choice"},
		{[]string{"instance", "list-instances", "--query", "instances[?"}, "Bad value for --query"},
		{[]string{"disk", "create-disk", "--name", "data", "--size", "big"}, "Error parsing parameter '--size'"},
		{[]string{"disk", "create-disk", "--encrypted", "--no-encrypted"}, "not allowed with argument --no-encrypted"},
		{[]string{"instance", "create-instance", "--network", "publicIp=true"}, `Unknown parameter in network: "publicIp", must be one of: publicIpv4, firewall, vpcs`},
		{[]string{"instance", "create-instance", "--disks", "name"}, "Expected: '=', received: 'EOF'"},
	}
	for _, c := range cases {
		_, stderr, code := h.run(c.args...)
		if code != ExitUsage {
			t.Errorf("%v: exit = %d, want %d\n%s", c.args, code, ExitUsage, stderr)
		}
		mustContain(t, stderr, c.want)
	}
	if len(h.requests) != 0 {
		t.Errorf("usage errors must not reach the API, got %d requests", len(h.requests))
	}
}

func TestParameterValidation(t *testing.T) {
	h := newHarness(t)
	_, stderr, code := h.run("disk", "create-disk", "--name", "X", "--size", "5")
	if code != ExitUsage {
		t.Fatalf("exit = %d\n%s", code, stderr)
	}
	mustContain(t, stderr, "Parameter validation failed:")
	mustContain(t, stderr, "Invalid length for parameter name, value: 1, valid min length: 3")
	mustContain(t, stderr, "Invalid value for parameter name, value: X, must match the pattern")
	mustContain(t, stderr, "Invalid value for parameter size, value: 5, valid min value: 20")
	if len(h.requests) != 0 {
		t.Fatal("an invalid request was sent")
	}

	// Validation is a client-side convenience that can be turned off.
	h.write(".hikube/config", "[default]\nparameter_validation = false\n")
	h.ok("disk", "create-disk", "--name", "X", "--size", "5")
	jsonEqual(t, h.last().Body, `{"name": "X", "size": 5}`)
}

func TestAPIErrors(t *testing.T) {
	h := newHarness(t)
	h.respond(404, `{"requestId":"req-42","code":20001,"message":"instance 'nope' not found","details":[]}`)
	stdout, stderr, code := h.run("instance", "get-instance", "--name", "nope")
	if code != ExitService || stdout != "" {
		t.Fatalf("exit = %d, stdout = %q", code, stdout)
	}
	mustContain(t, stderr, "An error occurred (20001) when calling the GetInstance operation: instance 'nope' not found")
	mustContain(t, stderr, "Request ID: req-42")

	h.respond(403, `{"requestId":"req-43","code":10002,"message":"You do not have permission to access this resource.","details":[]}`)
	_, stderr, code = h.run("instance", "list-instances")
	if code != ExitService {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "(10002)")
	mustContain(t, stderr, "hikube configure list")
	if strings.Contains(stderr, "topsecret") {
		t.Error("the API key leaked in an error message")
	}

	h.respond(502, `<html>bad gateway</html>`)
	_, stderr, code = h.run("instance", "create-instance", "--name", "web-1")
	if code != ExitService {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "An error occurred (HTTP 502) when calling the CreateInstance operation: Bad Gateway")
}

func TestRetriesHonourRetryAfter(t *testing.T) {
	h := newHarness(t)
	calls := 0
	h.handler = func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls < 3 {
			w.Header().Set("Retry-After", "5")
			reply(w, 429, `{"code":10008,"message":"Too many requests"}`)
			return
		}
		reply(w, 200, `{"totalCount":"0","instances":[]}`)
	}
	h.ok("instance", "list-instances")
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
	if len(h.sleeps) != 2 || h.sleeps[0] != 5*time.Second {
		t.Errorf("sleeps = %v", h.sleeps)
	}

	// max_attempts bounds the retries.
	calls, h.sleeps = 0, nil
	h.env["HIKUBE_MAX_ATTEMPTS"] = "2"
	h.handler = func(w http.ResponseWriter, _ *http.Request) {
		calls++
		reply(w, 503, `{"code":10004,"message":"The api-key could not be checked"}`)
	}
	_, stderr, code := h.run("instance", "list-instances")
	if code != ExitService || calls != 2 {
		t.Errorf("exit = %d, calls = %d\n%s", code, calls, stderr)
	}
}

func TestCreateIsNotRetriedOnGatewayErrors(t *testing.T) {
	h := newHarness(t)
	h.respond(504, `{}`)
	_, _, code := h.run("instance", "create-instance", "--name", "web-1")
	if code != ExitService || len(h.requests) != 1 {
		t.Errorf("exit = %d, requests = %d (a create must not be replayed)", code, len(h.requests))
	}
	h.requests = nil
	_, _, code = h.run("instance", "get-instance", "--name", "web-1")
	if code != ExitService || len(h.requests) != 3 {
		t.Errorf("exit = %d, requests = %d (a read is retried)", code, len(h.requests))
	}
}

func TestMissingConfiguration(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "HIKUBE_API_KEY")
	_, stderr, code := h.run("instance", "list-instances")
	if code != ExitConfig {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "Unable to locate credentials")

	h.env["HIKUBE_API_KEY"] = testKey
	delete(h.env, "HIKUBE_PROJECT_ID")
	_, stderr, code = h.run("instance", "list-instances")
	if code != ExitConfig {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "You must specify a project")

	_, stderr, code = h.run("instance", "list-instances", "--profile", "ghost")
	if code != ExitConfig {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "The config profile (ghost) could not be found")
	if len(h.requests) != 0 {
		t.Error("requests were sent without configuration")
	}
}

func TestProfilesAndPrecedence(t *testing.T) {
	h := newHarness(t)
	h.write(".hikube/credentials", "[default]\napi_key = sk_hk_default_x\n\n[staging]\napi_key = sk_hk_staging_y\n")
	h.write(".hikube/config", "[default]\nproject_id = default-project\noutput = text\n\n[profile staging]\nproject_id = staging-project\n")
	h.respond(200, `{"totalCount":"1","buckets":[{"name":"assets"}]}`)

	// The environment wins over the default profile.
	h.ok("bucket", "list-buckets")
	if req := h.last(); req.Header.Get("X-Hikube-Api-Key") != testKey || !strings.Contains(req.Path, testProject) {
		t.Errorf("environment not used: %s", req.Path)
	}

	// An explicit --profile wins over the environment for the key and project.
	out := h.ok("bucket", "list-buckets", "--profile", "staging")
	if req := h.last(); req.Header.Get("X-Hikube-Api-Key") != "sk_hk_staging_y" || !strings.Contains(req.Path, "/projects/staging-project/") {
		t.Errorf("profile not used: key %q path %s", req.Header.Get("X-Hikube-Api-Key"), req.Path)
	}
	if !strings.HasPrefix(out, "{") {
		t.Errorf("staging has no output setting, expected json, got %q", out)
	}

	// --project-id wins over everything; the profile supplies the output format.
	delete(h.env, "HIKUBE_API_KEY")
	delete(h.env, "HIKUBE_PROJECT_ID")
	out = h.ok("bucket", "list-buckets", "--project-id", "other")
	if req := h.last(); req.Header.Get("X-Hikube-Api-Key") != "sk_hk_default_x" || !strings.Contains(req.Path, "/projects/other/") {
		t.Errorf("unexpected request: key %q path %s", req.Header.Get("X-Hikube-Api-Key"), req.Path)
	}
	if out != "1\nBUCKETS\tassets\n" {
		t.Errorf("text output from the profile = %q", out)
	}

	h.env["HIKUBE_PROFILE"] = "staging"
	h.ok("bucket", "list-buckets")
	if req := h.last(); !strings.Contains(req.Path, "/projects/staging-project/") {
		t.Errorf("HIKUBE_PROFILE not used: %s", req.Path)
	}
}

func TestDebugRedactsTheKey(t *testing.T) {
	h := newHarness(t)
	h.respond(200, `{"totalCount":"0","instances":[]}`)
	_, stderr, code := h.run("instance", "list-instances", "--debug")
	if code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "> GET "+h.server.URL+"/instance/v1alpha1/projects/"+testProject+"/instances")
	mustContain(t, stderr, "X-Hikube-Api-Key: sk_hk_0123456789abcdef0123456789abcdef_********")
	mustContain(t, stderr, "< HTTP 200 OK")
	if strings.Contains(stderr, "topsecret") {
		t.Error("the API key leaked in the debug log")
	}
}

func TestConfigure(t *testing.T) {
	h := newHarness(t)
	h.env = map[string]string{}
	h.stdin = "sk_hk_abc_def\n" + testProject + "\ntable\n"
	out := h.ok("configure")
	mustContain(t, out, "Hikube API Key [None]: ")
	mustContain(t, out, "Default project ID [None]: ")
	if got := h.read(".hikube/credentials"); got != "[default]\napi_key = sk_hk_abc_def\n" {
		t.Errorf("credentials = %q", got)
	}
	if got := h.read(".hikube/config"); got != "[default]\nproject_id = "+testProject+"\noutput = table\n" {
		t.Errorf("config = %q", got)
	}
	if mode, err := fileMode(filepath.Join(h.home, ".hikube", "credentials")); err != nil || mode != 0o600 {
		t.Errorf("credentials mode = %v, %v", mode, err)
	}

	// Enter keeps the current values, which are shown masked.
	h.stdin = "\n\njson\n"
	out = h.ok("configure")
	mustContain(t, out, "Hikube API Key [****************_def]: ")
	if got := h.read(".hikube/config"); !strings.Contains(got, "output = json") || !strings.Contains(got, testProject) {
		t.Errorf("config = %q", got)
	}

	h.ok("configure", "set", "project_id", "p2", "--profile", "staging")
	h.ok("configure", "set", "api_key", "sk_hk_stg_zzz", "--profile", "staging")
	mustContain(t, h.read(".hikube/config"), "[profile staging]\nproject_id = p2\n")
	mustContain(t, h.read(".hikube/credentials"), "[staging]\napi_key = sk_hk_stg_zzz\n")
	if got := h.ok("configure", "get", "project_id", "--profile", "staging"); got != "p2\n" {
		t.Errorf("get = %q", got)
	}
	if got := h.ok("configure", "list-profiles"); got != "default\nstaging\n" {
		t.Errorf("list-profiles = %q", got)
	}
	if _, _, code := h.run("configure", "get", "ca_bundle"); code != 1 {
		t.Errorf("get of an unset value: exit = %d, want 1", code)
	}
	if _, stderr, code := h.run("configure", "set", "projectid", "x"); code != ExitUsage {
		t.Errorf("unknown setting: exit = %d\n%s", code, stderr)
	}

	list := h.ok("configure", "list")
	mustContain(t, list, "****************_def")
	mustContain(t, list, "shared-credentials-file")
	mustContain(t, list, filepath.FromSlash("~/.hikube/config"))
	if strings.Contains(list, "sk_hk_abc_def") {
		t.Error("configure list printed the API key")
	}
}

func TestWaiters(t *testing.T) {
	h := newHarness(t)
	statuses := []string{"provisioning", "provisioning", "ready"}
	h.handler = func(w http.ResponseWriter, _ *http.Request) {
		status := statuses[0]
		if len(statuses) > 1 {
			statuses = statuses[1:]
		}
		reply(w, 200, `{"name":"web-1","status":"`+status+`","running":false}`)
	}
	if out := h.ok("instance", "wait", "instance-ready", "--name", "web-1", "--delay", "7"); out != "" {
		t.Errorf("a waiter prints nothing, got %q", out)
	}
	if len(h.requests) != 3 || len(h.sleeps) != 2 || h.sleeps[0] != 7*time.Second {
		t.Errorf("requests = %d, sleeps = %v", len(h.requests), h.sleeps)
	}

	h.respond(200, `{"name":"web-1","status":"error","reason":"ResourceQuotaExceeded"}`)
	_, stderr, code := h.run("instance", "wait", "instance-ready", "--name", "web-1")
	if code != ExitFailure {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, `Waiter InstanceReady failed: the resource is in the "error" state: ResourceQuotaExceeded`)

	h.respond(200, `{"name":"web-1","status":"provisioning"}`)
	_, stderr, code = h.run("instance", "wait", "instance-ready", "--name", "web-1", "--max-attempts", "2")
	if code != ExitFailure {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "Max attempts exceeded (last state: provisioning)")

	// Deletion: wait until the API answers 404.
	gone := false
	h.handler = func(w http.ResponseWriter, _ *http.Request) {
		if gone {
			reply(w, 404, `{"code":30001,"message":"disk not found"}`)
			return
		}
		gone = true
		reply(w, 200, `{"name":"data","status":"ready"}`)
	}
	h.ok("disk", "wait", "disk-deleted", "--name", "data")

	// Wrapped resources and "succeeded" states.
	h.respond(200, `{"job":{"name":"j1","status":"succeeded"}}`)
	h.ok("backup", "wait", "job-succeeded", "--name", "j1")
	h.respond(200, `{"job":{"name":"j1","status":"failed","message":"Backup cancelled."}}`)
	_, stderr, code = h.run("backup", "wait", "job-succeeded", "--name", "j1")
	if code != ExitFailure {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, `"failed" state: Backup cancelled.`)

	h.respond(200, `{"name":"web-1","status":"ready","running":true}`)
	h.ok("instance", "wait", "instance-running", "--name", "web-1")
}

const serverKubeconfig = `apiVersion: v1
kind: Config
clusters:
- cluster:
    certificate-authority-data: Q0FEQVRB
    server: https://prod.example.hikube.cloud:6443
  name: kubernetes-prod
contexts:
- context:
    cluster: kubernetes-prod
    user: kubernetes-super-admin
  name: kubernetes-super-admin@kubernetes-prod
current-context: kubernetes-super-admin@kubernetes-prod
users:
- name: kubernetes-super-admin
  user:
    client-certificate-data: Q0VSVA==
    client-key-data: S0VZ
`

func TestUpdateKubeconfig(t *testing.T) {
	h := newHarness(t)
	body, _ := json.Marshal(map[string]string{"kubeconfig": serverKubeconfig})
	h.respond(200, string(body))

	existing := `# my clusters
apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://work.example.com
  name: work
contexts:
- context:
    cluster: work
    user: work-admin
  name: work
current-context: work
users:
- name: work-admin
  user:
    token: keep-me
`
	target := h.write(".kube/config", existing)
	out := h.ok("kubernetes", "update-kubeconfig", "--name", "prod", "--keep-current-context")
	if want := "Added new context hikube-prod to " + target + "\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
	if got := h.last().Path; got != "/kubernetes/v1alpha1/projects/"+testProject+"/clusters/prod/kubeconfig" {
		t.Errorf("path = %s", got)
	}
	merged := h.read(".kube/config")
	entry := "hikube_" + testProject + "_prod"
	for _, want := range []string{
		"# my clusters", "token: keep-me", "current-context: work",
		"server: https://prod.example.hikube.cloud:6443",
		"name: " + entry, "cluster: " + entry, "user: " + entry, "name: hikube-prod",
		"client-key-data: S0VZ",
	} {
		mustContain(t, merged, want)
	}
	if strings.Contains(merged, "kubernetes-super-admin") {
		t.Error("the generic user name of the server kubeconfig must be replaced")
	}

	// Running it again updates in place and, by default, switches context.
	out = h.ok("kubernetes", "update-kubeconfig", "--name", "prod")
	mustContain(t, out, "Updated context hikube-prod in ")
	again := h.read(".kube/config")
	mustContain(t, again, "current-context: hikube-prod")
	if strings.Count(again, "name: "+entry) != 2 { // one cluster entry, one user entry
		t.Errorf("entries were duplicated:\n%s", again)
	}

	// --kubeconfig creates a new private file; --alias names the context.
	other := filepath.Join(h.home, "new", "kubeconfig")
	h.ok("kubernetes", "update-kubeconfig", "--name", "prod", "--kubeconfig", other, "--alias", "p")
	data, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, string(data), "current-context: p")
	if mode, err := fileMode(other); err != nil || mode != 0o600 {
		t.Errorf("mode = %v, %v", mode, err)
	}

	// --dry-run writes nothing.
	before := h.read(".kube/config")
	out = h.ok("kubernetes", "update-kubeconfig", "--name", "prod", "--dry-run", "--alias", "x")
	mustContain(t, out, "current-context: x")
	if h.read(".kube/config") != before {
		t.Error("--dry-run modified the kubeconfig")
	}

	// A file that is not YAML is never overwritten.
	h.write(".kube/config", "{not yaml: [")
	_, stderr, code := h.run("kubernetes", "update-kubeconfig", "--name", "prod")
	if code != ExitFailure {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "refusing to modify it")
	if h.read(".kube/config") != "{not yaml: [" {
		t.Error("an invalid kubeconfig was overwritten")
	}
}

func TestAWSProfileExport(t *testing.T) {
	h := newHarness(t)
	h.write(".aws/credentials", "[default]\naws_access_key_id = AKIAWORK\naws_secret_access_key = worksecret\n")
	h.write(".aws/config", "[default]\nregion = eu-west-3\n")
	h.respond(200, `{"username":"app","bucketName":"bucket-1234","endpoint":"prod.s3.hikube.cloud","secrets":{"accessKeyId":"AK1","accessSecretKey":"SK1"}}`)

	stdout, stderr, code := h.run("bucket", "create-user", "--bucket-name", "assets", "--username", "app",
		"--config", "readonly=true", "--aws-profile", "hikube-assets")
	if code != ExitOK {
		t.Fatalf("exit = %d\n%s", code, stderr)
	}
	jsonEqual(t, h.last().Body, `{"username": "app", "config": {"readonly": true}}`)
	mustContain(t, stdout, `"accessSecretKey": "SK1"`) // the response is still printed
	mustContain(t, stderr, "aws s3 ls s3://bucket-1234/ --profile hikube-assets")
	credentials := h.read(".aws/credentials")
	mustContain(t, credentials, "[default]\naws_access_key_id = AKIAWORK\naws_secret_access_key = worksecret\n")
	mustContain(t, credentials, "[hikube-assets]\naws_access_key_id = AK1\naws_secret_access_key = SK1\n")
	mustContain(t, h.read(".aws/config"), "[profile hikube-assets]\nendpoint_url = https://prod.s3.hikube.cloud\n")
	mustContain(t, h.read(".aws/config"), "[default]\nregion = eu-west-3\n")

	// Rotation returns the keys only: the endpoint is read from the bucket.
	h.handler = func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			reply(w, 200, `{"username":"app","secrets":{"accessKeyId":"AK2","accessSecretKey":"SK2"}}`)
			return
		}
		reply(w, 200, `{"name":"assets","bucketName":"bucket-1234","endpoint":"prod.s3.hikube.cloud","status":"ready"}`)
	}
	h.ok("bucket", "rotate-user-credentials", "--bucket-name", "assets", "--username", "app", "--aws-profile", "hikube-assets")
	if got := h.last(); got.Method != http.MethodGet || !strings.HasSuffix(got.Path, "/buckets/assets") {
		t.Errorf("expected a bucket read, got %s %s", got.Method, got.Path)
	}
	credentials = h.read(".aws/credentials")
	mustContain(t, credentials, "[hikube-assets]\naws_access_key_id = AK2\naws_secret_access_key = SK2\n")
	if strings.Contains(credentials, "AK1") {
		t.Error("the rotated key was not replaced")
	}

	// A profile that belongs to something else is never taken over.
	stdout, stderr, code = h.run("bucket", "rotate-user-credentials", "--bucket-name", "assets", "--username", "app", "--aws-profile", "default")
	if code != ExitFailure {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stdout, `"accessKeyId": "AK2"`)
	mustContain(t, stderr, `AWS profile "default" already exists`)
	mustContain(t, h.read(".aws/credentials"), "aws_access_key_id = AKIAWORK")
}

func TestHelpPages(t *testing.T) {
	h := newHarness(t)
	h.env = map[string]string{}
	root := h.ok("help")
	for _, want := range []string{"AVAILABLE SERVICES", "o kubernetes", "GLOBAL OPTIONS", "--endpoint-url (string)", "o configure"} {
		mustContain(t, root, want)
	}
	service := h.ok("postgres", "help")
	for _, want := range []string{"AVAILABLE COMMANDS", "o create-cluster", "o rotate-user-password", "o wait"} {
		mustContain(t, service, want)
	}
	op := h.ok("instance", "create-instance", "help")
	for _, want := range []string{
		"NAME\n       create-instance -",
		"API call: POST /instance/v1alpha1/projects/{projectId}/instances",
		"[--automatic-restart | --no-automatic-restart]",
		"--disks (list)",
		"Shorthand Syntax:",
		"name=string,size=long,encrypted=boolean",
		"JSON Syntax:",
		"OUTPUT",
		"status -> (string)",
	} {
		mustContain(t, op, want)
	}
	if same := h.ok("instance", "create-instance", "--help"); same != op {
		t.Error("--help and help differ")
	}
	if same := h.ok("help", "instance", "create-instance"); same != op {
		t.Error("`help <service> <operation>` and `<service> <operation> help` differ")
	}
	mustContain(t, h.ok("kubernetes", "get-cluster", "help"), "--name <value>\n")
	mustContain(t, h.ok("instance", "wait", "help"), "o instance-ready")
	mustContain(t, h.ok("configure", "help"), "o list-profiles")
	if len(h.requests) != 0 {
		t.Error("help must not call the API")
	}
}

func TestVersion(t *testing.T) {
	h := newHarness(t)
	out := h.ok("--version")
	if !strings.HasPrefix(out, "hikube-cli/") || !strings.Contains(out, " api/") {
		t.Errorf("version = %q", out)
	}
}
