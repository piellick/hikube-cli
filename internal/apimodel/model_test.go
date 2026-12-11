package apimodel

import (
	"net/http"
	"strings"
	"testing"
)

func TestKebab(t *testing.T) {
	for in, want := range map[string]string{
		"instanceType":           "instance-type",
		"publicIpv4":             "public-ipv4",
		"sshKeys":                "ssh-keys",
		"ListVPCs":               "list-vpcs",
		"CreateVPC":              "create-vpc",
		"vpcName":                "vpc-name",
		"RotateUserCredentials":  "rotate-user-credentials",
		"ReloadInstanceUserData": "reload-instance-user-data",
		"ListMariaDBClusters":    "list-mariadb-clusters",
		"ListRabbitMQPresets":    "list-rabbitmq-presets",
		"GetMongoDBCluster":      "get-mongodb-cluster",
		"ListGpus":               "list-gpus",
		"HTTPServerURL":          "http-server-url",
		"name":                   "name",
		"update_mask":            "update-mask",
		"Foo_Bar":                "foo-bar",
	} {
		if got := Kebab(in); got != want {
			t.Errorf("Kebab(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripQualifier(t *testing.T) {
	for _, c := range []struct{ op, noun, want string }{
		{"ListKubernetesClusters", "Kubernetes", "ListClusters"},
		{"GetKubernetesClusterKubeconfig", "Kubernetes", "GetClusterKubeconfig"},
		{"RotatePassword", "Redis", "RotatePassword"},
		{"ListGpus", "Gpu", "ListGpus"},            // prefix of a longer word
		{"GetInstance", "Instance", "GetInstance"}, // the noun ends the name
		{"ListDatabases", "", "ListDatabases"},
	} {
		if got := stripQualifier(c.op, c.noun); got != c.want {
			t.Errorf("stripQualifier(%q, %q) = %q, want %q", c.op, c.noun, got, c.want)
		}
	}
}

func TestEmbeddedModel(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if m.Version == "" || m.Title == "" {
		t.Errorf("missing document identity: %q %q", m.Title, m.Version)
	}
	for _, name := range []string{"backup", "billing", "bucket", "disk", "gpu", "instance", "kubernetes", "mariadb", "mongodb", "network", "postgres", "rabbitmq", "redis"} {
		if m.Service(name) == nil {
			t.Errorf("service %q is missing from the model", name)
		}
	}

	total := 0
	for _, svc := range m.Services {
		if svc.Title == "" || svc.APIVersion == "" {
			t.Errorf("%s: missing title or API version", svc.Name)
		}
		seen := map[string]bool{}
		for _, op := range svc.Operations {
			total++
			for _, name := range append([]string{op.Name}, op.Aliases...) {
				if seen[name] {
					t.Errorf("%s: duplicate command %q", svc.Name, name)
				}
				seen[name] = true
				if name != strings.ToLower(name) || strings.ContainsAny(name, "_ ") {
					t.Errorf("%s: %q is not a kebab-case name", svc.Name, name)
				}
			}
			if !strings.HasPrefix(op.Path, "/"+svc.Name+"/") {
				t.Errorf("%s %s: path %s is outside the service", svc.Name, op.Name, op.Path)
			}
			if op.Output == nil {
				t.Errorf("%s %s: no response schema", svc.Name, op.Name)
			}
			// Every path placeholder is either the project or a parameter.
			for _, part := range strings.Split(op.Path, "/") {
				if !strings.HasPrefix(part, "{") {
					continue
				}
				name := strings.Trim(part, "{}")
				if name == ProjectParam {
					if !op.ProjectScoped {
						t.Errorf("%s %s: not marked as project scoped", svc.Name, op.Name)
					}
					continue
				}
				if p := op.Param(name); p == nil || p.In != InPath || !p.Required {
					t.Errorf("%s %s: path parameter %q is not a required option", svc.Name, op.Name, name)
				}
			}
			for _, p := range op.Params {
				if p.Schema == nil {
					t.Errorf("%s %s: --%s has no schema", svc.Name, op.Name, p.Flag)
				}
			}
		}
	}
	if total < 150 {
		t.Errorf("only %d operations in the model", total)
	}
}

func TestOperationNaming(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ service, command, id string }{
		{"instance", "create-instance", "InstanceService_CreateInstance"},
		{"instance", "list-instance-types", "InstanceService_ListInstanceTypes"},
		{"kubernetes", "list-clusters", "KubernetesService_ListKubernetesClusters"},
		{"kubernetes", "list-kubernetes-clusters", "KubernetesService_ListKubernetesClusters"},
		{"kubernetes", "get-cluster-kubeconfig", "KubernetesService_GetKubernetesClusterKubeconfig"},
		{"mariadb", "restart-cluster", "MariaDBService_RestartMariaDBCluster"},
		{"mariadb", "restart-mariadb-cluster", "MariaDBService_RestartMariaDBCluster"},
		{"redis", "rotate-password", "RedisService_RotatePassword"},
		{"network", "list-vpcs", "NetworkService_ListVPCs"},
		{"bucket", "rotate-user-credentials", "BucketService_RotateUserCredentials"},
		{"gpu", "list-gpus", "GpuService_ListGpus"},
	} {
		op := m.Service(c.service).Operation(c.command)
		if op == nil || op.ID != c.id {
			t.Errorf("%s %s: got %v, want %s", c.service, c.command, op, c.id)
		}
	}
}

func TestSchemaOfCreateInstance(t *testing.T) {
	m, _ := Load()
	op := m.Service("instance").Operation("create-instance")
	if op.Method != http.MethodPost || !op.HasBody || !op.ProjectScoped {
		t.Fatalf("unexpected operation: %+v", op)
	}
	want := []string{"name", "instanceType", "image", "disks", "network", "gpus", "sshKeys", "userData", "automaticRestart"}
	if got := op.ParamNames(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("parameters = %v, want the declaration order %v", got, want)
	}
	name := op.Param("name").Schema
	if name.Kind() != KindString || name.MinLength == nil || *name.MinLength != 3 || name.Pattern == "" {
		t.Errorf("name schema = %+v", name)
	}
	disks := op.Param("disks").Schema
	if disks.Kind() != KindList || disks.Items.Kind() != KindStructure {
		t.Fatalf("disks schema = %+v", disks)
	}
	size := disks.Items.Prop("size")
	if size.Kind() != KindInteger || size.TypeName() != "long" || size.Minimum == nil || *size.Minimum != 20 {
		t.Errorf("size schema = %+v", size)
	}
	if k := m.Service("kubernetes").Operation("create-cluster").Param("nodeGroups").Schema.Kind(); k != KindMap {
		t.Errorf("nodeGroups kind = %v, want a map", k)
	}
	if k := op.Param("network").Schema.Prop("firewall").Prop("allowedInboundPorts").Items.Kind(); k != KindInteger {
		t.Errorf("allowedInboundPorts items kind = %v", k)
	}
	if got := op.Output.Prop("network").Prop("publicIp"); got == nil {
		t.Error("the response schema lost network.publicIp")
	}
}

func TestParseRejectsBrokenDocuments(t *testing.T) {
	for name, doc := range map[string]string{
		"not json":     `{`,
		"openapi 3":    `{"openapi": "3.0.0", "paths": {}}`,
		"no operation": `{"swagger": "2.0", "paths": {"/a/v1/x": {"get": {}}}}`,
		"flag clash": `{"swagger": "2.0", "paths": {"/a/v1/x/{fooBar}": {"get": {"operationId": "A_Get", "parameters": [
			{"name": "fooBar", "in": "path", "required": true, "type": "string"},
			{"name": "foo_bar", "in": "query", "type": "string"}]}}}}`,
	} {
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: Parse succeeded", name)
		}
	}
}

func TestPathParamDoc(t *testing.T) {
	for _, c := range []struct{ path, param, want string }{
		{"/redis/v1alpha1/projects/{projectId}/clusters/{name}", "name", "The name of the cluster."},
		{"/network/v1alpha1/projects/{projectId}/vpcs/{vpcName}/subnets/{subnetName}", "vpcName", "The name of the VPC."},
		{"/network/v1alpha1/projects/{projectId}/vpcs/{vpcName}/subnets/{subnetName}", "subnetName", "The name of the subnet."},
		{"/rabbitmq/v1alpha1/projects/{projectId}/clusters/{clusterName}/users/{username}", "username", "The name of the user."},
		{"/x/v1/projects/{projectId}/backup-policies/{policyId}", "policyId", "The ID of the backup policy."},
		{"/x/v1/projects/{projectId}/addresses/{name}", "name", "The name of the address."},
		{"/x/v1/projects/{projectId}/things/{thing}", "thing", ""},  // neither a name nor an ID
		{"/x/v1/projects/{projectId}/{name}", "name", ""},           // follows another parameter
		{"/x/v1/projects/{projectId}/things/{name}", "missing", ""}, // not in the path
	} {
		if got := pathParamDoc(c.path, c.param); got != c.want {
			t.Errorf("pathParamDoc(%q, %q) = %q, want %q", c.path, c.param, got, c.want)
		}
	}

	// Every path parameter of the embedded model ends up documented.
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range m.Services {
		for _, op := range s.Operations {
			for _, p := range op.Params {
				if p.In == InPath && p.Schema.Description == "" {
					t.Errorf("%s %s: --%s has no description", s.Name, op.Name, p.Flag)
				}
			}
		}
	}
}
