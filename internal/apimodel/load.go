package apimodel

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/piellick/hikube-cli/internal/ojson"
)

var httpMethods = map[string]bool{
	"get": true, "post": true, "put": true, "patch": true, "delete": true,
}

type loader struct {
	definitions *ojson.Map
	schemas     map[string]*Schema
}

// Parse builds a Model from an OpenAPI 2.0 (Swagger) document.
func Parse(data []byte) (*Model, error) {
	raw, err := ojson.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("decode API document: %w", err)
	}
	root, ok := raw.(*ojson.Map)
	if !ok {
		return nil, errors.New("API document is not a JSON object")
	}
	if v := str(root, "swagger"); !strings.HasPrefix(v, "2.") {
		return nil, fmt.Errorf("unsupported API document version %q (want OpenAPI 2.0)", v)
	}

	ld := &loader{definitions: obj(root, "definitions"), schemas: map[string]*Schema{}}
	info := obj(root, "info")
	m := &Model{
		Title:   str(info, "title"),
		Version: str(info, "version"),
		Host:    str(root, "host"),
	}

	byName := map[string]*Service{}
	paths := obj(root, "paths")
	for _, path := range paths.Keys() {
		item := obj(paths, path)
		segments := strings.Split(strings.Trim(path, "/"), "/")
		if len(segments) < 2 {
			return nil, fmt.Errorf("path %q has no service and version segments", path)
		}
		for _, method := range item.Keys() {
			if !httpMethods[method] {
				continue
			}
			svc := byName[segments[0]]
			if svc == nil {
				svc = &Service{Name: segments[0], APIVersion: segments[1]}
				byName[svc.Name] = svc
				m.Services = append(m.Services, svc)
			}
			op, err := ld.operation(svc, method, path, obj(item, method))
			if err != nil {
				return nil, err
			}
			svc.Operations = append(svc.Operations, op)
		}
	}

	for _, svc := range m.Services {
		if err := nameOperations(svc); err != nil {
			return nil, err
		}
		sort.Slice(svc.Operations, func(i, j int) bool {
			return svc.Operations[i].Name < svc.Operations[j].Name
		})
	}
	sort.Slice(m.Services, func(i, j int) bool { return m.Services[i].Name < m.Services[j].Name })
	return m, nil
}

func (ld *loader) operation(svc *Service, method, path string, node *ojson.Map) (*Operation, error) {
	id := str(node, "operationId")
	if id == "" {
		return nil, fmt.Errorf("%s %s has no operationId", strings.ToUpper(method), path)
	}
	op := &Operation{
		Service:     svc,
		ID:          id,
		APIName:     id,
		Method:      strings.ToUpper(method),
		Path:        path,
		Summary:     strings.TrimSpace(str(node, "summary")),
		Description: strings.TrimSpace(str(node, "description")),
	}
	if prefix, name, ok := strings.Cut(id, "_"); ok {
		op.APIName = name
		if svc.Noun == "" {
			svc.Noun = strings.TrimSuffix(prefix, "Service")
		}
	}
	if svc.Title == "" {
		if tags := arr(node, "tags"); len(tags) > 0 {
			svc.Title, _ = tags[0].(string)
		}
	}

	for _, rawParam := range arr(node, "parameters") {
		p, ok := rawParam.(*ojson.Map)
		if !ok {
			continue
		}
		name, in := str(p, "name"), str(p, "in")
		switch in {
		case InPath:
			if name == ProjectParam {
				op.ProjectScoped = true
				continue
			}
			schema := ld.schema(p)
			if schema.Description == "" {
				// The API document leaves path parameters undocumented.
				if doc := pathParamDoc(path, name); doc != "" {
					cp := *schema
					cp.Description = doc
					schema = &cp
				}
			}
			op.Params = append(op.Params, &Param{
				Name: name, Flag: Kebab(name), In: InPath, Required: true, Schema: schema,
			})
		case InQuery:
			op.Params = append(op.Params, &Param{
				Name: name, Flag: Kebab(name), In: InQuery, Required: boolean(p, "required"), Schema: ld.schema(p),
			})
		case InBody:
			op.HasBody = true
			op.Body = ld.schema(obj(p, "schema"))
			if op.Body.Kind() != KindStructure {
				// A body that is not a structure is passed as a single option.
				op.Params = append(op.Params, &Param{
					Name: name, Flag: Kebab(name), In: InBody, Required: boolean(p, "required"), Schema: op.Body,
				})
				continue
			}
			for _, prop := range op.Body.Properties {
				if prop.Schema.ReadOnly {
					continue
				}
				op.Params = append(op.Params, &Param{
					Name: prop.Name, Flag: Kebab(prop.Name), In: InBody,
					Required: op.Body.IsRequired(prop.Name), Schema: prop.Schema,
				})
			}
		}
	}

	seen := map[string]string{}
	for _, p := range op.Params {
		if other, dup := seen[p.Flag]; dup {
			return nil, fmt.Errorf("%s: parameters %q and %q both map to option --%s", id, other, p.Name, p.Flag)
		}
		seen[p.Flag] = p.Name
	}

	if ok := obj(obj(node, "responses"), "200"); ok != nil {
		if s := obj(ok, "schema"); s != nil {
			op.Output = ld.schema(s)
		}
	}
	return op, nil
}

// nameOperations assigns command names. The service noun is dropped from an
// operation name when it is a mere qualifier (ListKubernetesClusters becomes
// list-clusters under the kubernetes service); the full form stays available
// as an alias. The noun is kept when it is the resource itself (GetInstance).
func nameOperations(svc *Service) error {
	nounIsResource := svc.OperationByAPIName("Get"+svc.Noun) != nil
	short := map[*Operation]string{}
	count := map[string]int{}
	for _, op := range svc.Operations {
		name := op.APIName
		if !nounIsResource {
			name = stripQualifier(name, svc.Noun)
		}
		short[op] = name
		count[name]++
	}
	used := map[string]string{}
	for _, op := range svc.Operations {
		name := short[op]
		if count[name] > 1 {
			name = op.APIName
		}
		op.Name = Kebab(name)
		if full := Kebab(op.APIName); full != op.Name {
			op.Aliases = append(op.Aliases, full)
		}
		for _, n := range append([]string{op.Name}, op.Aliases...) {
			if other, dup := used[n]; dup {
				return fmt.Errorf("service %s: operations %s and %s both map to command %q", svc.Name, other, op.ID, n)
			}
			used[n] = op.ID
		}
	}
	return nil
}

// def returns the schema of a named definition, building it on first use.
func (ld *loader) def(name string) *Schema {
	if s, ok := ld.schemas[name]; ok {
		return s
	}
	s := &Schema{Name: name}
	ld.schemas[name] = s // registered first so that recursive definitions terminate
	if node := obj(ld.definitions, name); node != nil {
		built := ld.schema(node)
		*s = *built
		s.Name = name
	}
	return s
}

func (ld *loader) schema(node *ojson.Map) *Schema {
	if node == nil {
		return &Schema{}
	}
	doc := description(node)
	if ref := str(node, "$ref"); ref != "" {
		base := ld.def(ref[strings.LastIndex(ref, "/")+1:])
		if doc == "" || doc == base.Description {
			return base
		}
		// A reference documented at its point of use: keep that text.
		cp := *base
		cp.Description = doc
		return &cp
	}

	s := &Schema{
		Type:        str(node, "type"),
		Format:      str(node, "format"),
		Description: doc,
		Pattern:     str(node, "pattern"),
		ReadOnly:    boolean(node, "readOnly"),
		Minimum:     float(node, "minimum"),
		Maximum:     float(node, "maximum"),
		MinLength:   integer(node, "minLength"),
		MaxLength:   integer(node, "maxLength"),
	}
	if v, ok := node.Get("default"); ok {
		s.Default = v
	}
	if v, ok := node.Get("example"); ok {
		s.Example = v
	}
	for _, e := range arr(node, "enum") {
		s.Enum = append(s.Enum, fmt.Sprint(e))
	}
	for _, r := range arr(node, "required") {
		if name, ok := r.(string); ok {
			s.Required = append(s.Required, name)
		}
	}
	if props := obj(node, "properties"); props != nil {
		for _, name := range props.Keys() {
			s.Properties = append(s.Properties, &Property{Name: name, Schema: ld.schema(obj(props, name))})
		}
	}
	if items := obj(node, "items"); items != nil {
		s.Items = ld.schema(items)
	}
	if ap := obj(node, "additionalProperties"); ap != nil {
		s.AdditionalProperties = ld.schema(ap)
	}
	if s.Type == "array" && s.Items == nil {
		s.Items = &Schema{}
	}
	return s
}

// description returns the documentation of a schema node. The generator of the
// API document puts one-line comments in "title" and longer ones in
// "description".
func description(node *ojson.Map) string {
	title := strings.TrimSpace(str(node, "title"))
	desc := strings.TrimSpace(str(node, "description"))
	switch {
	case title == "":
		return desc
	case desc == "":
		return title
	}
	return title + "\n\n" + desc
}

func str(m *ojson.Map, key string) string {
	v, _ := m.Get(key)
	s, _ := v.(string)
	return s
}

func obj(m *ojson.Map, key string) *ojson.Map {
	v, _ := m.Get(key)
	o, _ := v.(*ojson.Map)
	return o
}

func arr(m *ojson.Map, key string) []any {
	v, _ := m.Get(key)
	a, _ := v.([]any)
	return a
}

func boolean(m *ojson.Map, key string) bool {
	v, _ := m.Get(key)
	b, _ := v.(bool)
	return b
}

func float(m *ojson.Map, key string) *float64 {
	v, _ := m.Get(key)
	n, ok := v.(json.Number)
	if !ok {
		return nil
	}
	f, err := n.Float64()
	if err != nil {
		return nil
	}
	return &f
}

func integer(m *ojson.Map, key string) *int {
	f := float(m, key)
	if f == nil {
		return nil
	}
	i := int(*f)
	return &i
}
