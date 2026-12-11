package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/client"
	"github.com/piellick/hikube-cli/internal/ojson"
)

// Waiters poll a resource until it reaches a state, like `aws <service> wait`.
// The Hikube API is asynchronous: a create or update returns at once with a
// "provisioning" status and the resource is then polled until it is "ready".
//
// Waiters are derived from the model rather than listed by hand. Every Get
// operation whose response carries a status yields "<resource>-ready" (or
// "<resource>-succeeded" for jobs), a boolean "running" member yields
// "<resource>-running" and "<resource>-stopped", and a matching Delete
// operation yields "<resource>-deleted".

type waiterKind int

const (
	waitStatus waiterKind = iota // a status member reaches a value
	waitFlag                     // a boolean member reaches a value
	waitGone                     // the resource no longer exists
)

type waiter struct {
	name    string
	get     *apimodel.Operation
	kind    waiterKind
	path    []string // location of the member in the response
	want    string   // expected status
	wantSet bool     // expected boolean
	doc     string
}

// Statuses that mean the resource will never reach the awaited state.
var failedStatuses = map[string]bool{"failed": true, "error": true}

func waitersFor(svc *apimodel.Service) []*waiter {
	var out []*waiter
	for _, op := range svc.Operations {
		if op.Method != http.MethodGet || !strings.HasPrefix(op.Name, "get-") || len(pathParams(op)) == 0 || op.Output == nil {
			continue
		}
		resource := strings.TrimPrefix(op.Name, "get-")
		if path, status := findMember(op.Output, "status", apimodel.KindString); path != nil {
			want := "ready"
			if contains(status.Enum, "succeeded") {
				want = "succeeded"
			}
			out = append(out, &waiter{
				name: resource + "-" + want, get: op, kind: waitStatus, path: path, want: want,
				doc: fmt.Sprintf("Wait until the status of the %s is \"%s\".", resource, want),
			})
		}
		if path, _ := findMember(op.Output, "running", apimodel.KindBoolean); path != nil {
			out = append(out,
				&waiter{name: resource + "-running", get: op, kind: waitFlag, path: path, wantSet: true,
					doc: fmt.Sprintf("Wait until the %s is running.", resource)},
				&waiter{name: resource + "-stopped", get: op, kind: waitFlag, path: path, wantSet: false,
					doc: fmt.Sprintf("Wait until the %s is stopped.", resource)},
			)
		}
		for _, other := range svc.Operations {
			if other.Method == http.MethodDelete && other.Path == op.Path {
				out = append(out, &waiter{
					name: resource + "-deleted", get: op, kind: waitGone,
					doc: fmt.Sprintf("Wait until the %s no longer exists.", resource),
				})
				break
			}
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func pathParams(op *apimodel.Operation) []*apimodel.Param {
	var out []*apimodel.Param
	for _, p := range op.Params {
		if p.In == apimodel.InPath {
			out = append(out, p)
		}
	}
	return out
}

// findMember locates a member of the given kind at the top level of a
// response, or one level down when the response wraps the resource
// ({"job": {...}}).
func findMember(s *apimodel.Schema, name string, kind apimodel.Kind) ([]string, *apimodel.Schema) {
	if m := s.Prop(name); m != nil && m.Kind() == kind {
		return []string{name}, m
	}
	var (
		path  []string
		found *apimodel.Schema
	)
	for _, p := range s.Properties {
		if p.Schema.Kind() != apimodel.KindStructure {
			continue
		}
		if m := p.Schema.Prop(name); m != nil && m.Kind() == kind {
			if path != nil {
				return nil, nil // ambiguous
			}
			path, found = []string{p.Name, name}, m
		}
	}
	return path, found
}

func lookupPath(v any, path []string) (any, bool) {
	for _, key := range path {
		m, ok := v.(*ojson.Map)
		if !ok {
			return nil, false
		}
		if v, ok = m.Get(key); !ok {
			return nil, false
		}
	}
	return v, true
}

func (a *App) waitCommand(svc *apimodel.Service) *cobra.Command {
	waiters := waitersFor(svc)
	if len(waiters) == 0 || svc.Operation("wait") != nil {
		return nil
	}
	cmd := &cobra.Command{
		Use:                        "wait <waiter>",
		Short:                      "Wait until a resource reaches a state",
		SuggestionsMinimumDistance: 2,
		Long: fmt.Sprintf(`Wait until a resource of the %s service reaches a state, polling it at
regular intervals.

The Hikube API is asynchronous: an operation that creates, updates or deletes
a resource returns immediately and the change is applied in the background.
A waiter blocks until the change is complete, which makes it easy to chain
commands in a script.

The command prints nothing. It exits with status 0 when the state is reached
and with status 255 when the resource fails or the time runs out.`, svc.Title),
		Example: fmt.Sprintf("  hikube %s wait %s --name my-resource", svc.Name, waiters[0].name),
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usagef("the following arguments are required: waiter")
			}
			if args[0] == "help" {
				return cmd.Help()
			}
			return usagef("argument waiter: Invalid choice: %q%s", args[0], suggestions(cmd, args[0]))
		},
	}
	for _, w := range waiters {
		cmd.AddCommand(a.waiterCommand(w))
	}
	return cmd
}

func (a *App) waiterCommand(w *waiter) *cobra.Command {
	var (
		delay       int
		maxAttempts int
		values      = map[string]*paramValue{}
	)
	cmd := &cobra.Command{
		Use:   w.name,
		Short: w.doc,
		Long: w.doc + fmt.Sprintf(`

The resource is read with %s every --delay seconds, at most --max-attempts
times.`, w.get.Name),
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && args[0] == "help" {
				return cmd.Help()
			}
			if len(args) > 0 {
				return usagef("Unknown options: %s", strings.Join(args, ", "))
			}
			if delay < 1 || maxAttempts < 1 {
				return usagef("--delay and --max-attempts must be at least 1")
			}
			input := ojson.NewMap()
			var missing []string
			for _, p := range pathParams(w.get) {
				raw := values[p.Name].raw
				if len(raw) == 0 || raw[len(raw)-1] == "" {
					missing = append(missing, "--"+p.Flag)
					continue
				}
				input.Set(p.Name, raw[len(raw)-1])
			}
			if len(missing) > 0 {
				return usagef("the following arguments are required: %s", strings.Join(missing, ", "))
			}
			s, err := a.newSession()
			if err != nil {
				return err
			}
			return a.runWaiter(cmd.Context(), s, w, input, time.Duration(delay)*time.Second, maxAttempts)
		},
	}
	fs := cmd.Flags()
	fs.SortFlags = false
	for _, p := range pathParams(w.get) {
		v := &paramValue{param: p}
		values[p.Name] = v
		fs.Var(v, p.Flag, p.Schema.Description)
	}
	fs.IntVar(&delay, "delay", 5, "Seconds to wait between two attempts.")
	fs.IntVar(&maxAttempts, "max-attempts", 120, "Number of attempts before giving up.")
	return cmd
}

func (a *App) runWaiter(ctx context.Context, s *session, w *waiter, input *ojson.Map, delay time.Duration, maxAttempts int) error {
	label := strings.ReplaceAll(strings.Title(strings.ReplaceAll(w.name, "-", " ")), " ", "") //nolint:staticcheck // ASCII identifiers only
	failed := func(format string, args ...any) error {
		return failf("Waiter %s failed: %s", label, fmt.Sprintf(format, args...))
	}
	last := "unknown"
	for attempt := 1; ; attempt++ {
		resp, err := s.call(ctx, w.get, input)
		var apiErr *client.APIError
		switch {
		case errors.As(err, &apiErr) && apiErr.NotFound():
			if w.kind == waitGone {
				return nil
			}
			return failed("%s", apiErr.Message)
		case err != nil:
			return err
		}

		switch w.kind {
		case waitStatus:
			v, _ := lookupPath(resp, w.path)
			status := strings.ToLower(scalarString(v))
			last = status
			if status == w.want {
				return nil
			}
			if failedStatuses[status] {
				return failed("the resource is in the %q state%s", status, reasonOf(resp, w.path))
			}
		case waitFlag:
			v, _ := lookupPath(resp, w.path)
			if b, ok := v.(bool); ok && b == w.wantSet {
				return nil
			}
			last = fmt.Sprintf("running=%v", v)
		case waitGone:
			last = "still exists"
		}

		if attempt >= maxAttempts {
			return failed("Max attempts exceeded (last state: %s)", last)
		}
		s.debugf("waiter %s: %s, next attempt in %s (%d/%d)", w.name, last, delay, attempt, maxAttempts)
		if err := a.sleep(ctx, delay); err != nil {
			return err
		}
	}
}

// reasonOf returns the explanation the API gives next to a status, if any.
func reasonOf(resp any, statusPath []string) string {
	parent := statusPath[:len(statusPath)-1]
	for _, key := range []string{"reason", "message"} {
		if v, ok := lookupPath(resp, append(append([]string{}, parent...), key)); ok {
			if text := scalarString(v); text != "" {
				return ": " + text
			}
		}
	}
	return ""
}

func (a *App) sleep(ctx context.Context, d time.Duration) error {
	if a.opts.Sleep != nil {
		return a.opts.Sleep(ctx, d)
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
