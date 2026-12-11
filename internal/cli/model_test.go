package cli

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/piellick/hikube-cli/internal/apimodel"
)

func testApp(t *testing.T) *App {
	t.Helper()
	model, err := apimodel.Load()
	if err != nil {
		t.Fatal(err)
	}
	app := &App{model: model, opts: Options{
		Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
		LookupEnv: func(string) (string, bool) { return "", false },
		HomeDir:   t.TempDir(),
	}}
	app.root = app.rootCommand()
	return app
}

// Every operation of the API document must turn into a usable command: this
// is the test that fails when a new release of the document needs attention.
func TestEveryOperationHasACommand(t *testing.T) {
	app := testApp(t)
	global := map[string]bool{}
	app.root.PersistentFlags().VisitAll(func(f *pflag.Flag) { global[f.Name] = true })

	commands := 0
	for _, svc := range app.model.Services {
		svcCmd, _, err := app.root.Find([]string{svc.Name})
		if err != nil || svcCmd.Name() != svc.Name {
			t.Fatalf("service %s has no command: %v", svc.Name, err)
		}
		for _, op := range svc.Operations {
			for _, name := range append([]string{op.Name}, op.Aliases...) {
				cmd, _, err := app.root.Find([]string{svc.Name, name})
				if err != nil || cmd.Annotations[annotationOperation] != op.ID {
					t.Errorf("%s %s does not resolve to %s", svc.Name, name, op.ID)
				}
			}
			cmd, _, _ := app.root.Find([]string{svc.Name, op.Name})
			commands++
			if cmd.Short == "" {
				t.Errorf("%s %s has no summary", svc.Name, op.Name)
			}
			for _, p := range op.Params {
				if global[p.Flag] || p.Flag == "help" {
					t.Errorf("%s %s: parameter --%s collides with a global option", svc.Name, op.Name, p.Flag)
				}
				if cmd.Flags().Lookup(p.Flag) == nil {
					t.Errorf("%s %s: no --%s option", svc.Name, op.Name, p.Flag)
				}
				if p.Schema.Kind() == apimodel.KindBoolean && cmd.Flags().Lookup("no-"+p.Flag) == nil {
					t.Errorf("%s %s: no --no-%s option", svc.Name, op.Name, p.Flag)
				}
			}
			for _, builtin := range []string{flagInputJSON, flagInputYAML, flagSkeleton} {
				if op.Param(builtin) != nil {
					t.Errorf("%s %s: the API now defines %s, review the built-in option", svc.Name, op.Name, builtin)
				}
			}
			// The help page of every operation renders.
			if page := app.operationHelp(cmd); !strings.Contains(page, "SYNOPSIS") || !strings.Contains(page, "OUTPUT") {
				t.Errorf("%s %s: incomplete help page", svc.Name, op.Name)
			}
		}
	}
	if commands < 150 {
		t.Errorf("only %d operation commands", commands)
	}
}

func TestWaitersOfTheModel(t *testing.T) {
	app := testApp(t)
	got := map[string][]string{}
	for _, svc := range app.model.Services {
		for _, w := range waitersFor(svc) {
			got[svc.Name] = append(got[svc.Name], w.name)
		}
	}
	for service, want := range map[string][]string{
		"instance":   {"instance-ready", "instance-running", "instance-stopped", "instance-deleted"},
		"disk":       {"disk-ready", "disk-deleted"},
		"bucket":     {"bucket-ready", "bucket-deleted"},
		"kubernetes": {"cluster-ready", "cluster-deleted"},
		"postgres":   {"cluster-ready", "cluster-deleted"},
		"redis":      {"cluster-ready", "cluster-deleted"},
		"network":    {"vpc-ready", "vpc-deleted"},
		"backup":     {"job-succeeded", "restore-succeeded", "destination-ready", "backup-ready"},
	} {
		joined := "," + strings.Join(got[service], ",") + ","
		for _, name := range want {
			if !strings.Contains(joined, ","+name+",") {
				t.Errorf("%s: waiter %s is missing (have %v)", service, name, got[service])
			}
		}
	}
	for _, service := range []string{"billing", "gpu"} {
		if len(got[service]) != 0 {
			t.Errorf("%s has nothing to wait for, got %v", service, got[service])
		}
		if cmd, _, _ := app.root.Find([]string{service, "wait"}); cmd.Name() == "wait" {
			t.Errorf("%s must not have a wait command", service)
		}
	}
}

func TestExpandArgs(t *testing.T) {
	app := testApp(t)
	for _, c := range []struct{ in, want string }{
		{"instance list-instances", "instance list-instances"},
		{"instance create-instance --ssh-keys k1 k2 --name web", "instance create-instance --ssh-keys=k1 --ssh-keys=k2 --name web"},
		{"instance create-instance --name web --disks name=a,size=20 name=b,size=30", "instance create-instance --name web --disks=name=a,size=20 --disks=name=b,size=30"},
		{"--profile p instance create-instance --gpus l40s --output text", "--profile p instance create-instance --gpus=l40s --output text"},
		{"instance create-instance --gpus --name x", "instance create-instance --gpus --name x"},
		{"instance create-instance --ssh-keys=k1 k2", "instance create-instance --ssh-keys=k1 k2"},
		// A value that looks like a negative number is still a value.
		{"instance create-instance --gpus -1 -2", "instance create-instance --gpus=-1 --gpus=-2"},
		// A single-valued option keeps its value even if it looks like an option.
		{"instance get-instance --name --debug", "instance get-instance --name --debug"},
		{"disk create-disk --generate-cli-skeleton output", "disk create-disk --generate-cli-skeleton=output"},
		{"disk create-disk --generate-cli-skeleton --name x", "disk create-disk --generate-cli-skeleton --name x"},
		{"disk create-disk --encrypted --name x", "disk create-disk --encrypted --name x"},
		{"kubernetes create-cluster --node-groups a={x=1} b={y=2} --name c", "kubernetes create-cluster --node-groups=a={x=1} --node-groups=b={y=2} --name c"},
		{"instance create-instance -- --ssh-keys a b", "instance create-instance -- --ssh-keys a b"},
		{"__complete instance create-instance --ssh-keys a b", "__complete instance create-instance --ssh-keys a b"},
		{"nosuch --ssh-keys a b", "nosuch --ssh-keys a b"},
	} {
		got := strings.Join(app.expandArgs(strings.Fields(c.in)), " ")
		if got != c.want {
			t.Errorf("expandArgs(%q)\n got: %s\nwant: %s", c.in, got, c.want)
		}
	}
}

func TestInterruptedCommand(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code := Run(ctx, Options{
		Args:   []string{"instance", "list-instances"},
		Stdout: io.Discard, Stderr: io.Discard,
		LookupEnv: func(name string) (string, bool) { v, ok := h.env[name]; return v, ok },
		HomeDir:   h.home,
	})
	if code != ExitInterrupted {
		t.Errorf("exit = %d, want %d", code, ExitInterrupted)
	}
}
