package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
	"github.com/piellick/hikube-cli/internal/params"
)

// modelAPI is a fake Hikube API that answers any request with the response
// the API model declares for the matching operation, filled with sample
// values. It remembers what was stopped and what was deleted, so that the
// waiters see the resources change state.
type modelAPI struct {
	model *apimodel.Model

	mu       sync.Mutex
	requests []recorded
	stopped  map[string]bool
	deleted  map[string]bool
}

func newModelAPI(t *testing.T) *modelAPI {
	t.Helper()
	model, err := apimodel.Load()
	if err != nil {
		t.Fatal(err)
	}
	return &modelAPI{model: model, stopped: map[string]bool{}, deleted: map[string]bool{}}
}

func (f *modelAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, recorded{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: string(body),
	})

	op, vars := f.match(r.Method, r.URL.Path)
	if op == nil {
		reply(w, http.StatusNotImplemented, `{"code":12,"message":"the API model has no such operation"}`)
		return
	}
	resource := r.URL.Path
	switch {
	case r.Method == http.MethodDelete:
		f.deleted[resource] = true
	case strings.HasSuffix(resource, "/stop"):
		resource = strings.TrimSuffix(resource, "/stop")
		f.stopped[resource] = true
	case strings.HasSuffix(resource, "/start"):
		resource = strings.TrimSuffix(resource, "/start")
		delete(f.stopped, resource)
	case r.Method == http.MethodGet && f.deleted[resource]:
		reply(w, http.StatusNotFound, `{"code":5,"message":"not found"}`)
		return
	}
	if op.Output == nil {
		reply(w, http.StatusOK, `{}`)
		return
	}

	name := vars["name"]
	if name == "" {
		var sent struct{ Name string }
		_ = json.Unmarshal(body, &sent)
		name = sent.Name
	}
	if name == "" {
		name = "demo"
	}
	doc := sampleValues(params.Skeleton(op.Output), "", name, !f.stopped[resource])
	out, err := ojson.Marshal(doc, "")
	if err != nil {
		reply(w, http.StatusInternalServerError, `{"code":13,"message":"cannot encode the sample response"}`)
		return
	}
	reply(w, http.StatusOK, string(out))
}

// match finds the operation served at a path, preferring the path template
// with the fewest variables.
func (f *modelAPI) match(method, path string) (*apimodel.Operation, map[string]string) {
	got := strings.Split(strings.Trim(path, "/"), "/")
	var (
		best     *apimodel.Operation
		bestVars map[string]string
	)
	for _, svc := range f.model.Services {
	operations:
		for _, op := range svc.Operations {
			want := strings.Split(strings.Trim(op.Path, "/"), "/")
			if op.Method != method || len(want) != len(got) {
				continue
			}
			vars := map[string]string{}
			for i, segment := range want {
				switch {
				case strings.HasPrefix(segment, "{"):
					vars[strings.Trim(segment, "{}")] = got[i]
				case segment != got[i]:
					continue operations
				}
			}
			if best == nil || len(vars) < len(bestVars) {
				best, bestVars = op, vars
			}
		}
	}
	return best, bestVars
}

// sampleValues fills a response skeleton: no member is left empty, so that a
// --query naming a member the response does not have shows up as "None".
func sampleValues(v any, key, name string, running bool) any {
	switch x := v.(type) {
	case *ojson.Map:
		for _, k := range x.Keys() {
			member, _ := x.Get(k)
			x.Set(k, sampleValues(member, k, name, running))
		}
	case []any:
		for i := range x {
			x[i] = sampleValues(x[i], key, name, running)
		}
	case string:
		switch {
		case key == "status":
			return "ready"
		case key == "name":
			return name
		case key == "kubeconfig":
			return serverKubeconfig
		case key == "nextPageToken":
			return "" // a complete list, as the API returns without paging options
		case x == "":
			return "sample-" + key
		}
	case bool:
		if key == "running" {
			return running
		}
	}
	return v
}

// calls returns the requests received since the given position, as
// "METHOD path" lines with the project prefix shortened.
func (f *modelAPI) calls(from int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests[from:] {
		out = append(out, r.Method+" "+strings.Replace(r.Path, "/projects/"+testProject, "/projects/P", 1))
	}
	return out
}

func (f *modelAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// all returns a copy of the requests received so far.
func (f *modelAPI) all() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.requests...)
}

// created returns the body of the first request with a body sent since the
// given position.
func (f *modelAPI) created(t *testing.T, from int) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests[from:] {
		if r.Body != "" {
			return r.Body
		}
	}
	t.Fatal("no request with a body was sent")
	return ""
}

// findJust returns the path of a just recent enough for the example. Without
// one the test is skipped, or fails when HIKUBE_TEST_REQUIRE_JUST is set, as
// the CI does so that the example is never left unchecked.
func findJust(t *testing.T) string {
	t.Helper()
	missing := t.Skipf
	if os.Getenv("HIKUBE_TEST_REQUIRE_JUST") != "" {
		missing = t.Fatalf
	}
	if runtime.GOOS == "windows" {
		missing("the example justfile runs its recipes with bash")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		missing("bash is not installed")
	}
	just, err := exec.LookPath("just")
	if err != nil {
		missing("just is not installed")
	}
	out, err := exec.Command(just, "--version").Output()
	if err != nil {
		missing("just --version: %v", err)
	}
	if !versionAtLeast(string(out), 1, 27) {
		missing("the example justfile needs just 1.27 or later, found %q", strings.TrimSpace(string(out)))
	}
	return just
}

// versionAtLeast reports whether the first "major.minor" found in the text is
// at least the given version.
func versionAtLeast(text string, major, minor int) bool {
	m := regexp.MustCompile(`(\d+)\.(\d+)`).FindStringSubmatch(text)
	if m == nil {
		return false
	}
	gotMajor, _ := strconv.Atoi(m[1])
	gotMinor, _ := strconv.Atoi(m[2])
	return gotMajor > major || (gotMajor == major && gotMinor >= minor)
}

// TestExampleJustfile runs every recipe of examples/justfile with the real
// just, bash and hikube binary against a fake API built from the API model:
// the example cannot drift from the commands, options and response members
// it relies on. kubectl, the AWS CLI and fzf are replaced by stubs.
func TestExampleJustfile(t *testing.T) {
	just := findJust(t)

	work := t.TempDir()
	home := filepath.Join(work, "home")
	project := filepath.Join(work, "project") // where the justfile lives
	elsewhere := filepath.Join(work, "specs") // where just is run from
	tools := filepath.Join(work, "tools")
	put := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}

	example, err := os.ReadFile(filepath.Join("..", "..", "examples", "justfile"))
	if err != nil {
		t.Fatal(err)
	}
	justfile := filepath.Join(project, "justfile")
	put(justfile, string(example), 0o600)
	// The padding and the comment of a real key: neither "=" nor the spaces
	// may be read as option syntax.
	const sshKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGV4YW1wbGU= demo@example.com"
	put(filepath.Join(home, ".ssh", "id_ed25519.pub"), sshKey+"\n", 0o600)
	put(filepath.Join(tools, "kubectl"), "#!/bin/sh\necho \"kubectl $*\"\n", 0o700)
	put(filepath.Join(tools, "aws"), "#!/bin/sh\necho \"aws $*\"\n", 0o700)
	put(filepath.Join(tools, "fzf"), "#!/bin/sh\nhead -n 1\n", 0o700)
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(tools, "hikube")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/hikube").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	api := newModelAPI(t)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)

	// Nothing of the developer's environment gets in: no profile, no key, and
	// a home directory of its own for ~/.hikube, ~/.aws and the kubeconfig.
	kubeconfig := filepath.Join(home, ".kube", "config")
	env := []string{
		"PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + home,
		"KUBECONFIG=" + kubeconfig,
	}
	for _, setting := range [][2]string{{"api_key", testKey}, {"project_id", testProject}, {"endpoint_url", server.URL}} {
		cmd := exec.Command(bin, "configure", "set", setting[0], setting[1], "--profile", "demo")
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("hikube configure set %s: %v\n%s", setting[0], err, out)
		}
	}

	// run runs one recipe and returns what it printed and its exit status.
	run := func(args ...string) (stdout, stderr string, err error) {
		cmd := exec.Command(just, append([]string{"--justfile", justfile, "--yes", "hikube=" + bin}, args...)...)
		cmd.Dir = elsewhere
		cmd.Env = env
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err = cmd.Run()
		return out.String(), errOut.String(), err
	}

	// The active profile is "default" until one is chosen, and it has no key.
	if _, stderr, err := run("instance-list"); err == nil || !strings.Contains(stderr, "hikube configure") {
		t.Errorf("instance-list without a configured profile: err = %v, stderr = %s", err, stderr)
	}
	if _, _, err := run("profile-set", "nope"); err == nil {
		t.Error("profile-set accepted a profile that does not exist")
	}
	if n := api.count(); n != 0 {
		t.Fatalf("%d requests were sent before a profile was chosen", n)
	}

	// The template recipe prints the document of an operation, to fill in.
	stdout, stderr, err := run("template", "kubernetes", "create-cluster")
	if err != nil {
		t.Fatalf("just template kubernetes create-cluster: %v\n%s", err, stderr)
	}
	for _, want := range []string{"name:", "version:", "nodeGroups:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("just template kubernetes create-cluster: no %q in\n%s", want, stdout)
		}
	}

	// Documents for the recipes that read one. They are found from the
	// directory just is run from, not from the directory of the justfile.
	put(filepath.Join(elsewhere, "cluster.yaml"), `version: v1.31
controlPlane:
  replicas: 3
nodeGroups:
  workers:
    instanceType: u1.large
    storage: 50
    minReplicas: 2
    maxReplicas: 5
`, 0o600)
	put(filepath.Join(elsewhere, "postgres.yaml"), "name: \"\" # replaced by the recipe\nversion: v16\nreplicas: 2\nsize: 20\n", 0o600)
	put(filepath.Join(elsewhere, "disk.yaml"), "name: data\nsize: 50\nencrypted: true\n", 0o600)

	const (
		instances = "/instance/v1alpha1/projects/P/instances"
		clusters  = "/kubernetes/v1alpha1/projects/P/clusters"
		buckets   = "/bucket/v1alpha1/projects/P/buckets"
		postgres  = "/postgres/v1alpha1/projects/P/clusters"
	)
	steps := []struct {
		recipe []string
		calls  []string // requests the recipe must send, in order
		output []string // texts the recipe must print
		body   string   // JSON body of the request that creates something
	}{
		{recipe: nil, output: []string{"instance-create", "cluster-kubeconfig"}},
		{recipe: []string{"profile-set", "demo"}, output: []string{"Active profile: demo"}},
		{recipe: []string{"profile-current"}, output: []string{"Active profile: demo", testProject, server.URL}},
		{recipe: []string{"profile-list"}, output: []string{"demo"}},
		{recipe: []string{"profile-switch"}, output: []string{"Active profile: demo"}},

		{recipe: []string{"instance-types"}, calls: []string{"GET /instance/v1alpha1/instance-types"}, output: []string{"vCPU"}},
		{recipe: []string{"images"}, calls: []string{"GET /instance/v1alpha1/cloud-images"}, output: []string{"sample-versions"}},
		{recipe: []string{"gpus"}, calls: []string{"GET /gpu/v1alpha1/gpus"}, output: []string{"sample-displayName"}},
		{recipe: []string{"kubernetes-versions"}, calls: []string{"GET /kubernetes/v1alpha1/versions"}, output: []string{"sample-versions"}},
		{recipe: []string{"prices"}, calls: []string{"GET /billing/v1alpha1/prices/instance"}, output: []string{"priceHourly"}},
		{recipe: []string{"prices", "gpu"}, calls: []string{"GET /billing/v1alpha1/prices/gpu"}},
		{recipe: []string{"prices", "block-storage"}, calls: []string{"GET /billing/v1alpha1/prices/block-storage"}},
		{recipe: []string{"prices", "object-storage"}, calls: []string{"GET /billing/v1alpha1/prices/object-storage"}},
		{recipe: []string{"prices", "kubernetes"}, calls: []string{"GET /billing/v1alpha1/prices/kubernetes"}},
		{recipe: []string{"prices", "database"}, calls: []string{"GET /billing/v1alpha1/prices/database"}},
		{recipe: []string{"prices", "network"}, calls: []string{"GET /billing/v1alpha1/prices/network"}},
		{recipe: []string{"prices", "licenses"}, calls: []string{"GET /billing/v1alpha1/prices/licenses"}},

		{recipe: []string{"instance-list"}, calls: []string{"GET " + instances}, output: []string{"sample-instanceType"}},
		{recipe: []string{"instance-get", "web-1"}, calls: []string{"GET " + instances + "/web-1"}, output: []string{"name: web-1"}},
		{
			recipe: []string{"instance-create", "web-1"},
			calls:  []string{"POST " + instances, "GET " + instances + "/web-1"},
			output: []string{"Instance web-1 is ready."},
			body: `{
				"name": "web-1", "instanceType": "u1.medium", "image": "ubuntu-24.04",
				"disks": [{"name": "web-1-system", "size": 20}],
				"network": {"publicIpv4": true, "firewall": {"enabled": true, "allowedInboundPorts": [22]}},
				"sshKeys": ["` + sshKey + `"]
			}`,
		},
		{
			recipe: []string{"instance-stop", "web-1"},
			calls:  []string{"PUT " + instances + "/web-1/stop", "GET " + instances + "/web-1"},
			output: []string{"Instance web-1 is stopped."},
		},
		{
			recipe: []string{"instance-start", "web-1"},
			calls:  []string{"PUT " + instances + "/web-1/start", "GET " + instances + "/web-1"},
			output: []string{"Instance web-1 is running."},
		},
		{
			recipe: []string{"instance-delete", "web-1"},
			calls:  []string{"DELETE " + instances + "/web-1", "GET " + instances + "/web-1"},
			output: []string{"Instance web-1 is deleted."},
		},

		{recipe: []string{"cluster-list"}, calls: []string{"GET " + clusters}, output: []string{"sample-host"}},
		{recipe: []string{"cluster-get", "prod"}, calls: []string{"GET " + clusters + "/prod"}, output: []string{"name: prod"}},
		{
			recipe: []string{"cluster-create", "prod", "cluster.yaml"},
			calls:  []string{"POST " + clusters, "GET " + clusters + "/prod"},
			output: []string{"Cluster prod is ready."},
			body: `{
				"name": "prod", "version": "v1.31", "controlPlane": {"replicas": 3},
				"nodeGroups": {"workers": {"instanceType": "u1.large", "storage": 50, "minReplicas": 2, "maxReplicas": 5}}
			}`,
		},
		{
			recipe: []string{"cluster-kubeconfig", "prod"},
			calls:  []string{"GET " + clusters + "/prod/kubeconfig"},
			output: []string{"Added new context hikube-prod", "kubectl --context hikube-prod get nodes"},
		},
		{
			recipe: []string{"cluster-kubeconfig-all"},
			calls:  []string{"GET " + clusters, "GET " + clusters + "/demo/kubeconfig"},
			output: []string{"Added new context hikube-demo"},
		},
		{
			recipe: []string{"cluster-delete", "prod"},
			calls:  []string{"DELETE " + clusters + "/prod", "GET " + clusters + "/prod"},
			output: []string{"Cluster prod is deleted."},
		},

		{recipe: []string{"bucket-list"}, calls: []string{"GET " + buckets}, output: []string{"sample-bucketName"}},
		{
			recipe: []string{"bucket-create", "assets"},
			calls:  []string{"POST " + buckets, "GET " + buckets + "/assets", "GET " + buckets + "/assets"},
			output: []string{"sample-bucketName", "Bucket assets is ready."},
			body:   `{"name": "assets"}`,
		},
		{
			recipe: []string{"bucket-user-create", "assets", "ci", "hikube-ci"},
			calls:  []string{"POST " + buckets + "/assets/users"},
			output: []string{`Saved the S3 credentials in the AWS CLI profile "hikube-ci"`},
			body:   `{"username": "ci"}`,
		},
		{recipe: []string{"s3-ls", "bucket-1234", "hikube-ci"}, output: []string{"aws s3 ls s3://bucket-1234 --profile hikube-ci"}},

		{recipe: []string{"postgres-list"}, calls: []string{"GET " + postgres}, output: []string{"sample-version"}},
		{
			recipe: []string{"postgres-create", "orders", "postgres.yaml"},
			calls:  []string{"POST " + postgres, "GET " + postgres + "/orders"},
			output: []string{"PostgreSQL cluster orders is ready."},
			body:   `{"name": "orders", "version": "v16", "replicas": 2, "size": 20}`,
		},
		{
			recipe: []string{"postgres-user-create", "orders", "app"},
			calls:  []string{"POST " + postgres + "/orders/users"},
			output: []string{"sample-password"},
			body:   `{"username": "app"}`,
		},
		{
			recipe: []string{"postgres-password-rotate", "orders", "app"},
			calls:  []string{"POST " + postgres + "/orders/users/app/rotate-password"},
			output: []string{"sample-password"},
		},

		{
			recipe: []string{"apply", "disk", "create-disk", "disk.yaml"},
			calls:  []string{"POST /disk/v1alpha1/projects/P/disks"},
			body:   `{"name": "data", "size": 50, "encrypted": true}`,
		},
		{
			recipe: []string{"inventory"},
			calls: []string{
				"GET " + instances,
				"GET /disk/v1alpha1/projects/P/disks",
				"GET /network/v1alpha1/projects/P/vpcs",
				"GET " + buckets,
				"GET " + clusters,
				"GET " + postgres,
				"GET /mariadb/v1alpha1/projects/P/clusters",
				"GET /mongodb/v1alpha1/projects/P/clusters",
				"GET /redis/v1alpha1/projects/P/clusters",
				"GET /rabbitmq/v1alpha1/projects/P/clusters",
			},
			output: []string{"== RabbitMQ clusters\ndemo\tready"},
		},
	}

	for _, step := range steps {
		label := "just " + strings.Join(step.recipe, " ")
		before := api.count()
		stdout, stderr, err := run(step.recipe...)
		printed := stdout + stderr
		if err != nil {
			t.Fatalf("%s: %v\n%s", label, err, printed)
		}
		if got := api.calls(before); strings.Join(got, "\n") != strings.Join(step.calls, "\n") {
			t.Errorf("%s sent\n  %s\nwant\n  %s", label, strings.Join(got, "\n  "), strings.Join(step.calls, "\n  "))
		}
		for _, want := range step.output {
			if !strings.Contains(printed, want) {
				t.Errorf("%s: output does not contain %q:\n%s", label, want, printed)
			}
		}
		// A --query naming a member the response does not have prints None.
		if len(step.calls) > 0 && (strings.Contains(stdout, "None") || strings.Contains(stdout, "(failed)")) {
			t.Errorf("%s: a value is missing from the output:\n%s", label, stdout)
		}
		if step.body != "" {
			jsonEqual(t, api.created(t, before), step.body)
		}
	}

	// No recipe of the example is left out of this test.
	tested := map[string]bool{"default": true, "template": true}
	for _, step := range steps {
		if len(step.recipe) > 0 {
			tested[step.recipe[0]] = true
		}
	}
	summary := exec.Command(just, "--justfile", justfile, "--summary")
	summary.Env = env
	names, err := summary.Output()
	if err != nil {
		t.Fatalf("just --summary: %v", err)
	}
	if len(strings.Fields(string(names))) < len(tested) {
		t.Errorf("just --summary lists fewer recipes than this test runs: %s", names)
	}
	for _, name := range strings.Fields(string(names)) {
		if !tested[name] {
			t.Errorf("the recipe %q of examples/justfile is not run by this test", name)
		}
	}

	// Every request went out with the key of the chosen profile.
	for _, r := range api.all() {
		if got := r.Header.Get("X-Hikube-Api-Key"); got != testKey {
			t.Fatalf("%s %s: X-Hikube-Api-Key = %q", r.Method, r.Path, got)
		}
	}

	// What the recipes leave behind: the chosen profile next to the justfile,
	// both clusters in the kubeconfig and the bucket user in the AWS CLI files.
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := read(filepath.Join(project, ".hikube_profile")); got != "demo\n" {
		t.Errorf(".hikube_profile = %q", got)
	}
	for _, want := range []string{"name: hikube-prod", "name: hikube-demo", "current-context: hikube-prod"} {
		mustContain(t, read(kubeconfig), want)
	}
	mustContain(t, read(filepath.Join(home, ".aws", "config")), "[profile hikube-ci]")
	mustContain(t, read(filepath.Join(home, ".aws", "credentials")), "[hikube-ci]")
}

// TestExampleDevbox checks examples/devbox.json without Devbox: the tools of
// the justfile are there at pinned versions, and the shell hook builds the
// pinned CLI once per version. The hook is run the way Devbox wires it, one
// line per entry, sourced under `set -e`, with a fake go command.
func TestExampleDevbox(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "devbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	var box struct {
		Packages []string
		Env      map[string]string
		Shell    struct {
			InitHook []string `json:"init_hook"`
			Scripts  map[string][]string
		}
	}
	if err := json.Unmarshal(data, &box); err != nil {
		t.Fatalf("examples/devbox.json: %v", err)
	}

	versions := map[string]string{}
	for _, p := range box.Packages {
		name, version, _ := strings.Cut(p, "@")
		if version == "" || version == "latest" {
			t.Errorf("the package %q is not pinned to a version", p)
		}
		versions[name] = version
	}
	for _, tool := range []string{"go", "just", "fzf", "kubectl", "awscli2"} {
		if versions[tool] == "" {
			t.Errorf("the package %q, which the justfile or the hook needs, is missing", tool)
		}
	}
	if !versionAtLeast(versions["just"], 1, 27) {
		t.Errorf("just@%s is older than what examples/justfile needs (1.27)", versions["just"])
	}

	// The hook installs this very module.
	module := strings.TrimSuffix(reflect.TypeOf(App{}).PkgPath(), "/internal/cli")
	pkg := box.Env["HIKUBE_CLI_PACKAGE"]
	if pkg != module+"/cmd/hikube" {
		t.Errorf("HIKUBE_CLI_PACKAGE = %q, want %q", pkg, module+"/cmd/hikube")
	}
	if v := box.Env["HIKUBE_CLI_VERSION"]; !regexp.MustCompile(`^(v\d+\.\d+\.\d+|[0-9a-f]{40})$`).MatchString(v) {
		t.Errorf("HIKUBE_CLI_VERSION = %q, want a release tag or a full commit", v)
	}
	if len(box.Shell.Scripts["hikube-install"]) == 0 {
		t.Error("the hikube-install script is missing")
	}

	sh, err := exec.LookPath("sh")
	if runtime.GOOS == "windows" || err != nil {
		t.Skip("the shell hook needs a POSIX shell")
	}
	root := t.TempDir()
	project := filepath.Join(root, "project")
	tools := filepath.Join(root, "tools")
	calls := filepath.Join(root, "go-calls")
	hooks := filepath.Join(root, "hooks.sh")
	for _, dir := range []string{project, tools} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fakeGo := `#!/bin/sh
echo "$* GOBIN=$GOBIN" >> "$GO_CALLS"
[ -z "$GO_FAILS" ] || exit 1
mkdir -p "$GOBIN" && printf '#!/bin/sh\necho hikube-cli/test\n' > "$GOBIN/hikube" && chmod +x "$GOBIN/hikube"
`
	if err := os.WriteFile(filepath.Join(tools, "go"), []byte(fakeGo), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooks, []byte(strings.Join(box.Shell.InitHook, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// enter does what `devbox run` does before a script, then shows the result.
	enter := func(version string, extra ...string) string {
		t.Helper()
		cmd := exec.Command(sh, "-c", `set -e; . "$1"; echo "profile=$HIKUBE_PROFILE"; command -v hikube || true`, "sh", hooks)
		cmd.Env = append([]string{
			"PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH"),
			"HOME=" + root,
			"DEVBOX_PROJECT_ROOT=" + project,
			"GO_CALLS=" + calls,
			"HIKUBE_CLI_PACKAGE=" + pkg,
			"HIKUBE_CLI_VERSION=" + version,
		}, extra...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("the shell hook failed with HIKUBE_CLI_VERSION=%s: %v\n%s", version, err, out)
		}
		return string(out)
	}
	read := func(path string) string {
		t.Helper()
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	bin := filepath.Join(project, ".local", "bin")
	stamp := filepath.Join(project, ".local", "hikube.version")
	install := func(version string) string { return "install " + pkg + "@" + version + " GOBIN=" + bin + "\n" }

	// First entry: the CLI is built into the project and found first on PATH.
	out := enter("v1.0.0")
	mustContain(t, out, filepath.Join(bin, "hikube"))
	mustContain(t, out, "profile=default")
	if strings.Contains(out, "First-run setup") {
		t.Errorf("the banner must not be printed outside an interactive shell:\n%s", out)
	}
	if got := read(calls); got != install("v1.0.0") {
		t.Errorf("go was called with\n%swant\n%s", got, install("v1.0.0"))
	}

	// Second entry: nothing to build. A new version: built again. The active
	// profile is the one the justfile wrote.
	enter("v1.0.0")
	if err := os.WriteFile(filepath.Join(project, ".hikube_profile"), []byte("staging\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustContain(t, enter("v1.0.1"), "profile=staging")
	if got, want := read(calls), install("v1.0.0")+install("v1.0.1"); got != want {
		t.Errorf("go was called with\n%swant\n%s", got, want)
	}

	// A failed build leaves a usable shell, says what to do, and is tried
	// again at the next entry.
	mustContain(t, enter("v1.0.2", "GO_FAILS=1"), "devbox run hikube-install")
	if got := read(stamp); got != "v1.0.1\n" {
		t.Errorf("after a failed build the installed version is recorded as %q", got)
	}
	enter("v1.0.2")
	if got := read(stamp); got != "v1.0.2\n" {
		t.Errorf("the installed version is recorded as %q", got)
	}
}
