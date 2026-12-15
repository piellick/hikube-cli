package cli

import (
	"context"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
	"github.com/piellick/hikube-cli/internal/output"
	"github.com/piellick/hikube-cli/internal/params"
)

const (
	flagInputJSON = "cli-input-json"
	flagInputYAML = "cli-input-yaml"
	flagSkeleton  = "generate-cli-skeleton"

	annotationService   = "hikube/service"
	annotationOperation = "hikube/operation"
)

// paramValue collects the raw values given to an operation option. They are
// parsed once all options are known, against the schema of the parameter.
type paramValue struct {
	param *apimodel.Param
	raw   []string
}

func (v *paramValue) String() string     { return strings.Join(v.raw, " ") }
func (v *paramValue) Set(s string) error { v.raw = append(v.raw, s); return nil }
func (v *paramValue) Type() string       { return v.param.Schema.TypeName() }

// takesSeveralValues reports whether an option accepts `--opt a b c`.
func takesSeveralValues(f *pflag.Flag) bool {
	pv, ok := f.Value.(*paramValue)
	if !ok {
		return false
	}
	kind := pv.param.Schema.Kind()
	return kind == apimodel.KindList || kind == apimodel.KindMap
}

func isSkeletonKind(s string) bool {
	return s == "input" || s == "yaml-input" || s == "output"
}

// extension adds behaviour to a generated operation command.
type extension struct {
	// flags registers extra options.
	flags func(fs *pflag.FlagSet)
	// after runs once the operation has succeeded and its response has been
	// printed.
	after func(ctx context.Context, s *session, cmd *cobra.Command, input *ojson.Map, response any) error
}

type opCommand struct {
	app       *App
	op        *apimodel.Operation
	values    map[string]*paramValue
	inputJSON string
	inputYAML string
	skeleton  string
	ext       *extension
	pages     *paginator
}

// operationCommand builds `hikube <service> <operation>` from the model.
func (a *App) operationCommand(op *apimodel.Operation) *cobra.Command {
	oc := &opCommand{app: a, op: op, values: map[string]*paramValue{}}
	cmd := &cobra.Command{
		Use:         op.Name,
		Aliases:     op.Aliases,
		Short:       firstLine(op.Summary),
		Args:        cobra.ArbitraryArgs,
		RunE:        oc.run,
		Annotations: map[string]string{annotationOperation: op.ID},
	}
	fs := cmd.Flags()
	fs.SortFlags = false
	// Booleans come as a --flag / --no-flag pair. The negative forms are
	// registered last so that they can never shadow a real parameter.
	for _, p := range op.Params {
		if p.Schema.Kind() == apimodel.KindBoolean {
			fs.Bool(p.Flag, false, p.Schema.Description)
			continue
		}
		v := &paramValue{param: p}
		oc.values[p.Name] = v
		fs.Var(v, p.Flag, p.Schema.Description)
		if values := enumValues(p.Schema); len(values) > 0 {
			_ = cmd.RegisterFlagCompletionFunc(p.Flag, func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
				return values, cobra.ShellCompDirectiveNoFileComp
			})
		}
	}
	for _, p := range op.Params {
		if p.Schema.Kind() == apimodel.KindBoolean && fs.Lookup("no-"+p.Flag) == nil {
			fs.Bool("no-"+p.Flag, false, "")
		}
	}
	// The options every operation has. A parameter of the same name, should
	// the API ever define one, takes precedence.
	if fs.Lookup(flagInputJSON) == nil {
		fs.StringVar(&oc.inputJSON, flagInputJSON, "", "Read the parameters from a JSON document that follows the format of --generate-cli-skeleton. Options given on the command line override its values. Accepts file://path.")
	}
	if fs.Lookup(flagInputYAML) == nil {
		fs.StringVar(&oc.inputYAML, flagInputYAML, "", "Same as --cli-input-json, with a YAML document.")
	}
	if fs.Lookup(flagSkeleton) == nil {
		fs.StringVar(&oc.skeleton, flagSkeleton, "", "Print a skeleton without sending a request: \"input\" (the default) prints a JSON document to fill in and pass to --cli-input-json, \"yaml-input\" the same in YAML for --cli-input-yaml, \"output\" a sample of the response.")
		fs.Lookup(flagSkeleton).NoOptDefVal = "input"
		_ = cmd.RegisterFlagCompletionFunc(flagSkeleton, func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return []string{"input", "yaml-input", "output"}, cobra.ShellCompDirectiveNoFileComp
		})
	}

	if p := paginatorFor(op); p != nil {
		oc.pages = p
		p.flags(fs, paramFlag(op, p.tokenParam))
	}

	if ext := a.extensionFor(op); ext != nil {
		oc.ext = ext
		if ext.flags != nil {
			ext.flags(fs)
		}
	}
	return cmd
}

func enumValues(s *apimodel.Schema) []string {
	var out []string
	for _, v := range s.Enum {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func (oc *opCommand) run(cmd *cobra.Command, args []string) error {
	if len(args) == 1 && args[0] == "help" {
		return cmd.Help()
	}
	if len(args) > 0 {
		return usagef("Unknown options: %s", strings.Join(args, ", "))
	}
	if oc.skeleton != "" {
		return oc.printSkeleton()
	}
	s, err := oc.app.newSession()
	if err != nil {
		return err
	}
	input, err := oc.input(cmd, s.validate)
	if err != nil {
		return err
	}
	var response any
	if oc.pages != nil {
		response, err = oc.pages.call(cmd.Context(), s, oc.op, input)
	} else {
		response, err = s.call(cmd.Context(), oc.op, input)
	}
	if err != nil {
		return err
	}
	// The response is printed before any extension runs: some responses
	// carry secrets the API returns only once.
	if err := s.print(oc.op.APIName, response); err != nil {
		return err
	}
	if oc.ext != nil && oc.ext.after != nil {
		return oc.ext.after(cmd.Context(), s, cmd, input, response)
	}
	return nil
}

func (oc *opCommand) printSkeleton() error {
	var (
		v      any
		format = output.FormatJSON
	)
	switch oc.skeleton {
	case "input":
		v = params.InputSkeleton(oc.op)
	case "yaml-input":
		v, format = params.InputSkeleton(oc.op), output.FormatYAML
	case "output":
		v = params.Skeleton(oc.op.Output)
	default:
		return usagef("argument --%s: Invalid choice: %q (choose from input, yaml-input, output)", flagSkeleton, oc.skeleton)
	}
	if err := output.Write(oc.app.opts.Stdout, format, oc.op.APIName, v); err != nil {
		return failf("%v", err)
	}
	return nil
}

// input assembles the typed input of the operation: the --cli-input-json or
// --cli-input-yaml document first, then the options, which take precedence.
func (oc *opCommand) input(cmd *cobra.Command, validate bool) (*ojson.Map, error) {
	fs := cmd.Flags()
	// A document member that an option replaces is not read at all: a skeleton
	// still holding `name: ""` works with --name.
	replaced := func(p *apimodel.Param) bool {
		if p.Schema.Kind() == apimodel.KindBoolean {
			return fs.Changed(p.Flag) || fs.Changed("no-"+p.Flag)
		}
		return len(oc.values[p.Name].raw) > 0
	}
	input, problems, err := oc.documentInput(validate, replaced)
	if err != nil {
		return nil, err
	}

	for _, p := range oc.op.Params {
		if p.Schema.Kind() == apimodel.KindBoolean {
			yes, no := fs.Changed(p.Flag), fs.Changed("no-"+p.Flag)
			switch {
			case yes && no:
				return nil, usagef("argument --%s: not allowed with argument --no-%s", p.Flag, p.Flag)
			case yes:
				b, _ := fs.GetBool(p.Flag)
				input.Set(p.Name, b)
			case no:
				if b, err := fs.GetBool("no-" + p.Flag); err == nil {
					input.Set(p.Name, !b)
				}
			}
			continue
		}
		pv := oc.values[p.Name]
		if len(pv.raw) == 0 {
			continue
		}
		v, found, err := params.FromArgs(p.Schema, pv.raw, validate, p.Name)
		if err != nil {
			return nil, usagef("Error parsing parameter '--%s': %v", p.Flag, err)
		}
		problems = append(problems, found...)
		input.Set(p.Name, v)
	}

	var missing []string
	for _, p := range oc.op.Params {
		if p.Required && !input.Has(p.Name) {
			missing = append(missing, "--"+p.Flag)
		}
	}
	if len(missing) > 0 {
		return nil, usagef("the following arguments are required: %s", strings.Join(missing, ", "))
	}
	if len(problems) > 0 {
		return nil, &params.ValidationError{Problems: problems}
	}
	return input, nil
}

func (oc *opCommand) documentInput(validate bool, replaced func(*apimodel.Param) bool) (*ojson.Map, []string, error) {
	input := ojson.NewMap()
	if oc.inputJSON == "" && oc.inputYAML == "" {
		return input, nil, nil
	}
	if oc.inputJSON != "" && oc.inputYAML != "" {
		return nil, nil, usagef("argument --%s: not allowed with argument --%s", flagInputYAML, flagInputJSON)
	}
	flag, raw, decode := flagInputJSON, oc.inputJSON, ojson.Decode
	if oc.inputYAML != "" {
		flag, raw, decode = flagInputYAML, oc.inputYAML, output.DecodeYAML
	}
	text, err := params.LoadValue(raw)
	if err != nil {
		return nil, nil, usagef("%v", err)
	}
	decoded, err := decode([]byte(text))
	if err != nil {
		return nil, nil, usagef("Invalid document for --%s: %v", flag, err)
	}
	doc, ok := decoded.(*ojson.Map)
	if !ok {
		return nil, nil, usagef("Invalid document for --%s: expected an object keyed by parameter names", flag)
	}
	strict := &params.Coercer{Validate: validate}
	for _, key := range doc.Keys() {
		p := oc.op.Param(key)
		if p == nil {
			return nil, nil, usagef("Unknown parameter in --%s: %q, must be one of: %s", flag, key, strings.Join(oc.op.ParamNames(), ", "))
		}
		if replaced(p) {
			continue
		}
		raw, _ := doc.Get(key)
		v, err := strict.Coerce(p.Schema, raw, p.Name)
		if err != nil {
			return nil, nil, usagef("Error parsing --%s: %v", flag, err)
		}
		input.Set(p.Name, v)
	}
	return input, strict.Problems(), nil
}

// findOperation returns an operation of the model by service and API name.
func (a *App) findOperation(service, apiName string) (*apimodel.Operation, error) {
	svc := a.model.Service(service)
	if svc == nil {
		return nil, failf("the API model has no %q service", service)
	}
	op := svc.OperationByAPIName(apiName)
	if op == nil {
		return nil, failf("the API model has no %s operation in the %q service", apiName, service)
	}
	return op, nil
}
