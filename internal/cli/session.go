package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/client"
	"github.com/piellick/hikube-cli/internal/config"
	"github.com/piellick/hikube-cli/internal/ojson"
	"github.com/piellick/hikube-cli/internal/output"
	"github.com/piellick/hikube-cli/internal/version"
)

// session holds what a command needs to talk to the API and print the answer:
// the resolved configuration, the output settings and the API client.
type session struct {
	app      *App
	cfg      *config.Config
	format   string
	query    *output.Query
	validate bool
	debug    io.Writer
	api      *client.Client
}

// newSession resolves everything that can be checked before any request is
// sent, so that a typo in --query or --output fails fast.
func (a *App) newSession() (*session, error) {
	cfg, err := a.loadConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.ProfileExists() {
		return nil, configf("The config profile (%s) could not be found", cfg.Profile)
	}
	s := &session{app: a, cfg: cfg, format: output.FormatJSON, validate: cfg.ParameterValidation()}
	if a.globals.debug {
		s.debug = a.opts.Stderr
	}

	if out := cfg.Lookup(config.KeyOutput, a.globals.output); out.IsSet() {
		if !output.ValidFormat(out.Value) {
			msg := fmt.Sprintf("Invalid choice: %q (choose from %s)", out.Value, strings.Join(output.Formats(), ", "))
			if out.Source == config.SourceFlag {
				return nil, usagef("argument --output: %s", msg)
			}
			return nil, configf("Unknown output format from %s. %s", out.Location, msg)
		}
		s.format = out.Value
	}
	if a.globals.query != "" {
		if s.query, err = output.CompileQuery(a.globals.query); err != nil {
			return nil, usagef("%v", err)
		}
	}
	s.debugf("%s", version.String(a.model.Version))
	s.debugf("profile: %s (%s)", cfg.Profile, cfg.ProfileSource.Source)
	return s, nil
}

func (s *session) debugf(format string, args ...any) {
	if s.debug != nil {
		fmt.Fprintf(s.debug, "* "+format+"\n", args...)
	}
}

// client returns the API client, resolving the credentials on first use.
func (s *session) client() (*client.Client, error) {
	if s.api != nil {
		return s.api, nil
	}
	g := &s.app.globals
	key := s.cfg.Lookup(config.KeyAPIKey, "")
	if !key.IsSet() {
		return nil, configf("Unable to locate credentials. You can configure credentials by running \"hikube configure\".")
	}
	endpoint := s.cfg.Endpoint(g.endpointURL)
	if err := client.ValidateEndpoint(endpoint.Value, g.allowHTTP); err != nil {
		var insecure *client.InsecureEndpointError
		if errors.As(err, &insecure) {
			return nil, configf("%v Use an https:// URL, or add --allow-http to accept the risk. This endpoint comes from %s.", err, origin(endpoint))
		}
		return nil, configf("%v", err)
	}
	attempts, err := s.cfg.MaxAttempts()
	if err != nil {
		return nil, configf("%v", err)
	}
	if g.readTimeout < 0 || g.connectTimeout < 0 {
		return nil, usagef("timeouts must not be negative")
	}
	httpClient, err := client.NewHTTPClient(client.TransportOptions{
		ConnectTimeout: time.Duration(g.connectTimeout) * time.Second,
		ReadTimeout:    time.Duration(g.readTimeout) * time.Second,
		CABundle:       s.cfg.Lookup(config.KeyCABundle, g.caBundle).Value,
		Insecure:       g.noVerifySSL,
	})
	if err != nil {
		return nil, configf("%v", err)
	}
	s.debugf("endpoint: %s (%s)", endpoint.Value, endpoint.Source)
	s.debugf("api key: %s (%s)", client.RedactKey(key.Value), key.Location)
	s.api = &client.Client{
		Endpoint:    endpoint.Value,
		AllowHTTP:   g.allowHTTP,
		APIKey:      key.Value,
		UserAgent:   version.UserAgent(),
		MaxAttempts: attempts,
		HTTP:        httpClient,
		Debug:       s.debug,
		Sleep:       s.app.opts.Sleep,
	}
	return s.api, nil
}

// origin says in words where a setting was found.
func origin(v config.Value) string {
	switch v.Source {
	case config.SourceFlag:
		return "the command line"
	case config.SourceEnv:
		return "the " + v.Location + " environment variable"
	case config.SourceConfig, config.SourceCredentials:
		return v.Location
	}
	return "the defaults"
}

// project returns the project the command operates on.
func (s *session) project() (string, error) {
	p := s.cfg.Lookup(config.KeyProjectID, s.app.globals.projectID)
	if !p.IsSet() {
		return "", configf("You must specify a project. Use --project-id, set %s, or run \"hikube configure\".", config.EnvProjectID)
	}
	return p.Value, nil
}

// call invokes an operation with typed input (keyed by API parameter names)
// and returns the decoded response.
func (s *session) call(ctx context.Context, op *apimodel.Operation, input *ojson.Map) (any, error) {
	api, err := s.client()
	if err != nil {
		return nil, err
	}
	path := op.Path
	if op.ProjectScoped {
		project, err := s.project()
		if err != nil {
			return nil, err
		}
		path = strings.ReplaceAll(path, "{"+apimodel.ProjectParam+"}", url.PathEscape(project))
	}

	query := url.Values{}
	fields := ojson.NewMap()
	var whole any
	for _, p := range op.Params {
		v, ok := input.Get(p.Name)
		switch p.In {
		case apimodel.InPath:
			text := scalarString(v)
			if !ok || text == "" {
				return nil, usagef("the following arguments are required: --%s", p.Flag)
			}
			path = strings.ReplaceAll(path, "{"+p.Name+"}", url.PathEscape(text))
		case apimodel.InQuery:
			if !ok {
				continue
			}
			if list, isList := v.([]any); isList {
				for _, item := range list {
					query.Add(p.Name, scalarString(item))
				}
			} else {
				query.Set(p.Name, scalarString(v))
			}
		case apimodel.InBody:
			if !ok {
				continue
			}
			if op.Body.Kind() == apimodel.KindStructure {
				fields.Set(p.Name, v)
			} else {
				whole = v
			}
		}
	}

	var body []byte
	if op.HasBody {
		var payload any = fields
		if op.Body.Kind() != apimodel.KindStructure {
			payload = whole
		}
		if body, err = ojson.Marshal(payload, ""); err != nil {
			return nil, failf("encode the request: %v", err)
		}
	}

	resp, err := api.Do(ctx, &client.Request{
		Operation: op.APIName,
		Method:    op.Method,
		Path:      path,
		Query:     query,
		Body:      body,
	})
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(resp.Body)) == 0 {
		return ojson.NewMap(), nil
	}
	decoded, err := ojson.Decode(resp.Body)
	if err != nil {
		return nil, failf("the API returned a response that is not valid JSON: %v", err)
	}
	return output.Normalize(decoded, op.Output), nil
}

func scalarString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "true"
		}
		return "false"
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// print applies --query and writes the response in the selected format,
// through the pager when stdout is a terminal.
func (s *session) print(title string, v any) error {
	if s.query != nil {
		filtered, err := s.query.Apply(v)
		if err != nil {
			return failf("%v", err)
		}
		v = filtered
	} else if output.IsEmpty(v) {
		return nil
	}
	var buf bytes.Buffer
	if err := output.Write(&buf, s.format, title, v); err != nil {
		return failf("%v", err)
	}
	return s.app.page(buf.Bytes(), s.cfg)
}

// page writes to stdout through the configured pager.
func (a *App) page(content []byte, cfg *config.Config) error {
	pager := ""
	if !a.globals.noPager && a.opts.StdoutIsTerminal {
		pager = output.DefaultPager()
		if cfg != nil {
			pager = cfg.Pager(pager)
		} else if v, ok := a.opts.LookupEnv(config.EnvPager); ok {
			pager = v
		}
	}
	if err := output.Page(a.opts.Stdout, content, pager, a.opts.StdoutIsTerminal); err != nil {
		return failf("write the output: %v", err)
	}
	return nil
}
