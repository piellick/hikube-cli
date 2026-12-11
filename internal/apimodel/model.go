// Package apimodel turns the Hikube OpenAPI document into the model the
// command line is generated from: services, operations and their parameters.
//
// The CLI contains no per-operation code. Every `hikube <service> <operation>`
// command, its options, its help and its output handling are derived at start
// up from the document embedded in this package, the same way the AWS CLI is
// driven by its service models. Supporting a new API release is a matter of
// refreshing the document (see `make update-spec`).
//
// The published document lives in api/; the embedded copy is a trimmed
// version of it produced by `go generate` (see specgen).
package apimodel

import (
	_ "embed"
	"sync"
)

//go:generate go run ./specgen -in ../../api/hikube-public.swagger.json -out spec/hikube.min.json

//go:embed spec/hikube.min.json
var specJSON []byte

// SpecSource is where the embedded document is published.
const SpecSource = "https://docs.hikube.cloud/en/openapi/hikube-public.swagger.json"

// ProjectParam is the path parameter every project-scoped operation takes. It
// is resolved from the configuration instead of being an operation option.
const ProjectParam = "projectId"

// Parameter locations.
const (
	InPath  = "path"
	InQuery = "query"
	InBody  = "body"
)

// Model is the whole API.
type Model struct {
	Title    string
	Version  string // version of the API document
	Host     string
	Services []*Service // sorted by name
}

// Service groups the operations of one Hikube product.
type Service struct {
	Name       string // command name, e.g. "instance"
	Title      string // human name, e.g. "Instance"
	APIVersion string // e.g. "v1alpha1"
	Noun       string // operationId prefix, e.g. "Instance"
	Operations []*Operation
}

// Operation is one API call.
type Operation struct {
	Service       *Service
	Name          string   // command name, e.g. "create-instance"
	Aliases       []string // alternative command names
	ID            string   // operationId, e.g. "InstanceService_CreateInstance"
	APIName       string   // e.g. "CreateInstance"
	Method        string   // upper-case HTTP method
	Path          string   // path template
	Summary       string
	Description   string
	ProjectScoped bool
	Params        []*Param // path, query and top-level body members, in order
	HasBody       bool
	Body          *Schema
	Output        *Schema
}

// Param is one operation input, exposed as a command line option.
type Param struct {
	Name     string // API name, e.g. "instanceType"
	Flag     string // option name without dashes, e.g. "instance-type"
	In       string
	Required bool
	Schema   *Schema
}

var (
	loadOnce sync.Once
	loaded   *Model
	loadErr  error
)

// Load returns the model built from the embedded API document.
func Load() (*Model, error) {
	loadOnce.Do(func() {
		loaded, loadErr = Parse(specJSON)
	})
	return loaded, loadErr
}

// Service returns the named service, or nil.
func (m *Model) Service(name string) *Service {
	for _, s := range m.Services {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// Operation returns the operation with the given command name or alias.
func (s *Service) Operation(name string) *Operation {
	for _, op := range s.Operations {
		if op.Name == name {
			return op
		}
		for _, a := range op.Aliases {
			if a == name {
				return op
			}
		}
	}
	return nil
}

// OperationByAPIName returns the operation with the given API name.
func (s *Service) OperationByAPIName(name string) *Operation {
	for _, op := range s.Operations {
		if op.APIName == name {
			return op
		}
	}
	return nil
}

// Param returns the named input, or nil.
func (o *Operation) Param(name string) *Param {
	for _, p := range o.Params {
		if p.Name == name {
			return p
		}
	}
	return nil
}

// ParamNames returns the API names of the inputs, in order.
func (o *Operation) ParamNames() []string {
	out := make([]string, len(o.Params))
	for i, p := range o.Params {
		out[i] = p.Name
	}
	return out
}
