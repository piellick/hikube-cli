// Package cli builds the hikube command tree from the API model and runs it.
//
// The command grammar, the global options, the configuration files, the
// output formats and the exit codes deliberately mirror the AWS CLI:
//
//	hikube [global options] <service> <operation> [parameters]
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/client"
	"github.com/piellick/hikube-cli/internal/config"
	"github.com/piellick/hikube-cli/internal/output"
	"github.com/piellick/hikube-cli/internal/params"
	"github.com/piellick/hikube-cli/internal/version"
)

// Exit codes, identical to those of the AWS CLI v2.
const (
	ExitOK          = 0
	ExitInterrupted = 130
	ExitUsage       = 252 // invalid command line
	ExitConfig      = 253 // invalid or missing configuration
	ExitService     = 254 // the API returned an error
	ExitFailure     = 255 // anything else
)

// Options describes the process environment. The zero value of each field
// selects the real one, so tests only set what they replace.
type Options struct {
	Args      []string
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	LookupEnv func(string) (string, bool)
	HomeDir   string
	// StdoutIsTerminal enables the pager; StdinIsTerminal hides typed secrets.
	StdoutIsTerminal bool
	StdinIsTerminal  bool
	// Sleep replaces waiting between polls and retries.
	Sleep func(ctx context.Context, d time.Duration) error
}

// App is one invocation of the command line.
type App struct {
	opts    Options
	model   *apimodel.Model
	root    *cobra.Command
	globals globalOptions
}

type globalOptions struct {
	debug          bool
	endpointURL    string
	noVerifySSL    bool
	allowHTTP      bool
	output         string
	query          string
	profile        string
	projectID      string
	noPager        bool
	readTimeout    int
	connectTimeout int
	caBundle       string
}

// Run executes the command line and returns the process exit code.
func Run(ctx context.Context, opts Options) int {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.LookupEnv == nil {
		opts.LookupEnv = os.LookupEnv
	}

	model, err := apimodel.Load()
	if err != nil {
		fmt.Fprintf(opts.Stderr, "hikube: internal error: %v\n", err)
		return ExitFailure
	}
	app := &App{opts: opts, model: model}
	app.root = app.rootCommand()
	app.root.SetArgs(app.expandArgs(opts.Args))
	app.root.SetIn(opts.Stdin)
	app.root.SetOut(opts.Stdout)
	app.root.SetErr(opts.Stderr)

	err = app.root.ExecuteContext(ctx)
	return app.report(ctx, err)
}

func (a *App) rootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:                        "hikube",
		Short:                      "Command line interface for the Hikube cloud platform",
		SuggestionsMinimumDistance: 2,
		Version:                    version.String(a.model.Version),
		SilenceUsage:               true,
		SilenceErrors:              true,
		Args:                       cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usagef("the following arguments are required: service")
			}
			return usagef("argument service: Invalid choice: %q%s", args[0], suggestions(cmd, args[0]))
		},
	}
	root.SetVersionTemplate("{{.Version}}\n")
	root.CompletionOptions.HiddenDefaultCmd = false
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &usageError{msg: err.Error()}
	})

	g := &a.globals
	pf := root.PersistentFlags()
	pf.SortFlags = false
	pf.BoolVar(&g.debug, "debug", false, "Turn on debug logging: configuration sources, requests and responses are written to stderr. The API key and the fields that look like secrets (passwords, tokens, keys, kubeconfigs) are masked. Review the log all the same before sharing it.")
	pf.StringVar(&g.endpointURL, "endpoint-url", "", "Override the API endpoint, for example to target a private or staging platform. It must be an https URL, unless it points to localhost or --allow-http is given.")
	pf.BoolVar(&g.noVerifySSL, "no-verify-ssl", false, "Do not verify the TLS certificate of the endpoint. By default certificates are always verified.")
	pf.BoolVar(&g.allowHTTP, "allow-http", false, "Accept an endpoint that uses plain HTTP on another machine. The API key is then sent unencrypted. Plain HTTP is always accepted for localhost.")
	pf.StringVar(&g.output, "output", "", "The formatting style of the command output: json, yaml, text or table.")
	pf.StringVar(&g.query, "query", "", "A JMESPath query to filter the response data.")
	pf.StringVar(&g.profile, "profile", "", "Use a specific profile from your configuration files.")
	pf.StringVar(&g.projectID, "project-id", "", "The project (UUID) to operate on. Overrides the project of the profile.")
	pf.StringVar(&g.caBundle, "ca-bundle", "", "A file of additional certificate authorities (PEM) to trust when verifying TLS certificates.")
	pf.IntVar(&g.readTimeout, "cli-read-timeout", 60, "The maximum time to wait for a response, in seconds. 0 waits indefinitely.")
	pf.IntVar(&g.connectTimeout, "cli-connect-timeout", 60, "The maximum time to wait for a connection, in seconds. 0 waits indefinitely.")
	pf.BoolVar(&g.noPager, "no-cli-pager", false, "Disable the pager for the output of this command.")

	_ = root.RegisterFlagCompletionFunc("output", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return output.Formats(), cobra.ShellCompDirectiveNoFileComp
	})
	_ = root.RegisterFlagCompletionFunc("profile", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		cfg, err := a.loadConfig()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return cfg.Profiles(), cobra.ShellCompDirectiveNoFileComp
	})

	root.SetHelpFunc(a.help)

	services := &cobra.Group{ID: "services", Title: "Services"}
	root.AddGroup(services)
	for _, svc := range a.model.Services {
		cmd := a.serviceCommand(svc)
		cmd.GroupID = services.ID
		root.AddCommand(cmd)
	}
	root.AddCommand(a.configureCommand())
	return root
}

// serviceCommand builds `hikube <service>` and its operations.
func (a *App) serviceCommand(svc *apimodel.Service) *cobra.Command {
	cmd := &cobra.Command{
		Use:                        svc.Name,
		Short:                      svc.Title,
		SuggestionsMinimumDistance: 2,
		Args:                       cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usagef("the following arguments are required: operation")
			}
			if args[0] == "help" {
				return cmd.Help()
			}
			return usagef("argument operation: Invalid choice: %q%s", args[0], suggestions(cmd, args[0]))
		},
	}
	cmd.Annotations = map[string]string{annotationService: svc.Name}
	for _, op := range svc.Operations {
		cmd.AddCommand(a.operationCommand(op))
	}
	for _, extra := range a.serviceExtras(svc) {
		cmd.AddCommand(extra)
	}
	return cmd
}

func suggestions(cmd *cobra.Command, typed string) string {
	found := cmd.SuggestionsFor(typed)
	if len(found) == 0 {
		return ""
	}
	return "\n\nDid you mean:\n\n  " + strings.Join(found, "\n  ")
}

// expandArgs rewrites the command line so that pflag accepts the AWS CLI
// conventions it does not know:
//
//	--ssh-keys k1 k2             several values after one list option
//	--generate-cli-skeleton output    an optional value separated by a space
//
// Values are attached with "=" so that they are never mistaken for options.
func (a *App) expandArgs(args []string) []string {
	if len(args) > 0 && strings.HasPrefix(args[0], "__complete") {
		return args
	}
	target, _, err := a.root.Find(args)
	if err != nil || target == nil {
		return args
	}
	lookup := func(name string) *pflag.Flag {
		if f := target.Flags().Lookup(name); f != nil {
			return f
		}
		return a.root.PersistentFlags().Lookup(name)
	}

	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			out = append(out, args[i:]...)
			break
		}
		if !isOption(tok) || strings.Contains(tok, "=") {
			out = append(out, tok)
			continue
		}
		f := lookup(tok[2:])
		switch {
		case f == nil:
			out = append(out, tok)
		case f.NoOptDefVal != "":
			// A boolean, or an option whose value is optional.
			if f.Name == flagSkeleton && i+1 < len(args) && isSkeletonKind(args[i+1]) {
				out = append(out, tok+"="+args[i+1])
				i++
			} else {
				out = append(out, tok)
			}
		case !takesSeveralValues(f):
			out = append(out, tok)
			if i+1 < len(args) {
				out = append(out, args[i+1])
				i++
			}
		default:
			end := i + 1
			for end < len(args) && !isOption(args[end]) {
				end++
			}
			if end == i+1 {
				out = append(out, tok) // no value: pflag reports the error
				continue
			}
			for _, v := range args[i+1 : end] {
				out = append(out, tok+"="+v)
			}
			i = end - 1
		}
	}
	return out
}

func isOption(tok string) bool {
	return len(tok) > 2 && strings.HasPrefix(tok, "--") && tok[2] != '-'
}

// usageError is an invalid command line (exit code 252).
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// configError is a missing or invalid configuration (exit code 253).
type configError struct{ msg string }

func (e *configError) Error() string { return e.msg }

func configf(format string, args ...any) error {
	return &configError{msg: fmt.Sprintf(format, args...)}
}

// failure is any other error (exit code 255).
type failure struct{ err error }

func (e *failure) Error() string { return e.err.Error() }
func (e *failure) Unwrap() error { return e.err }

func failf(format string, args ...any) error {
	return &failure{err: fmt.Errorf(format, args...)}
}

const usageText = `
usage: hikube [options] <service> <operation> [parameters]
To see help text, you can run:

  hikube help
  hikube <service> help
  hikube <service> <operation> help

`

// report prints the error of a command, if any, and maps it to an exit code.
func (a *App) report(ctx context.Context, err error) int {
	if err == nil {
		return ExitOK
	}
	stderr := a.opts.Stderr
	var (
		usage      *usageError
		validation *params.ValidationError
		cfgErr     *configError
		apiErr     *client.APIError
		transport  *client.TransportError
		redirect   *client.RedirectError
		fail       *failure
	)
	var silent *exitError
	switch {
	case errors.As(err, &silent):
		return silent.code
	case errors.Is(err, context.Canceled) || ctx.Err() != nil:
		return ExitInterrupted
	case errors.As(err, &usage):
		fmt.Fprintf(stderr, "%shikube: error: %s\n\n", usageText, usage.msg)
		return ExitUsage
	case errors.As(err, &validation):
		fmt.Fprintf(stderr, "\n%s\n", validation.Error())
		return ExitUsage
	case errors.As(err, &cfgErr):
		fmt.Fprintf(stderr, "\n%s\n", cfgErr.msg)
		return ExitConfig
	case errors.As(err, &apiErr):
		fmt.Fprintf(stderr, "\n%s\n", apiErr.Error())
		if apiErr.RequestID != "" {
			fmt.Fprintf(stderr, "Request ID: %s\n", apiErr.RequestID)
		}
		if hint := errorHint(apiErr); hint != "" {
			fmt.Fprintf(stderr, "\n%s\n", hint)
		}
		return ExitService
	case errors.As(err, &transport):
		fmt.Fprintf(stderr, "\n%s\n", transport.Error())
		return ExitFailure
	case errors.As(err, &redirect):
		fmt.Fprintf(stderr, "\n%s\n", redirect.Error())
		return ExitFailure
	case errors.As(err, &fail):
		fmt.Fprintf(stderr, "\n%s\n", fail.Error())
		return ExitFailure
	}
	// What remains comes from cobra itself: unknown commands and the like.
	fmt.Fprintf(stderr, "%shikube: error: %s\n\n", usageText, err.Error())
	return ExitUsage
}

// errorHint adds what the API message cannot know: how this CLI is configured.
func errorHint(e *client.APIError) string {
	switch e.Code {
	case client.CodePermissionDenied:
		return "The API returns this error for a missing, invalid or expired API key, a key that belongs to\n" +
			"another project, and a key whose scope does not allow the operation (read, write, admin).\n" +
			"Run \"hikube configure list\" to see which key and project are in use."
	case client.CodeRateLimited:
		return "The request rate limit was reached and retries were exhausted. Wait a few seconds, or raise\n" +
			"max_attempts in your profile."
	}
	return ""
}

func (a *App) loadConfig() (*config.Config, error) {
	cfg, err := config.Load(config.Options{
		Profile:   a.globals.profile,
		LookupEnv: a.opts.LookupEnv,
		HomeDir:   a.opts.HomeDir,
	})
	if err != nil {
		return nil, configf("%v", err)
	}
	return cfg, nil
}
