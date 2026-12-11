package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const sample = `# managed by hand
[default]
project_id = aaa
output=json   
; a comment
s3 =
    addressing_style = path

[profile staging]
project_id = bbb
unknown_setting = kept

[profile staging]
output = table
`

func TestFileGet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	writeFile(t, path, strings.ReplaceAll(sample, "\n", "\r\n"))
	f, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Exists() {
		t.Error("the file exists")
	}
	if got := f.Sections(); !reflect.DeepEqual(got, []string{"default", "profile staging"}) {
		t.Errorf("sections = %v", got)
	}
	for _, c := range []struct{ section, key, want string }{
		{"default", "project_id", "aaa"},
		{"default", "output", "json"},
		{"default", "s3", ""},
		{"profile staging", "project_id", "bbb"},
		{"profile staging", "output", "table"}, // a repeated section is merged
	} {
		if got, ok := f.Get(c.section, c.key); !ok || got != c.want {
			t.Errorf("Get(%s, %s) = %q, %v; want %q", c.section, c.key, got, ok, c.want)
		}
	}
	// Indented lines belong to the setting above them.
	if _, ok := f.Get("default", "addressing_style"); ok {
		t.Error("a nested setting was read as a top-level one")
	}
	if _, ok := f.Get("default", "missing"); ok {
		t.Error("a missing key was found")
	}
}

func TestFileSetPreservesTheRest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	writeFile(t, path, sample)
	f, _ := LoadFile(path)
	f.Set("default", "project_id", "zzz")         // replace in place
	f.Set("default", "endpoint_url", "https://x") // append to the section
	f.Set("default", "s3", "none")                // replaces the nested block too
	f.Set("profile new", "output", "yaml")        // new section
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	want := `# managed by hand
[default]
project_id = zzz
output=json   
; a comment
s3 = none
endpoint_url = https://x

[profile staging]
project_id = bbb
unknown_setting = kept

[profile staging]
output = table

[profile new]
output = yaml
`
	if got := readFile(t, path); got != want {
		t.Errorf("file after Set:\n%s\nwant:\n%s", got, want)
	}
}

func TestFileSaveCreatesPrivateFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "credentials")
	f, err := LoadFile(path)
	if err != nil || f.Exists() {
		t.Fatalf("LoadFile of a missing file: %v, exists=%v", err, f.Exists())
	}
	f.Set("default", "api_key", "sk_hk_a_b\n") // a pasted newline must not break the file
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "[default]\napi_key = sk_hk_a_b\n" {
		t.Errorf("content = %q", got)
	}
	if runtime.GOOS == "windows" {
		return // no permission bits, and symlinks need a privilege
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Dir(path)); st.Mode().Perm() != 0o700 {
		t.Errorf("directory mode = %v", st.Mode().Perm())
	}

	// An existing file keeps its mode, and a symlink stays a symlink.
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	f, _ = LoadFile(link)
	f.Set("default", "api_key", "new")
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced by a regular file")
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Errorf("mode after rewrite = %v", st.Mode().Perm())
	}
	if got := readFile(t, path); got != "[default]\napi_key = new\n" {
		t.Errorf("content = %q", got)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func load(t *testing.T, home string, env map[string]string, profile string) *Config {
	t.Helper()
	c, err := Load(Options{
		Profile:   profile,
		HomeDir:   home,
		LookupEnv: func(name string) (string, bool) { v, ok := env[name]; return v, ok },
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLookupPrecedence(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".hikube", "credentials"), "[default]\napi_key = key-default\n[staging]\napi_key = key-staging\n")
	writeFile(t, filepath.Join(home, ".hikube", "config"), "[default]\nproject_id = proj-default\noutput = text\n[profile staging]\nproject_id = proj-staging\nendpoint_url = https://staging.example/\n[profile empty]\n")

	c := load(t, home, nil, "")
	if c.Profile != "default" || c.ProfileExplicit || !c.ProfileExists() {
		t.Errorf("profile = %q explicit=%v", c.Profile, c.ProfileExplicit)
	}
	if v := c.Lookup(KeyAPIKey, ""); v.Value != "key-default" || v.Source != SourceCredentials {
		t.Errorf("api key = %+v", v)
	}
	if v := c.Lookup(KeyProjectID, ""); v.Value != "proj-default" || v.Source != SourceConfig {
		t.Errorf("project = %+v", v)
	}
	if v := c.Lookup(KeyProjectID, "from-flag"); v.Value != "from-flag" || v.Source != SourceFlag {
		t.Errorf("flag = %+v", v)
	}
	if v := c.Endpoint(""); v.Value != DefaultEndpoint || v.Source != SourceDefault {
		t.Errorf("endpoint = %+v", v)
	}
	if got := c.Profiles(); !reflect.DeepEqual(got, []string{"default", "empty", "staging"}) {
		t.Errorf("profiles = %v", got)
	}

	env := map[string]string{EnvAPIKey: "key-env", EnvProjectID: "proj-env", EnvOutput: "yaml"}
	c = load(t, home, env, "")
	if v := c.Lookup(KeyAPIKey, ""); v.Value != "key-env" || v.Source != SourceEnv || v.Location != EnvAPIKey {
		t.Errorf("env api key = %+v", v)
	}
	if v := c.Lookup(KeyOutput, ""); v.Value != "yaml" {
		t.Errorf("env output = %+v", v)
	}

	// --profile: the key and project of the profile win over the environment...
	c = load(t, home, env, "staging")
	if v := c.Lookup(KeyAPIKey, ""); v.Value != "key-staging" {
		t.Errorf("explicit profile api key = %+v", v)
	}
	if v := c.Lookup(KeyProjectID, ""); v.Value != "proj-staging" {
		t.Errorf("explicit profile project = %+v", v)
	}
	if v := c.Endpoint(""); v.Value != "https://staging.example" {
		t.Errorf("endpoint = %+v", v)
	}
	// ...other settings still follow the environment...
	if v := c.Lookup(KeyOutput, ""); v.Value != "yaml" {
		t.Errorf("output = %+v", v)
	}
	// ...and the environment fills what the profile lacks.
	c = load(t, home, env, "empty")
	if v := c.Lookup(KeyAPIKey, ""); v.Value != "key-env" {
		t.Errorf("fallback api key = %+v", v)
	}

	// HIKUBE_PROFILE selects a profile without making it explicit.
	c = load(t, home, map[string]string{EnvProfile: "staging", EnvProjectID: "proj-env"}, "")
	if c.Profile != "staging" || c.ProfileExplicit {
		t.Errorf("profile = %q explicit=%v", c.Profile, c.ProfileExplicit)
	}
	if v := c.Lookup(KeyProjectID, ""); v.Value != "proj-env" {
		t.Errorf("project = %+v", v)
	}
	if c := load(t, home, nil, "ghost"); c.ProfileExists() {
		t.Error("an undefined profile exists")
	}
}

func TestFileLocationsAndSettings(t *testing.T) {
	home := t.TempDir()
	custom := filepath.Join(home, "elsewhere", "cfg")
	writeFile(t, custom, "[default]\nmax_attempts = 7\nparameter_validation = false\ncli_pager =\n")
	env := map[string]string{EnvConfigFile: "~/elsewhere/cfg", EnvCredentialsFile: filepath.Join(home, "creds")}
	c := load(t, home, env, "")
	if c.ConfigPath != custom || c.CredentialsPath != filepath.Join(home, "creds") {
		t.Errorf("paths = %s, %s", c.ConfigPath, c.CredentialsPath)
	}
	if n, err := c.MaxAttempts(); err != nil || n != 7 {
		t.Errorf("max attempts = %d, %v", n, err)
	}
	if c.ParameterValidation() {
		t.Error("parameter validation should be off")
	}
	if got := c.Pager("less"); got != "" {
		t.Errorf("pager = %q, want it disabled by the empty setting", got)
	}
	env[EnvPager] = "more"
	if got := c.Pager("less"); got != "more" {
		t.Errorf("pager = %q", got)
	}
	env[EnvMaxAttempts] = "zero"
	if _, err := c.MaxAttempts(); err == nil {
		t.Error("an invalid max_attempts was accepted")
	}

	if err := c.Set(KeyAPIKey, "sk_hk_id_secret"); err != nil {
		t.Fatal(err)
	}
	if err := c.Set(KeyOutput, "table"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(home, "creds")); got != "[default]\napi_key = sk_hk_id_secret\n" {
		t.Errorf("credentials = %q", got)
	}
	if !strings.Contains(readFile(t, custom), "output = table\n") {
		t.Error("output was not written to the config file")
	}

	d := load(t, home, nil, "")
	if n, _ := d.MaxAttempts(); n != 3 || !d.ParameterValidation() || d.Pager("less") != "less" {
		t.Error("unexpected defaults")
	}
}

func TestMaskSecret(t *testing.T) {
	for in, want := range map[string]string{
		"":                 "",
		"abc":              "***",
		"sk_hk_id_secret1": "****************ret1",
	} {
		if got := MaskSecret(in); got != want {
			t.Errorf("MaskSecret(%q) = %q, want %q", in, got, want)
		}
	}
	if ProfileSection("default") != "default" || ProfileSection("x") != "profile x" {
		t.Error("unexpected section names")
	}
}
