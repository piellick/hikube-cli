package cli

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/piellick/hikube-cli/internal/apimodel"
)

// Help pages follow the layout of the AWS CLI manual pages: NAME,
// DESCRIPTION, SYNOPSIS, OPTIONS, GLOBAL OPTIONS, OUTPUT.

const (
	manWidth    = 80
	manIndent   = 7
	manStep     = 3
	maxDocDepth = 8
)

type manPage struct {
	b strings.Builder
}

func (m *manPage) heading(title string) {
	if m.b.Len() > 0 {
		m.b.WriteByte('\n')
	}
	m.b.WriteString(title)
	m.b.WriteByte('\n')
}

func (m *manPage) blank() { m.b.WriteByte('\n') }

// line writes text as is.
func (m *manPage) line(indent int, text string) {
	m.b.WriteString(strings.Repeat(" ", indent))
	m.b.WriteString(text)
	m.b.WriteByte('\n')
}

// text writes prose, wrapping each source line to the page width. Source
// line breaks are kept: API descriptions use them for lists.
func (m *manPage) text(indent int, text string) {
	width := manWidth - indent
	if width < 30 {
		width = 30
	}
	for _, src := range strings.Split(strings.TrimSpace(text), "\n") {
		src = strings.TrimRight(src, " \t")
		if strings.TrimSpace(src) == "" {
			m.blank()
			continue
		}
		hang := ""
		trimmed := strings.TrimLeft(src, " \t")
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			hang = "  "
		}
		for i, l := range wrap(trimmed, width-len(hang)) {
			if i == 0 {
				m.line(indent, l)
			} else {
				m.line(indent, hang+l)
			}
		}
	}
}

func wrap(text string, width int) []string {
	var (
		lines []string
		cur   strings.Builder
		n     int
	)
	for _, word := range strings.Fields(text) {
		w := utf8.RuneCountInString(word)
		if n > 0 && n+1+w > width {
			lines = append(lines, cur.String())
			cur.Reset()
			n = 0
		}
		if n > 0 {
			cur.WriteByte(' ')
			n++
		}
		cur.WriteString(word)
		n += w
	}
	if n > 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

// help is the help function of every command.
func (a *App) help(cmd *cobra.Command, _ []string) {
	var page string
	switch {
	case cmd == a.root:
		page = a.rootHelp()
	case cmd.Annotations[annotationService] != "":
		page = a.serviceHelp(cmd, a.model.Service(cmd.Annotations[annotationService]))
	case cmd.Annotations[annotationOperation] != "":
		page = a.operationHelp(cmd)
	default:
		page = a.genericHelp(cmd)
	}
	_ = a.page([]byte(page), nil)
}

func (a *App) rootHelp() string {
	m := &manPage{}
	m.heading("NAME")
	m.line(manIndent, "hikube -")
	m.heading("DESCRIPTION")
	m.text(manIndent, fmt.Sprintf("The Hikube Command Line Interface is a unified tool to manage the services of the Hikube cloud platform. Its commands are generated from the %s document (version %s) and follow the conventions of the AWS CLI.", a.model.Title, a.model.Version))
	m.heading("SYNOPSIS")
	m.line(manIndent+manStep, "hikube [options] <service> <operation> [parameters]")
	m.blank()
	m.text(manIndent, "Use \"hikube <service> help\" for the operations of a service, and \"hikube <service> <operation> help\" for the parameters of an operation.")
	a.globalOptions(m)
	m.heading("AVAILABLE SERVICES")
	width := 0
	for _, svc := range a.model.Services {
		if len(svc.Name) > width {
			width = len(svc.Name)
		}
	}
	for _, svc := range a.model.Services {
		m.line(manIndent, fmt.Sprintf("o %-*s  %s", width, svc.Name, svc.Title))
	}
	m.heading("OTHER COMMANDS")
	for _, c := range a.root.Commands() {
		if c.Annotations[annotationService] != "" || c.Hidden {
			continue
		}
		m.line(manIndent, fmt.Sprintf("o %-*s  %s", width, c.Name(), c.Short))
	}
	m.heading("CONFIGURATION")
	m.text(manIndent, "Credentials and settings are read from command line options, then from environment variables (HIKUBE_API_KEY, HIKUBE_PROJECT_ID, HIKUBE_PROFILE, HIKUBE_DEFAULT_OUTPUT, HIKUBE_ENDPOINT_URL), then from the profile in ~/.hikube/credentials and ~/.hikube/config. Run \"hikube configure\" to create them.")
	return m.b.String()
}

func (a *App) serviceHelp(cmd *cobra.Command, svc *apimodel.Service) string {
	m := &manPage{}
	m.heading("NAME")
	m.line(manIndent, svc.Name+" -")
	m.heading("DESCRIPTION")
	m.text(manIndent, fmt.Sprintf("%s: the %s service of the Hikube API (%s).", svc.Title, svc.Name, svc.APIVersion))
	m.heading("SYNOPSIS")
	m.line(manIndent+manStep, cmd.CommandPath()+" <operation> [parameters]")
	m.heading("AVAILABLE COMMANDS")
	subs := cmd.Commands()
	width := 0
	for _, c := range subs {
		if !c.Hidden && len(c.Name()) > width {
			width = len(c.Name())
		}
	}
	for _, c := range subs {
		if c.Hidden {
			continue
		}
		m.line(manIndent, strings.TrimRight(fmt.Sprintf("o %-*s  %s", width, c.Name(), c.Short), " "))
	}
	return m.b.String()
}

func (a *App) operationHelp(cmd *cobra.Command) string {
	svc := a.model.Service(cmd.Parent().Annotations[annotationService])
	var op *apimodel.Operation
	for _, candidate := range svc.Operations {
		if candidate.ID == cmd.Annotations[annotationOperation] {
			op = candidate
		}
	}
	m := &manPage{}
	m.heading("NAME")
	m.line(manIndent, op.Name+" -")

	m.heading("DESCRIPTION")
	desc := op.Summary
	if op.Description != "" {
		if desc != "" {
			desc += "\n\n"
		}
		desc += op.Description
	}
	if desc != "" {
		m.text(manIndent, desc)
		m.blank()
	}
	m.text(manIndent, fmt.Sprintf("API call: %s %s", op.Method, op.Path))
	if len(op.Aliases) > 0 {
		m.text(manIndent, "Also available as: "+strings.Join(op.Aliases, ", "))
	}

	m.heading("SYNOPSIS")
	m.line(manIndent+manStep, cmd.CommandPath())
	for _, p := range op.Params {
		usage := "--" + p.Flag + " <value>"
		if p.Schema.Kind() == apimodel.KindBoolean {
			usage = "--" + p.Flag + " | --no-" + p.Flag
		}
		if !p.Required {
			usage = "[" + usage + "]"
		}
		m.line(manIndent+manStep, usage)
	}
	extra := extraFlags(cmd, op)
	for _, f := range extra {
		m.line(manIndent+manStep, "["+flagUsage(f)+"]")
	}

	m.heading("OPTIONS")
	for i, p := range op.Params {
		if i > 0 {
			m.blank()
		}
		m.line(manIndent, fmt.Sprintf("--%s (%s)", p.Flag, p.Schema.TypeName()))
		if p.Schema.Kind() == apimodel.KindBoolean {
			m.line(manIndent, fmt.Sprintf("--no-%s", p.Flag))
		}
		describe(m, p.Schema, manIndent+manStep, true)
		syntax(m, p.Schema)
	}
	for _, f := range extra {
		if len(op.Params) > 0 {
			m.blank()
		}
		m.line(manIndent, fmt.Sprintf("--%s (%s)", f.Name, flagType(f)))
		if f.Usage != "" {
			m.text(manIndent+manStep, f.Usage)
		}
	}

	a.globalOptions(m)

	m.heading("OUTPUT")
	if op.Output == nil || len(op.Output.Properties) == 0 {
		m.line(manIndent, "None")
	} else {
		members(m, op.Output, manIndent, 0, false)
	}
	return m.b.String()
}

// extraFlags returns the options of an operation command that are not API
// parameters: the document input options and those added by extensions.
func extraFlags(cmd *cobra.Command, op *apimodel.Operation) []*pflag.Flag {
	fromModel := map[string]bool{}
	for _, p := range op.Params {
		fromModel[p.Flag] = true
		fromModel["no-"+p.Flag] = true
	}
	var out []*pflag.Flag
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if !fromModel[f.Name] && !f.Hidden && f.Name != "help" {
			out = append(out, f)
		}
	})
	return out
}

func flagUsage(f *pflag.Flag) string {
	if f.Value.Type() == "bool" {
		return "--" + f.Name
	}
	return "--" + f.Name + " <value>"
}

// describe writes the documentation of a value: its description, its
// constraints and, for composite types, its members.
func describe(m *manPage, s *apimodel.Schema, indent int, input bool) {
	if s.Description != "" {
		m.text(indent, s.Description)
	}
	if c := constraints(s); c != "" {
		if s.Description != "" {
			m.blank()
		}
		m.text(indent, c)
	}
	switch s.Kind() {
	case apimodel.KindStructure, apimodel.KindList, apimodel.KindMap:
		if s.Description != "" || constraints(s) != "" {
			m.blank()
		}
		members(m, s, indent, 0, input)
	}
}

func constraints(s *apimodel.Schema) string {
	var parts []string
	if values := enumValues(s); len(values) > 0 {
		parts = append(parts, "Possible values: "+strings.Join(values, ", "))
	}
	switch {
	case s.MinLength != nil && s.MaxLength != nil:
		parts = append(parts, fmt.Sprintf("Length: %d to %d characters", *s.MinLength, *s.MaxLength))
	case s.MinLength != nil:
		parts = append(parts, fmt.Sprintf("Minimum length: %d", *s.MinLength))
	case s.MaxLength != nil:
		parts = append(parts, fmt.Sprintf("Maximum length: %d", *s.MaxLength))
	}
	switch {
	case s.Minimum != nil && s.Maximum != nil:
		parts = append(parts, fmt.Sprintf("Range: %s to %s", bound(*s.Minimum), bound(*s.Maximum)))
	case s.Minimum != nil:
		parts = append(parts, "Minimum: "+bound(*s.Minimum))
	case s.Maximum != nil:
		parts = append(parts, "Maximum: "+bound(*s.Maximum))
	}
	if s.Pattern != "" {
		parts = append(parts, "Pattern: "+s.Pattern)
	}
	if s.Default != nil {
		parts = append(parts, fmt.Sprintf("Default: %v", s.Default))
	}
	if s.Example != nil {
		parts = append(parts, fmt.Sprintf("Example: %v", s.Example))
	}
	return strings.Join(parts, "\n")
}

func bound(f float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.6f", f), "0"), ".")
}

// members documents the inside of a composite value, one level per indent.
func members(m *manPage, s *apimodel.Schema, indent, depth int, input bool) {
	if depth > maxDocDepth {
		return
	}
	member := func(label string, child *apimodel.Schema) {
		m.line(indent, fmt.Sprintf("%s (%s)", label, child.TypeName()))
		if child.Description != "" {
			m.text(indent+manStep, child.Description)
		}
		if c := constraints(child); c != "" {
			m.text(indent+manStep, c)
		}
		members(m, child, indent+manStep, depth+1, input)
	}
	switch s.Kind() {
	case apimodel.KindStructure:
		for i, p := range s.Properties {
			if input && p.Schema.ReadOnly {
				continue
			}
			if i > 0 && depth == 0 {
				m.blank()
			}
			member(p.Name+" ->", p.Schema)
		}
	case apimodel.KindList:
		member("item ->", s.Items)
	case apimodel.KindMap:
		m.line(indent, "key -> (string)")
		member("value ->", s.AdditionalProperties)
	}
}

// syntax shows how to write a composite value on the command line.
func syntax(m *manPage, s *apimodel.Schema) {
	switch s.Kind() {
	case apimodel.KindList:
		if s.Items.Kind() == apimodel.KindString || s.Items.Kind() == apimodel.KindInteger || s.Items.Kind() == apimodel.KindNumber {
			m.blank()
			m.line(manIndent, "Syntax:")
			m.blank()
			m.line(manIndent+manStep, fmt.Sprintf("%[1]s %[1]s ...", `"`+s.Items.TypeName()+`"`))
			return
		}
	case apimodel.KindStructure, apimodel.KindMap:
	case apimodel.KindDocument:
		m.blank()
		m.text(manIndent+manStep, "A free-form JSON value. Pass JSON, or file://path to read it from a file.")
		return
	default:
		return
	}
	if sh := shorthand(s, 0, true); sh != "" {
		m.blank()
		m.line(manIndent, "Shorthand Syntax:")
		m.blank()
		for _, l := range wrapLong(sh, manWidth-manIndent-manStep) {
			m.line(manIndent+manStep, l)
		}
	}
	m.blank()
	m.line(manIndent, "JSON Syntax:")
	m.blank()
	for _, l := range strings.Split(jsonSyntax(s, 0), "\n") {
		m.line(manIndent+manStep, l)
	}
}

// wrapLong breaks a long token after commas so that it fits the page.
func wrapLong(s string, width int) []string {
	var lines []string
	for len(s) > width {
		cut := strings.LastIndex(s[:width], ",")
		if cut <= 0 {
			break
		}
		lines = append(lines, s[:cut+1])
		s = s[cut+1:]
	}
	return append(lines, s)
}

// shorthand renders the shorthand form of a value. It returns "" when the
// value holds a free-form document, which only JSON can express.
func shorthand(s *apimodel.Schema, depth int, top bool) string {
	if depth > maxDocDepth {
		return ""
	}
	switch s.Kind() {
	case apimodel.KindStructure:
		var parts []string
		for _, p := range s.Properties {
			if p.Schema.ReadOnly {
				continue
			}
			v := shorthand(p.Schema, depth+1, false)
			if v == "" {
				return ""
			}
			parts = append(parts, p.Name+"="+v)
		}
		body := strings.Join(parts, ",")
		if top {
			return body
		}
		return "{" + body + "}"
	case apimodel.KindMap:
		v := shorthand(s.AdditionalProperties, depth+1, false)
		if v == "" {
			return ""
		}
		body := "KeyName1=" + v + ",KeyName2=" + v
		if top {
			return body
		}
		return "{" + body + "}"
	case apimodel.KindList:
		if top {
			// Each command line value is one element, written bare.
			v := shorthand(s.Items, depth+1, true)
			if v == "" {
				return ""
			}
			return v + " ..."
		}
		v := shorthand(s.Items, depth+1, false)
		if v == "" {
			return ""
		}
		return "[" + v + "," + v + "]"
	case apimodel.KindDocument:
		return ""
	}
	return s.TypeName()
}

func jsonSyntax(s *apimodel.Schema, depth int) string {
	pad := strings.Repeat("  ", depth)
	if depth > maxDocDepth {
		return "..."
	}
	switch s.Kind() {
	case apimodel.KindStructure:
		var lines []string
		for _, p := range s.Properties {
			if p.Schema.ReadOnly {
				continue
			}
			lines = append(lines, fmt.Sprintf("%s  %q: %s", pad, p.Name, jsonSyntax(p.Schema, depth+1)))
		}
		return "{\n" + strings.Join(lines, ",\n") + "\n" + pad + "}"
	case apimodel.KindMap:
		return fmt.Sprintf("{\n%s  \"KeyName\": %s\n%s  ...\n%s}", pad, jsonSyntax(s.AdditionalProperties, depth+1), pad, pad)
	case apimodel.KindList:
		return fmt.Sprintf("[\n%s  %s\n%s  ...\n%s]", pad, jsonSyntax(s.Items, depth+1), pad, pad)
	case apimodel.KindString:
		if values := enumValues(s); len(values) > 0 {
			quoted := make([]string, len(values))
			for i, v := range values {
				quoted[i] = fmt.Sprintf("%q", v)
			}
			return strings.Join(quoted, "|")
		}
		return `"` + s.TypeName() + `"`
	case apimodel.KindBoolean:
		return "true|false"
	case apimodel.KindDocument:
		return "{...}"
	}
	return s.TypeName()
}

func (a *App) globalOptions(m *manPage) {
	m.heading("GLOBAL OPTIONS")
	first := true
	a.root.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		if !first {
			m.blank()
		}
		first = false
		m.line(manIndent, fmt.Sprintf("--%s (%s)", f.Name, flagType(f)))
		if f.Usage != "" {
			m.text(manIndent+manStep, f.Usage)
		}
	})
}

// flagType names the type of a hand-written option with the vocabulary used
// for the parameters of the API.
func flagType(f *pflag.Flag) string {
	switch kind := f.Value.Type(); kind {
	case "bool":
		return "boolean"
	case "int":
		return "integer"
	default:
		return kind
	}
}

// reflow joins the hand-wrapped lines of each paragraph so that the text can
// be wrapped again to the page width. List items stay on their own lines.
func reflow(text string) string {
	var out, para []string
	flush := func() {
		if len(para) > 0 {
			out = append(out, strings.Join(para, " "))
			para = nil
		}
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			flush()
			out = append(out, "")
		case strings.HasPrefix(trimmed, "- "):
			flush()
			out = append(out, trimmed)
		default:
			para = append(para, trimmed)
		}
	}
	flush()
	return strings.Join(out, "\n")
}

// synopsis is the usage line of a hand-written command.
func synopsis(cmd *cobra.Command) string {
	line := cmd.CommandPath()
	if _, args, found := strings.Cut(cmd.Use, " "); found {
		line += " " + args
	}
	hasSubcommands := false
	for _, c := range cmd.Commands() {
		if !c.Hidden && c.Name() != "help" {
			hasSubcommands = true
		}
	}
	if hasSubcommands {
		line += " [<subcommand>]"
	}
	if cmd.LocalFlags().HasAvailableFlags() {
		line += " [options]"
	}
	return line
}

// genericHelp documents the hand-written commands (configure, wait, ...).
func (a *App) genericHelp(cmd *cobra.Command) string {
	m := &manPage{}
	m.heading("NAME")
	m.line(manIndent, cmd.Name()+" -")
	m.heading("DESCRIPTION")
	desc := cmd.Long
	if desc == "" {
		desc = cmd.Short
	}
	m.text(manIndent, reflow(desc))
	m.heading("SYNOPSIS")
	m.line(manIndent+manStep, synopsis(cmd))

	var subs []*cobra.Command
	for _, c := range cmd.Commands() {
		if !c.Hidden && c.Name() != "help" {
			subs = append(subs, c)
		}
	}
	if len(subs) > 0 {
		m.heading("AVAILABLE COMMANDS")
		sort.Slice(subs, func(i, j int) bool { return subs[i].Name() < subs[j].Name() })
		width := 0
		for _, c := range subs {
			if len(c.Name()) > width {
				width = len(c.Name())
			}
		}
		for _, c := range subs {
			m.line(manIndent, strings.TrimRight(fmt.Sprintf("o %-*s  %s", width, c.Name(), c.Short), " "))
		}
	}

	var flags []*pflag.Flag
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden && f.Name != "help" {
			flags = append(flags, f)
		}
	})
	if len(flags) > 0 {
		m.heading("OPTIONS")
		for i, f := range flags {
			if i > 0 {
				m.blank()
			}
			m.line(manIndent, fmt.Sprintf("--%s (%s)", f.Name, flagType(f)))
			if f.Usage != "" {
				m.text(manIndent+manStep, f.Usage)
			}
		}
	}
	if cmd.Example != "" {
		m.heading("EXAMPLES")
		for _, l := range strings.Split(strings.Trim(cmd.Example, "\n"), "\n") {
			m.line(manIndent, l)
		}
	}
	a.globalOptions(m)
	return m.b.String()
}
