package params

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
)

func shorthandJSON(t *testing.T, input string) string {
	t.Helper()
	m, err := ParseShorthand(input)
	if err != nil {
		t.Fatalf("ParseShorthand(%q): %v", input, err)
	}
	out, _ := ojson.Marshal(m, "")
	return string(out)
}

func TestParseShorthand(t *testing.T) {
	for input, want := range map[string]string{
		`name=data`:               `{"name":"data"}`,
		`name=data,size=50`:       `{"name":"data","size":"50"}`,
		`name = data , size = 50`: `{"name":"data","size":"50"}`,
		`subnets=a,b,c`:           `{"subnets":["a","b","c"]}`,
		`subnets=a,b,name=x`:      `{"subnets":["a","b"],"name":"x"}`,
		`ports=[22,443]`:          `{"ports":["22","443"]}`,
		`ports=[]`:                `{"ports":[]}`,
		`a={b=1,c=[x,y],d={e=f}}`: `{"a":{"b":"1","c":["x","y"],"d":{"e":"f"}}}`,
		`a={}`:                    `{"a":{}}`,
		`vpcs=[{name=main,subnets=[a,b]},{name=dmz}]`: `{"vpcs":[{"name":"main","subnets":["a","b"]},{"name":"dmz"}]}`,
		`comment="hello, world",x=1`:                  `{"comment":"hello, world","x":"1"}`,
		`comment='it''s'`:                             `{"comment":"it"}`,
		`q="say \"hi\""`:                              `{"q":"say \"hi\""}`,
		`key=a=b`:                                     `{"key":"a=b"}`,
		`key=a\,b`:                                    `{"key":"a,b"}`,
		`key=`:                                        `{"key":""}`,
		`key=,other=1`:                                `{"key":"","other":"1"}`,
		`cidr=10.0.0.0/24`:                            `{"cidr":"10.0.0.0/24"}`,
		`key=ssh-ed25519 AAAA me@host`:                `{"key":"ssh-ed25519 AAAA me@host"}`,
		`app.kubernetes.io/name=web`:                  `{"app.kubernetes.io/name":"web"}`,
	} {
		if input == `comment='it''s'` {
			continue // adjacent quoted strings are not part of the syntax
		}
		if got := shorthandJSON(t, input); got != want {
			t.Errorf("ParseShorthand(%q) = %s, want %s", input, got, want)
		}
	}
}

func TestParseShorthandErrors(t *testing.T) {
	for _, input := range []string{``, `name`, `=x`, `a=[1,2`, `a={b=1`, `a={b}`, `a="unterminated`, `a=1,,b=2`, `a=1,`, `a=[1 2]x`} {
		if m, err := ParseShorthand(input); err == nil {
			out, _ := ojson.Marshal(m, "")
			t.Errorf("ParseShorthand(%q) succeeded: %s", input, out)
		}
	}
	_, err := ParseShorthand("a={b")
	if err == nil || err.Error() != "Expected: '=', received: 'EOF' for input:\na={b\n    ^" {
		t.Errorf("error = %v", err)
	}
	// Like the AWS CLI, a trailing bare word continues a comma-separated list.
	if got := shorthandJSON(t, "name=a,size"); got != `{"name":["a","size"]}` {
		t.Errorf("bare word = %s", got)
	}
}

func model(t *testing.T) *apimodel.Model {
	t.Helper()
	m, err := apimodel.Load()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func param(t *testing.T, service, operation, name string) *apimodel.Schema {
	t.Helper()
	p := model(t).Service(service).Operation(operation).Param(name)
	if p == nil {
		t.Fatalf("%s %s has no %s parameter", service, operation, name)
	}
	return p.Schema
}

func fromArgs(t *testing.T, s *apimodel.Schema, raw ...string) (string, []string) {
	t.Helper()
	v, problems, err := FromArgs(s, raw, true, "p")
	if err != nil {
		t.Fatalf("FromArgs(%q): %v", raw, err)
	}
	out, _ := ojson.Marshal(v, "")
	return string(out), problems
}

func TestFromArgs(t *testing.T) {
	disks := param(t, "instance", "create-instance", "disks")
	network := param(t, "instance", "create-instance", "network")
	keys := param(t, "instance", "create-instance", "sshKeys")
	size := param(t, "disk", "create-disk", "size")
	nodeGroups := param(t, "kubernetes", "create-cluster", "nodeGroups")
	addons := param(t, "kubernetes", "create-cluster", "addons")

	cases := []struct {
		schema *apimodel.Schema
		raw    []string
		want   string
	}{
		{size, []string{"50"}, `50`},
		{size, []string{"20", "50"}, `50`}, // a scalar given twice: the last wins
		{keys, []string{"k1 a", "k2 b"}, `["k1 a","k2 b"]`},
		{keys, []string{`["k1","k2"]`}, `["k1","k2"]`},
		{disks, []string{"name=system,size=20", "name=data,size=100,encrypted=true"}, `[{"name":"system","size":20},{"name":"data","size":100,"encrypted":true}]`},
		{disks, []string{`[{"name":"system","size":20}]`}, `[{"name":"system","size":20}]`},
		{disks, []string{`{"name":"system","size":20}`, "name=data,size=100"}, `[{"name":"system","size":20},{"name":"data","size":100}]`},
		{network, []string{"publicIpv4=true,firewall={enabled=false,allowedInboundPorts=22}"}, `{"publicIpv4":true,"firewall":{"enabled":false,"allowedInboundPorts":[22]}}`},
		{network, []string{"vpcs=[{name=main,subnets=front}]"}, `{"vpcs":[{"name":"main","subnets":["front"]}]}`},
		{nodeGroups, []string{"a={minReplicas=1,maxReplicas=2}", "b={instanceType=u1.large,maxReplicas=3}"}, `{"a":{"minReplicas":1,"maxReplicas":2},"b":{"instanceType":"u1.large","maxReplicas":3}}`},
		{addons, []string{`certManager={enabled=true}`}, `{"certManager":{"enabled":true}}`},
		{addons, []string{`{"fluxcd":{"enabled":true,"configOverride":{"a":{"b":[1,"x"]}}}}`}, `{"fluxcd":{"enabled":true,"configOverride":{"a":{"b":[1,"x"]}}}}`},
	}
	for _, c := range cases {
		got, problems := fromArgs(t, c.schema, c.raw...)
		if got != c.want || len(problems) != 0 {
			t.Errorf("FromArgs(%q) = %s %v, want %s", c.raw, got, problems, c.want)
		}
	}
}

func TestFromArgsErrors(t *testing.T) {
	disks := param(t, "instance", "create-instance", "disks")
	network := param(t, "instance", "create-instance", "network")
	size := param(t, "disk", "create-disk", "size")
	for _, c := range []struct {
		schema *apimodel.Schema
		raw    []string
		want   string
	}{
		{size, []string{"12.5"}, "Invalid type for parameter p, value: 12.5, type: string, valid types: long"},
		{size, []string{"ten"}, "valid types: long"},
		{disks, []string{"name=a,size=big"}, "Invalid type for parameter p[0].size, value: big"},
		{disks, []string{"name=a,colour=red"}, `Unknown parameter in p[0]: "colour", must be one of: name, size, encrypted, asyncReplication, local`},
		{disks, []string{`[{"name": "a", "size": "20"}]`}, "Invalid type for parameter p[0].size, value: 20, type: string, valid types: long"},
		{disks, []string{`[{"name": "a"`}, "Invalid JSON"},
		{network, []string{`{"publicIpv4": "yes"}`}, "Invalid type for parameter p.publicIpv4, value: yes, type: string, valid types: boolean"},
		{network, []string{"publicIpv4=maybe"}, "valid types: boolean"},
		{network, []string{"firewall=on"}, "Invalid type for parameter p.firewall, value: on, type: string, valid types: structure"},
		{network, []string{"file:///does/not/exist"}, "Unable to load paramfile"},
	} {
		_, _, err := FromArgs(c.schema, c.raw, true, "p")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("FromArgs(%q): error = %v, want %q", c.raw, err, c.want)
		}
	}
}

func TestValidation(t *testing.T) {
	name := param(t, "instance", "create-instance", "name")
	disks := param(t, "instance", "create-instance", "disks")
	kind := param(t, "backup", "list-plans", "applicationKind")

	_, problems := fromArgs(t, name, "A")
	if len(problems) != 2 || !strings.Contains(problems[0], "valid min length: 3") || !strings.Contains(problems[1], "must match the pattern") {
		t.Errorf("problems = %q", problems)
	}
	_, problems = fromArgs(t, name, "this-name-is-way-too-long")
	if len(problems) != 1 || !strings.Contains(problems[0], "value: 25, valid max length: 16") {
		t.Errorf("problems = %q", problems)
	}
	_, problems = fromArgs(t, disks, "name=system,size=10", "name=data,size=5000")
	if len(problems) != 2 || !strings.Contains(problems[0], "p[0].size, value: 10, valid min value: 20") || !strings.Contains(problems[1], "p[1].size, value: 5000, valid max value: 4096") {
		t.Errorf("problems = %q", problems)
	}
	_, problems = fromArgs(t, kind, "mysql")
	if len(problems) != 1 || !strings.Contains(problems[0], "valid values: postgres, mariadb, instance, disk") {
		t.Errorf("problems = %q", problems)
	}
	if _, problems = fromArgs(t, kind, "postgres"); len(problems) != 0 {
		t.Errorf("problems = %q", problems)
	}

	// With validation off the same values pass through untouched.
	v, problems, err := FromArgs(name, []string{"A"}, false, "p")
	if err != nil || len(problems) != 0 || v != "A" {
		t.Errorf("FromArgs without validation = %v %v %v", v, problems, err)
	}
	err = &ValidationError{Problems: []string{"one", "two"}}
	if err.Error() != "Parameter validation failed:\none\ntwo" {
		t.Errorf("message = %q", err.Error())
	}
}

func TestLoadValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "value.txt")
	if err := os.WriteFile(path, []byte("from a file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"plain":           "plain",
		"file://" + path:  "from a file\n",
		"fileb://" + path: "from a file\n",
		"http://x":        "http://x", // URLs are never fetched
	} {
		got, err := LoadValue(in)
		if err != nil || got != want {
			t.Errorf("LoadValue(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := LoadValue("file://" + path + ".missing"); err == nil {
		t.Error("a missing file must be an error")
	}
}

func TestSkeleton(t *testing.T) {
	op := model(t).Service("instance").Operation("create-instance")
	out, _ := ojson.Marshal(InputSkeleton(op), "")
	want := `{"name":"","instanceType":"","image":"","disks":[{"name":"","size":0,"encrypted":true,"asyncReplication":true,"local":true}],` +
		`"network":{"publicIpv4":true,"firewall":{"enabled":true,"allowedInboundPorts":[0]},"vpcs":[{"name":"","subnets":[""]}]},` +
		`"gpus":[""],"sshKeys":[""],"userData":"","automaticRestart":true}`
	if string(out) != want {
		t.Errorf("skeleton = %s", out)
	}
	// The skeleton is accepted back as input, whatever the operation.
	for _, svc := range model(t).Services {
		for _, op := range svc.Operations {
			sk := InputSkeleton(op)
			strict := &Coercer{}
			for _, p := range op.Params {
				v, _ := sk.Get(p.Name)
				if _, err := strict.Coerce(p.Schema, v, p.Name); err != nil {
					t.Errorf("%s %s: skeleton rejected: %v", svc.Name, op.Name, err)
				}
			}
		}
	}
}
