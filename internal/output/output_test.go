package output

import (
	"bytes"
	"strings"
	"testing"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
)

func decode(t *testing.T, doc string) any {
	t.Helper()
	v, err := ojson.Decode([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func render(t *testing.T, format string, v any) string {
	t.Helper()
	var b bytes.Buffer
	if err := Write(&b, format, "Title", v); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

const cluster = `{
  "name": "prod",
  "version": "v1.31",
  "controlPlane": {"preset": "s1.small", "replicas": 3},
  "nodeGroups": {"workers": {"instanceType": "u1.large", "maxReplicas": 5, "gpus": []}},
  "tags": ["a", "b"],
  "empty": null
}`

func TestJSON(t *testing.T) {
	got := render(t, FormatJSON, decode(t, `{"b": 1, "a": [], "c": {}, "d": [1, "x"]}`))
	want := "{\n    \"b\": 1,\n    \"a\": [],\n    \"c\": {},\n    \"d\": [\n        1,\n        \"x\"\n    ]\n}\n"
	if got != want {
		t.Errorf("json = %q", got)
	}
	if got := render(t, FormatJSON, nil); got != "null\n" {
		t.Errorf("null = %q", got)
	}
}

func TestYAML(t *testing.T) {
	got := render(t, FormatYAML, decode(t, cluster))
	want := `name: prod
version: v1.31
controlPlane:
  preset: s1.small
  replicas: 3
nodeGroups:
  workers:
    instanceType: u1.large
    maxReplicas: 5
    gpus: []
tags:
  - a
  - b
empty: null
`
	if got != want {
		t.Errorf("yaml:\n%s", got)
	}
	// Multi-line strings use the literal style: a kubeconfig stays readable.
	got = render(t, FormatYAML, decode(t, `{"kubeconfig": "apiVersion: v1\nkind: Config\n"}`))
	if got != "kubeconfig: |\n  apiVersion: v1\n  kind: Config\n" {
		t.Errorf("literal block = %q", got)
	}
	// Strings that look like other types stay strings.
	got = render(t, FormatYAML, decode(t, `{"version": "1.30", "enabled": "true", "ratio": 1.5}`))
	if got != "version: \"1.30\"\nenabled: \"true\"\nratio: 1.5\n" {
		t.Errorf("quoting = %q", got)
	}
}

func TestDecodeYAML(t *testing.T) {
	v, err := DecodeYAML([]byte("name: data\nsize: 50\nratio: 1.5\nencrypted: true\nnote: null\ntags: [a, b]\nnested:\n  version: \"1.30\"\n  hex: 0x10\n"))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := ojson.Marshal(v, "")
	want := `{"name":"data","size":50,"ratio":1.5,"encrypted":true,"note":null,"tags":["a","b"],"nested":{"version":"1.30","hex":16}}`
	if string(out) != want {
		t.Errorf("yaml as json = %s", out)
	}
	if v, err := DecodeYAML(nil); err != nil || v.(*ojson.Map).Len() != 0 {
		t.Errorf("empty document = %v, %v", v, err)
	}
	if _, err := DecodeYAML([]byte("a: [1")); err == nil {
		t.Error("invalid YAML accepted")
	}
}

func TestText(t *testing.T) {
	cases := map[string]string{
		`"plain"`:                     "plain\n",
		`null`:                        "None\n",
		`true`:                        "True\n",
		`42`:                          "42\n",
		`["a", "b", 3]`:               "a\tb\t3\n",
		`[["a", 1], ["b", 2]]`:        "a\t1\nb\t2\n",
		`[]`:                          "",
		`{"b": 2, "a": 1, "c": null}`: "1\t2\tNone\n",
		`[{"name": "x", "size": 1}, {"name": "y"}]`:                      "x\t1\ny\t\n",
		`{"name": "prod", "tags": ["a", "b"], "plane": {"replicas": 3}}`: "prod\nPLANE\t3\nTAGS\ta\tb\n",
	}
	for doc, want := range cases {
		if got := render(t, FormatText, decode(t, doc)); got != want {
			t.Errorf("text(%s) = %q, want %q", doc, got, want)
		}
	}
}

func TestTable(t *testing.T) {
	got := render(t, FormatTable, decode(t, `{"totalCount": 2, "instances": [
		{"name": "web-1", "status": "ready", "disks": [{"name": "system", "size": 20}]},
		{"name": "db-1", "status": "provisioning", "disks": [{"name": "system", "size": 50}, {"name": "data", "size": 200}]}
	]}`))
	want := `------------------------------
|           Title            |
+------------------+---------+
|  totalCount      |  2      |
+------------------+---------+
||        instances         ||
|+---------+----------------+|
||  name   |     status     ||
|+---------+----------------+|
||  web-1  |  ready         ||
|+---------+----------------+|
|||         disks          |||
||+-------------+----------+||
|||    name     |   size   |||
||+-------------+----------+||
|||  system     |  20      |||
||+-------------+----------+||
||        instances         ||
|+---------+----------------+|
||  name   |     status     ||
|+---------+----------------+|
||  db-1   |  provisioning  ||
|+---------+----------------+|
|||         disks          |||
||+-------------+----------+||
|||    name     |   size   |||
||+-------------+----------+||
|||  system     |  50      |||
|||  data       |  200     |||
||+-------------+----------+||
`
	if got != want {
		t.Errorf("table:\n%s\nwant:\n%s", got, want)
	}
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	for _, line := range lines {
		if len(line) != len(lines[0]) {
			t.Errorf("ragged line %q", line)
		}
	}

	got = render(t, FormatTable, decode(t, `["a", "bb"]`))
	want = "-----------\n|  Title  |\n+---------+\n|  a      |\n|  bb     |\n+---------+\n"
	if got != want {
		t.Errorf("list table:\n%s", got)
	}

	// Nested objects, maps and lists of scalars each get their own section.
	got = render(t, FormatTable, decode(t, cluster))
	want = `--------------------------------------
|               Title                |
+-----------+----------+-------------+
|   empty   |   name   |   version   |
+-----------+----------+-------------+
|  None     |  prod    |  v1.31      |
+-----------+----------+-------------+
||           controlPlane           ||
|+-----------------+----------------+|
||     preset      |    replicas    ||
|+-----------------+----------------+|
||  s1.small       |  3             ||
|+-----------------+----------------+|
||            nodeGroups            ||
|+----------------------------------+|
|||            workers             |||
||+----------------+---------------+||
|||  instanceType  |  maxReplicas  |||
||+----------------+---------------+||
|||  u1.large      |  5            |||
||+----------------+---------------+||
||               tags               ||
|+----------------------------------+|
||  a                               ||
||  b                               ||
|+----------------------------------+|
`
	if got != want {
		t.Errorf("nested table:\n%s\nwant:\n%s", got, want)
	}
	if got := render(t, FormatTable, decode(t, `{}`)); got != "" {
		t.Errorf("empty table = %q", got)
	}
	if got := render(t, FormatTable, decode(t, `"x"`)); !strings.Contains(got, "|  x") {
		t.Errorf("scalar table = %q", got)
	}
}

func TestNormalize(t *testing.T) {
	m, err := apimodel.Load()
	if err != nil {
		t.Fatal(err)
	}
	op := m.Service("kubernetes").Operation("list-clusters")
	v := decode(t, `{"totalCount": "3", "clusters": [{"name": "prod", "version": "1.31",
		"controlPlane": {"replicas": "3"}, "nodeGroups": {"w": {"maxReplicas": "5", "instanceType": "42"}}}]}`)
	out, _ := ojson.Marshal(Normalize(v, op.Output), "")
	want := `{"totalCount":3,"clusters":[{"name":"prod","version":"1.31","controlPlane":{"replicas":3},"nodeGroups":{"w":{"maxReplicas":5,"instanceType":"42"}}}]}`
	if string(out) != want {
		t.Errorf("normalized = %s", out)
	}
	// Values the schema does not describe are left alone.
	v = decode(t, `{"unknown": "12", "totalCount": "not a number"}`)
	out, _ = ojson.Marshal(Normalize(v, op.Output), "")
	if string(out) != `{"unknown":"12","totalCount":"not a number"}` {
		t.Errorf("normalized = %s", out)
	}
}

func TestQuery(t *testing.T) {
	q, err := CompileQuery("items[?size > `10`].{Name: name, Size: size}")
	if err != nil {
		t.Fatal(err)
	}
	got, err := q.Apply(decode(t, `{"items": [{"name": "a", "size": 5}, {"name": "b", "size": 50}]}`))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := ojson.Marshal(got, "")
	if string(out) != `[{"Name":"b","Size":50}]` {
		t.Errorf("query = %s", out)
	}
	if _, err := CompileQuery("items[?"); err == nil || !strings.Contains(err.Error(), "Bad value for --query") {
		t.Errorf("error = %v", err)
	}
}

func TestFormats(t *testing.T) {
	for _, f := range Formats() {
		if !ValidFormat(f) {
			t.Errorf("%s is not valid", f)
		}
	}
	if ValidFormat("xml") {
		t.Error("xml accepted")
	}
	var b bytes.Buffer
	if err := Write(&b, "xml", "", nil); err == nil {
		t.Error("Write accepted an unknown format")
	}
	if !IsEmpty(ojson.NewMap()) || IsEmpty([]any{}) || IsEmpty(nil) {
		t.Error("only an empty object is an empty response")
	}
}

func TestPageWithoutTerminal(t *testing.T) {
	var b bytes.Buffer
	if err := Page(&b, []byte("data\n"), "less", false); err != nil || b.String() != "data\n" {
		t.Errorf("no terminal: %q, %v", b.String(), err)
	}
	b.Reset()
	if err := Page(&b, []byte("data\n"), "", true); err != nil || b.String() != "data\n" {
		t.Errorf("pager disabled: %q, %v", b.String(), err)
	}
	b.Reset()
	if err := Page(&b, []byte("data\n"), "no-such-pager-binary", true); err != nil || b.String() != "data\n" {
		t.Errorf("missing pager: %q, %v", b.String(), err)
	}
	b.Reset()
	if err := Page(&b, []byte("data\n"), "cat", true); err != nil || b.String() != "data\n" {
		t.Errorf("cat as pager: %q, %v", b.String(), err)
	}
}
